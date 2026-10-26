package angel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"trade-hub/internal/broker"
)

func TestCheckAndCanLogin(t *testing.T) {
	a := &Angel{}
	cases := []struct {
		creds    broker.Credentials
		valid    bool
		canLogin bool
	}{
		{broker.Credentials{"client_id": "A1", "api_key": "k"}, true, false},
		{broker.Credentials{"client_id": "A1", "api_key": "k", "mpin": "1234", "totp_secret": "S"}, true, true},
		{broker.Credentials{"client_id": "A1"}, false, false},
		{broker.Credentials{"client_id": "A1", "api_key": "k", "mpin": "1234"}, false, false},
	}
	for _, tc := range cases {
		if err := a.Check(tc.creds); (err == nil) != tc.valid {
			t.Fatalf("%v: valid=%v, got %v", tc.creds, tc.valid, err)
		}
		if a.CanLogin(tc.creds) != tc.canLogin {
			t.Fatalf("%v: canLogin want %v", tc.creds, tc.canLogin)
		}
	}
}

func TestLoginURL(t *testing.T) {
	a := &Angel{}
	raw, err := a.LoginURL(broker.Credentials{"api_key": "my key"}, "https://svakosh.app/trade/accounts/callback", "acc1")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	if u.Host != "smartapi.angelone.in" || u.Path != "/publisher-login" || q.Get("api_key") != "my key" ||
		q.Get("redirect_url") != "https://svakosh.app/trade/accounts/callback" || q.Get("state") != "acc1" {
		t.Fatalf("got %s", raw)
	}
	if _, err := a.LoginURL(broker.Credentials{}, "https://x", "s"); err == nil {
		t.Fatal("want error without api_key")
	}
}

func TestConnectChecksClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != profilePath || r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("X-PrivateKey") != "key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"status":true,"message":"SUCCESS","errorcode":"","data":{"clientcode":"A1"}}`))
	}))
	defer srv.Close()
	a := &Angel{net: broker.NewNetwork(0), base: srv.URL, catalog: &catalog{}}
	ctx := context.Background()

	sess, err := a.Connect(ctx, broker.Credentials{"client_id": "a1", "api_key": "key"}, map[string]string{"auth_token": "tok"})
	if err != nil || sess.Token != "tok" || sess.Key != "key" || sess.ExpiresAt.IsZero() {
		t.Fatalf("want session, got %+v %v", sess, err)
	}
	if _, err := a.Connect(ctx, broker.Credentials{"client_id": "OTHER", "api_key": "key"}, map[string]string{"auth_token": "tok"}); !broker.Is(err, broker.CodeCredentials) {
		t.Fatalf("other client: want INVALID_CREDENTIALS, got %v", err)
	}
	if _, err := a.Connect(ctx, broker.Credentials{"client_id": "A1", "api_key": "key"}, map[string]string{}); !broker.Is(err, broker.CodeInvalid) {
		t.Fatalf("missing token: want INVALID_REQUEST, got %v", err)
	}
}
