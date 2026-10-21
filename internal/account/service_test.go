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
	return NewService(repo, vault, broker.Registry{"paper": paper.New()}, rdb, log), rdb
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
