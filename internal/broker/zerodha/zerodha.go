package zerodha

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"trade-hub/internal/broker"
)

const (
	baseURL    = "https://api.kite.trade"
	loginPage  = "https://kite.zerodha.com/connect/login"
	apiVersion = "3"
	maxBody    = 8 << 20
)

var ist = time.FixedZone("IST", 5*3600+30*60)

type Zerodha struct {
	http    *http.Client
	base    string
	stream  string
	catalog *catalog
}

func New(ctx context.Context, log *slog.Logger) *Zerodha {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = 32
	z := &Zerodha{http: &http.Client{Transport: t, Timeout: 30 * time.Second}, base: baseURL, stream: streamURL, catalog: &catalog{}}
	go z.catalog.run(ctx, z.http, log.With("module", "zerodha"))
	return z
}

func (z *Zerodha) Name() string { return "zerodha" }

func (z *Zerodha) Check(creds broker.Credentials) error {
	for _, k := range []string{"client_id", "api_key", "api_secret"} {
		if strings.TrimSpace(creds[k]) == "" {
			return broker.BadCredentials("Zerodha needs client_id, api_key and api_secret.")
		}
	}
	return nil
}

func (z *Zerodha) CanLogin(broker.Credentials) bool { return false }

func (z *Zerodha) Login(context.Context, broker.Credentials) (broker.Session, error) {
	return broker.Session{}, broker.SessionExpired("Log in to Zerodha from the broker accounts page.")
}

func (z *Zerodha) LoginURL(creds broker.Credentials, _, state string) (string, error) {
	key := strings.TrimSpace(creds["api_key"])
	if key == "" {
		return "", broker.BadCredentials("Zerodha needs an api_key to log in.")
	}
	q := url.Values{"v": {apiVersion}, "api_key": {key}, "redirect_params": {"state=" + state}}
	return loginPage + "?" + q.Encode(), nil
}

func (z *Zerodha) Connect(ctx context.Context, creds broker.Credentials, params map[string]string) (broker.Session, error) {
	reqToken := strings.TrimSpace(params["request_token"])
	if st := params["status"]; reqToken == "" || st != "" && st != "success" {
		return broker.Session{}, broker.Invalid("Zerodha did not return a login session. Please try again.")
	}
	key, secret := strings.TrimSpace(creds["api_key"]), strings.TrimSpace(creds["api_secret"])
	sum := sha256.Sum256([]byte(key + reqToken + secret))
	form := url.Values{"api_key": {key}, "request_token": {reqToken}, "checksum": {hex.EncodeToString(sum[:])}}
	var data struct {
		AccessToken string `json:"access_token"`
		UserID      string `json:"user_id"`
	}
	if err := z.do(ctx, broker.Session{}, http.MethodPost, "/session/token", form, &data); err != nil {
		return broker.Session{}, err
	}
	if data.AccessToken == "" {
		return broker.Session{}, broker.Unavailable("Zerodha did not return a session.")
	}
	if !strings.EqualFold(data.UserID, strings.TrimSpace(creds["client_id"])) {
		return broker.Session{}, broker.BadCredentials("This Zerodha login belongs to a different client ID.")
	}
	return broker.Session{Token: data.AccessToken, Key: key, ExpiresAt: nextSix(time.Now())}, nil
}

func (z *Zerodha) Instrument(_ context.Context, token string) (broker.Instrument, error) {
	return z.catalog.instrument(token)
}

func (z *Zerodha) do(ctx context.Context, s broker.Session, method, path string, body, out any) error {
	var reader io.Reader
	contentType := ""
	switch b := body.(type) {
	case nil:
	case url.Values:
		reader, contentType = strings.NewReader(b.Encode()), "application/x-www-form-urlencoded"
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			return err
		}
		reader, contentType = strings.NewReader(string(raw)), "application/json"
	}
	req, err := http.NewRequestWithContext(ctx, method, z.base+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("X-Kite-Version", apiVersion)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if s.Token != "" {
		req.Header.Set("Authorization", "token "+s.Key+":"+s.Token)
	}
	res, err := z.http.Do(req)
	if err != nil {
		return broker.Unavailable("Zerodha is not reachable right now.")
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return broker.Unavailable("Zerodha reply was cut off.")
	}
	return decode(res.StatusCode, raw, out)
}

type envelope struct {
	Status    string          `json:"status"`
	Message   string          `json:"message"`
	ErrorType string          `json:"error_type"`
	Data      json.RawMessage `json:"data"`
}

func decode(code int, raw []byte, out any) error {
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		switch {
		case code == http.StatusTooManyRequests:
			return broker.RateLimited("Zerodha rate limit hit. Try again in a moment.")
		case code == http.StatusForbidden:
			return broker.SessionExpired("Zerodha session expired.")
		}
		return broker.Unavailable(fmt.Sprintf("Zerodha answered HTTP %d.", code))
	}
	if env.Status != "success" {
		message := env.Message
		if message == "" {
			message = "Zerodha refused the request."
		}
		switch {
		case env.ErrorType == "TokenException" || code == http.StatusForbidden && env.ErrorType == "":
			return broker.SessionExpired(message)
		case code == http.StatusTooManyRequests:
			return broker.RateLimited(message)
		case env.ErrorType == "NetworkException" || code >= http.StatusInternalServerError:
			return broker.Unavailable(message)
		}
		return broker.Refused(message)
	}
	if out == nil || len(env.Data) == 0 || string(env.Data) == "null" {
		return nil
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return broker.Unavailable("Zerodha sent an unreadable reply.")
	}
	return nil
}

func nextSix(now time.Time) time.Time {
	n := now.In(ist)
	at := time.Date(n.Year(), n.Month(), n.Day(), 6, 0, 0, 0, ist)
	if !at.After(n) {
		at = at.AddDate(0, 0, 1)
	}
	return at
}
