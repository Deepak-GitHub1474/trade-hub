package groww

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"trade-hub/internal/broker"
)

const (
	baseURL     = "https://api.groww.in"
	tokenPath   = "/v1/token/api/access"
	profilePath = "/v1/user/detail"
	apiVersion  = "1.0"
	maxBody     = 8 << 20
	approveHint = "Approve today's API key on groww.in/trade-api/api-keys, then log in again."
)

var ist = time.FixedZone("IST", 5*3600+30*60)

type Groww struct {
	net     *broker.Network
	base    string
	socket  string
	catalog *catalog
	log     *slog.Logger
}

func New(ctx context.Context, log *slog.Logger) *Groww {
	log = log.With("module", "groww")
	g := &Groww{
		net: broker.NewNetwork(30 * time.Second), base: baseURL,
		socket: socketURL, catalog: &catalog{}, log: log,
	}
	go g.catalog.run(ctx, g.net.Client(broker.IPv4), log)
	return g
}

func (g *Groww) Name() string { return "groww" }

func (g *Groww) Check(creds broker.Credentials) error {
	for _, k := range []string{"client_id", "api_key", "api_secret"} {
		if strings.TrimSpace(creds[k]) == "" {
			return broker.BadCredentials("Groww needs client_id, api_key and api_secret.")
		}
	}
	return nil
}

func (g *Groww) CanLogin(creds broker.Credentials) bool { return g.Check(creds) == nil }

func (g *Groww) LoginURL(broker.Credentials, string, string) (string, error) {
	return "", broker.Invalid("Groww logs in with its API key. " + approveHint)
}

func (g *Groww) Connect(ctx context.Context, creds broker.Credentials, _ map[string]string) (broker.Session, error) {
	return g.Login(ctx, creds)
}

func (g *Groww) Login(ctx context.Context, creds broker.Credentials) (broker.Session, error) {
	key, secret := strings.TrimSpace(creds["api_key"]), strings.TrimSpace(creds["api_secret"])
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	sum := sha256.Sum256([]byte(secret + stamp))
	body := map[string]string{"key_type": "approval", "checksum": hex.EncodeToString(sum[:]), "timestamp": stamp}
	var reply struct {
		Token    string `json:"token"`
		Expiry   string `json:"expiry"`
		IsActive *bool  `json:"isActive"`
	}
	if err := g.call(ctx, key, broker.IPv4, http.MethodPost, tokenPath, body, &reply, true, nil); err != nil {
		if broker.Is(err, broker.CodeRejected) || broker.Is(err, broker.CodeSessionExpired) {
			return broker.Session{}, broker.BadCredentials(err.Error() + " " + approveHint)
		}
		return broker.Session{}, err
	}
	if reply.Token == "" {
		return broker.Session{}, broker.BadCredentials("Groww did not issue a token. " + approveHint)
	}
	sess := broker.Session{Token: reply.Token, ExpiresAt: expiry(reply.Expiry, time.Now())}
	var user struct {
		UCC string `json:"ucc"`
	}
	if err := g.do(ctx, sess, http.MethodGet, profilePath, nil, &user); err != nil {
		return broker.Session{}, err
	}
	if !strings.EqualFold(user.UCC, strings.TrimSpace(creds["client_id"])) {
		return broker.Session{}, broker.BadCredentials("This Groww API key belongs to a different client ID.")
	}
	return sess, nil
}

func (g *Groww) Instrument(_ context.Context, token string) (broker.Instrument, error) {
	return g.catalog.instrument(token)
}

func (g *Groww) do(ctx context.Context, s broker.Session, method, path string, body, out any) error {
	return g.call(ctx, s.Token, s.IP, method, path, body, out, false, nil)
}

func (g *Groww) call(ctx context.Context, bearer, ip, method, path string, body, out any, raw bool, extra http.Header) error {
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, g.base+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("X-API-VERSION", apiVersion)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range extra {
		req.Header[k] = v
	}
	res, err := g.net.Client(ip).Do(req)
	if err != nil {
		return broker.Unavailable("Groww is not reachable right now.")
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return broker.Unavailable("Groww reply was cut off.")
	}
	return decode(res.StatusCode, data, out, raw)
}

type envelope struct {
	Status  string          `json:"status"`
	Payload json.RawMessage `json:"payload"`
	Error   *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decode(code int, data []byte, out any, raw bool) error {
	var env envelope
	if err := json.Unmarshal(data, &env); err != nil {
		switch {
		case code == http.StatusTooManyRequests:
			return broker.RateLimited("Groww rate limit hit. Try again in a moment.")
		case code == http.StatusUnauthorized || code == http.StatusForbidden:
			return broker.SessionExpired("Groww session expired.")
		}
		return broker.Unavailable(fmt.Sprintf("Groww answered HTTP %d.", code))
	}
	if env.Status == "FAILURE" || env.Error != nil || code >= http.StatusBadRequest {
		message, errCode := "Groww refused the request.", ""
		if env.Error != nil {
			errCode = env.Error.Code
			if env.Error.Message != "" {
				message = env.Error.Message
			}
		}
		switch {
		case errCode == "GA005" || code == http.StatusUnauthorized || code == http.StatusForbidden:
			return broker.SessionExpired(message)
		case code == http.StatusTooManyRequests:
			return broker.RateLimited(message)
		case code >= http.StatusInternalServerError:
			return broker.Unavailable(message)
		case errCode == "GA007":
			return errDuplicate
		}
		return broker.Refused(message)
	}
	if out == nil {
		return nil
	}
	src := env.Payload
	if raw {
		src = data
	}
	if len(src) == 0 || string(src) == "null" {
		return nil
	}
	if err := json.Unmarshal(src, out); err != nil {
		return broker.Unavailable("Groww sent an unreadable reply.")
	}
	return nil
}

func expiry(raw string, now time.Time) time.Time {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", time.DateTime} {
		if t, err := time.ParseInLocation(layout, raw, ist); err == nil && t.After(now) {
			return t
		}
	}
	n := now.In(ist)
	at := time.Date(n.Year(), n.Month(), n.Day(), 6, 0, 0, 0, ist)
	if !at.After(n) {
		at = at.AddDate(0, 0, 1)
	}
	return at
}
