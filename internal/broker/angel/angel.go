package angel

import (
	"bytes"
	"context"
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
	baseURL     = "https://apiconnect.angelone.in"
	loginPath   = "/rest/auth/angelbroking/user/v1/loginByPassword"
	profilePath = "/rest/secure/angelbroking/user/v1/getProfile"
	loginPage   = "https://smartapi.angelone.in/publisher-login"
	maxBody     = 8 << 20
)

var (
	ist       = time.FixedZone("IST", 5*3600+30*60)
	authCodes = map[string]bool{"AG8001": true, "AG8002": true, "AG8003": true, "AB1010": true}
)

type Angel struct {
	http    *http.Client
	base    string
	catalog *catalog
}

func New(ctx context.Context, log *slog.Logger) *Angel {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = 32
	a := &Angel{http: &http.Client{Transport: t}, base: baseURL, catalog: &catalog{}}
	go a.catalog.run(ctx, a.http, log.With("module", "angelone"))
	return a
}

func (a *Angel) Name() string { return "angelone" }

func (a *Angel) Check(creds broker.Credentials) error {
	switch {
	case strings.TrimSpace(creds["client_id"]) == "" || strings.TrimSpace(creds["api_key"]) == "":
		return broker.BadCredentials("Angel One needs client_id and api_key.")
	case (creds["mpin"] == "") != (creds["totp_secret"] == ""):
		return broker.BadCredentials("Angel One needs both mpin and totp_secret, or neither.")
	}
	return nil
}

func (a *Angel) CanLogin(creds broker.Credentials) bool {
	return creds["mpin"] != "" && creds["totp_secret"] != ""
}

func (a *Angel) LoginURL(creds broker.Credentials, redirectURL, state string) (string, error) {
	key := strings.TrimSpace(creds["api_key"])
	if key == "" {
		return "", broker.BadCredentials("Angel One needs an api_key to log in.")
	}
	q := url.Values{"api_key": {key}, "redirect_url": {redirectURL}, "state": {state}}
	return loginPage + "?" + q.Encode(), nil
}

func (a *Angel) Connect(ctx context.Context, creds broker.Credentials, params map[string]string) (broker.Session, error) {
	token := strings.TrimSpace(params["auth_token"])
	if token == "" {
		return broker.Session{}, broker.Invalid("Angel One did not return a login session. Please try again.")
	}
	sess := broker.Session{Token: token, Key: strings.TrimSpace(creds["api_key"]), ExpiresAt: nextMidnight(time.Now())}
	var profile struct {
		ClientCode string `json:"clientcode"`
	}
	if err := a.do(ctx, sess, http.MethodGet, profilePath, nil, &profile); err != nil {
		return broker.Session{}, err
	}
	if !strings.EqualFold(profile.ClientCode, strings.TrimSpace(creds["client_id"])) {
		return broker.Session{}, broker.BadCredentials("This Angel One login belongs to a different client ID.")
	}
	return sess, nil
}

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
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, reader)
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
