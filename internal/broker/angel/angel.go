package angel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"trade-hub/internal/broker"
)

const (
	baseURL   = "https://apiconnect.angelone.in"
	loginPath = "/rest/auth/angelbroking/user/v1/loginByPassword"
	maxBody   = 8 << 20
)

var (
	ist       = time.FixedZone("IST", 5*3600+30*60)
	authCodes = map[string]bool{"AG8001": true, "AG8002": true, "AG8003": true, "AB1010": true}
)

type Angel struct {
	http    *http.Client
	catalog *catalog
}

func New(ctx context.Context, log *slog.Logger) *Angel {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = 32
	a := &Angel{http: &http.Client{Transport: t}, catalog: &catalog{}}
	go a.catalog.run(ctx, a.http, log.With("module", "angel"))
	return a
}

func (a *Angel) Name() string { return "angel" }

func (a *Angel) Login(ctx context.Context, creds broker.Credentials) (broker.Session, error) {
	clientID, key := strings.TrimSpace(creds["client_id"]), strings.TrimSpace(creds["api_key"])
	mpin, secret := creds["mpin"], creds["totp_secret"]
	if clientID == "" || key == "" || mpin == "" || secret == "" {
		return broker.Session{}, broker.BadCredentials("Angel One needs client_id, api_key, mpin and totp_secret.")
	}
	code, err := totp(secret, time.Now())
	if err != nil {
		return broker.Session{}, broker.BadCredentials("totp_secret is not a valid authenticator key.")
	}
	var data struct {
		JWT string `json:"jwtToken"`
	}
	err = a.do(ctx, broker.Session{Key: key}, http.MethodPost, loginPath,
		map[string]string{"clientcode": clientID, "password": mpin, "totp": code}, &data)
	switch {
	case broker.Is(err, broker.CodeRejected), broker.Is(err, broker.CodeSessionExpired):
		return broker.Session{}, broker.BadCredentials("Angel One refused the login: " + err.Error())
	case err != nil:
		return broker.Session{}, err
	case data.JWT == "":
		return broker.Session{}, broker.Unavailable("Angel One did not return a session.")
	}
	return broker.Session{Token: data.JWT, Key: key, ExpiresAt: nextMidnight(time.Now())}, nil
}

func (a *Angel) Instrument(_ context.Context, token string) (broker.Instrument, error) {
	return a.catalog.instrument(token)
}

func (a *Angel) do(ctx context.Context, s broker.Session, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, reader)
	if err != nil {
		return err
	}
	headers(req.Header, s)
	res, err := a.http.Do(req)
	if err != nil {
		return broker.Unavailable("Angel One is not reachable right now.")
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return broker.Unavailable("Angel One reply was cut off.")
	}
	return decode(res.StatusCode, raw, out)
}

func headers(h http.Header, s broker.Session) {
	h.Set("Content-Type", "application/json")
	h.Set("Accept", "application/json")
	h.Set("X-UserType", "USER")
	h.Set("X-SourceID", "WEB")
	h.Set("X-ClientLocalIP", "CLIENT_LOCAL_IP")
	h.Set("X-ClientPublicIP", "CLIENT_PUBLIC_IP")
	h.Set("X-MACAddress", "MAC_ADDRESS")
	h.Set("X-PrivateKey", s.Key)
	if s.Token != "" {
		h.Set("Authorization", "Bearer "+s.Token)
	}
}

type envelope struct {
	Status    any             `json:"status"`
	Message   string          `json:"message"`
	ErrorCode string          `json:"errorcode"`
	Data      json.RawMessage `json:"data"`
}

func decode(code int, raw []byte, out any) error {
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		text := strings.ToLower(string(raw))
		switch {
		case code == http.StatusTooManyRequests || strings.Contains(text, "access rate"):
			return broker.RateLimited("Angel One rate limit hit. Try again in a moment.")
		case code == http.StatusUnauthorized || code == http.StatusForbidden:
			return broker.SessionExpired("Angel One session expired.")
		}
		return broker.Unavailable(fmt.Sprintf("Angel One answered HTTP %d.", code))
	}
	if !accepted(env.Status) {
		message := env.message()
		switch {
		case authCodes[env.ErrorCode] || code == http.StatusUnauthorized:
			return broker.SessionExpired(message)
		case code == http.StatusTooManyRequests:
			return broker.RateLimited(message)
		case code >= http.StatusInternalServerError:
			return broker.Unavailable(message)
		}
		return broker.Refused(message)
	}
	if out == nil || len(env.Data) == 0 || string(env.Data) == "null" {
		return nil
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return broker.Unavailable("Angel One sent an unreadable reply.")
	}
	return nil
}

func accepted(status any) bool {
	switch v := status.(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(v, "true")
	}
	return false
}

func (e envelope) message() string {
	switch {
	case e.Message != "" && e.ErrorCode != "":
		return e.Message + " (" + e.ErrorCode + ")"
	case e.Message != "":
		return e.Message
	case e.ErrorCode != "":
		return "Angel One error " + e.ErrorCode
	}
	return "Angel One refused the request."
}

func nextMidnight(now time.Time) time.Time {
	y, m, d := now.In(ist).Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, ist)
}
