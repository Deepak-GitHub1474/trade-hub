package account

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"trade-hub/internal/broker"
	"trade-hub/internal/broker/paper"
	"trade-hub/internal/database"
	"trade-hub/internal/response"
)

func testService(t *testing.T) (*Service, *redis.Client) {
	t.Helper()
	mongoURI, redisURL := os.Getenv("TEST_MONGO_URI"), os.Getenv("TEST_REDIS_URL")
	if mongoURI == "" || redisURL == "" {
		t.Skip("TEST_MONGO_URI and TEST_REDIS_URL not set")
	}
	ctx := context.Background()
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	if err != nil {
		t.Fatal(err)
	}
	db := client.Database("trade_hub_test_account_" + time.Now().Format("150405"))
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		t.Fatal(err)
	}
	rdb := redis.NewClient(opts)
	t.Cleanup(func() {
		db.Drop(context.Background())
		client.Disconnect(context.Background())
		rdb.Close()
	})
	repo, err := NewRepository(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	rand.Read(key)
	vault, err := NewVault(key)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	brokers := broker.Registry{"paper": paper.New(), "redirect": redirectBroker{paper.New()}}
	return NewService(repo, vault, brokers, rdb, log), rdb
}

type redirectBroker struct{ *paper.Paper }

func (redirectBroker) Name() string { return "redirect" }

func (redirectBroker) CanLogin(broker.Credentials) bool { return false }

func (redirectBroker) LoginURL(_ broker.Credentials, redirect, state string) (string, error) {
	return "https://broker.example/login?redirect=" + redirect + "&state=" + state, nil
}

func (r redirectBroker) Connect(_ context.Context, creds broker.Credentials, params map[string]string) (broker.Session, error) {
	if params["auth_token"] == "" {
		return broker.Session{}, broker.Invalid("no token")
	}
	return broker.Session{Token: params["auth_token"], ExpiresAt: time.Now().Add(time.Hour)}, nil
}

func code(err error) string {
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	return ""
}

func TestAccountLifecycle(t *testing.T) {
	svc, rdb := testService(t)
	ctx := context.Background()
	var dropped string
	svc.OnChange(func(id string) { dropped = id })
	user := "life" + time.Now().Format("150405")

	view, err := svc.Link(ctx, LinkRequest{UserID: user, Broker: "paper", AccountTag: "Main", Credentials: map[string]string{"client_id": "L1"}})
	if err != nil || view.AccountTag != "Main" {
		t.Fatalf("link: %+v %v", view, err)
	}
	id := view.ID

	if _, err := svc.Update(ctx, UpdateRequest{UserID: user, AccountID: id}); code(err) != response.CodeBadRequest {
		t.Fatalf("empty update: want BAD_REQUEST, got %v", err)
	}
	tag := "  Trading  "
	if view, err = svc.Update(ctx, UpdateRequest{UserID: user, AccountID: id, AccountTag: &tag}); err != nil || view.AccountTag != "Trading" {
		t.Fatalf("tag update: %+v %v", view, err)
	}
	if dropped != "" {
		t.Fatal("a tag change must not restart the live stream")
	}
	if _, err := svc.Update(ctx, UpdateRequest{UserID: user, AccountID: id, Credentials: map[string]string{"client_id": "OTHER"}}); code(err) != response.CodeBadRequest {
		t.Fatalf("client_id change: want BAD_REQUEST, got %v", err)
	}
	if _, err := svc.Update(ctx, UpdateRequest{UserID: user, AccountID: id, Credentials: map[string]string{"client_id": "L1", "note": "rotated"}}); err != nil {
		t.Fatal(err)
	}
	if dropped != id {
		t.Fatal("a credentials change must restart the live stream")
	}
	if n, _ := rdb.Exists(ctx, database.AccountKey(database.KeySession, id)).Result(); n != 1 {
		t.Fatal("new session must be stored after a credentials change")
	}
	if _, err := svc.Update(ctx, UpdateRequest{UserID: "intruder", AccountID: id, AccountTag: &tag}); code(err) != response.CodeNotFound {
		t.Fatalf("other user: want NOT_FOUND, got %v", err)
	}

	for _, k := range database.AccountKeys(id) {
		rdb.Set(ctx, k, "x", time.Minute)
	}
	dropped = ""
	if err := svc.Unlink(ctx, user, id); err != nil {
		t.Fatal(err)
	}
	if dropped != id {
		t.Fatal("unlink must stop the live stream")
	}
	if n, _ := rdb.Exists(ctx, database.AccountKeys(id)...).Result(); n != 0 {
		t.Fatalf("unlink left %d redis keys", n)
	}
	if _, err := svc.Resolve(ctx, user, id); code(err) != response.CodeNotFound {
		t.Fatalf("after unlink: want NOT_FOUND, got %v", err)
	}
}

func TestRedirectLogin(t *testing.T) {
	svc, rdb := testService(t)
	ctx := context.Background()
	user := "redir" + time.Now().Format("150405")

	view, err := svc.Link(ctx, LinkRequest{UserID: user, Broker: "redirect", Credentials: map[string]string{"client_id": "R1"}})
	if err != nil || view.LoggedIn {
		t.Fatalf("link must not log in: %+v %v", view, err)
	}
	acc, err := svc.Resolve(ctx, user, view.ID)
	if err != nil {
		t.Fatal(err)
	}
	err = svc.WithSession(ctx, acc, func(broker.Broker, broker.Session) error { return nil })
	if code(err) != broker.CodeSessionExpired {
		t.Fatalf("no session: want SESSION_EXPIRED, got %v", err)
	}
	if n, _ := rdb.Exists(ctx, cooldownKey(view.ID), dailyKey(view.ID, time.Now())).Result(); n != 0 {
		t.Fatal("an account that cannot log in by itself must not touch login limits")
	}
	url, err := svc.LoginURL(ctx, LoginURLRequest{UserID: user, AccountID: view.ID, RedirectURL: "https://svakosh.app/cb"})
	if err != nil || url == "" {
		t.Fatalf("login url: %q %v", url, err)
	}
	for _, bad := range []string{"javascript:alert(1)", "http://localhost.evil.com/cb", "http://svakosh.app/cb", "https:///cb"} {
		if _, err := svc.LoginURL(ctx, LoginURLRequest{UserID: user, AccountID: view.ID, RedirectURL: bad}); code(err) != response.CodeBadRequest {
			t.Fatalf("redirect %q: want BAD_REQUEST, got %v", bad, err)
		}
	}
	if view, err = svc.Connect(ctx, ConnectRequest{UserID: user, AccountID: view.ID, Params: map[string]string{"auth_token": "t1"}}); err != nil || !view.LoggedIn {
		t.Fatalf("connect: %+v %v", view, err)
	}
	if err := svc.WithSession(ctx, acc, func(_ broker.Broker, s broker.Session) error {
		if s.Token != "t1" {
			t.Fatalf("want connected session, got %q", s.Token)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Connect(ctx, ConnectRequest{UserID: "intruder", AccountID: view.ID, Params: map[string]string{"auth_token": "x"}}); code(err) != response.CodeNotFound {
		t.Fatalf("other user: want NOT_FOUND, got %v", err)
	}
	svc.Unlink(ctx, user, view.ID)
}

func TestAccountIP(t *testing.T) {
	svc, rdb := testService(t)
	ctx := context.Background()
	var dropped string
	svc.OnChange(func(id string) { dropped = id })
	user := "ip" + time.Now().Format("150405")

	view, err := svc.Link(ctx, LinkRequest{UserID: user, Broker: "paper", Credentials: map[string]string{"client_id": "IP1"}})
	if err != nil || view.IP != broker.IPv4 {
		t.Fatalf("new account must default to ipv4: %+v %v", view, err)
	}
	id := view.ID
	bad := "ipv5"
	if _, err := svc.Update(ctx, UpdateRequest{UserID: user, AccountID: id, IP: &bad}); code(err) != response.CodeBadRequest {
		t.Fatalf("invalid ip: want BAD_REQUEST, got %v", err)
	}
	v6 := broker.IPv6
	if view, err = svc.Update(ctx, UpdateRequest{UserID: user, AccountID: id, IP: &v6}); err != nil || view.IP != broker.IPv6 {
		t.Fatalf("ipv6 update: %+v %v", view, err)
	}
	if dropped != id {
		t.Fatal("an ip change must restart the live stream")
	}
	if n, _ := rdb.Exists(ctx, database.AccountKey(database.KeySession, id)).Result(); n != 1 {
		t.Fatal("an ip change must keep the broker session")
	}
	acc, err := svc.Resolve(ctx, user, id)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	if err := svc.WithSession(ctx, acc, func(_ broker.Broker, s broker.Session) error { got = s.IP; return nil }); err != nil || got != broker.IPv6 {
		t.Fatalf("broker calls must use the account ip: %q %v", got, err)
	}
	dropped = ""
	if _, err := svc.Update(ctx, UpdateRequest{UserID: user, AccountID: id, IP: &v6}); err != nil || dropped != "" {
		t.Fatalf("same ip must not restart the stream: %v %q", err, dropped)
	}
}
