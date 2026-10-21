package order

import (
	"context"
	"os"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"trade-hub/internal/broker"
)

func testRepository(t *testing.T) *Repository {
	t.Helper()
	uri := os.Getenv("TEST_MONGO_URI")
	if uri == "" {
		t.Skip("TEST_MONGO_URI not set")
	}
	ctx := context.Background()
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	db := client.Database("trade_hub_test_" + time.Now().Format("150405"))
	t.Cleanup(func() {
		db.Drop(context.Background())
		client.Disconnect(context.Background())
	})
	repo, err := NewRepository(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestApplyFollowsBroker(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	rec := Record{
		ID: bson.NewObjectID(), UserID: "u1", AccountID: "a1", ClientOrderID: "client-0001", OrderTag: "tag1",
		Token: "NSE:EQ:PNB", Side: broker.Sell, Product: broker.CNC, Type: broker.Limit, Quantity: 1, Price: 127,
		Status: broker.Open, OrderID: "O1", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	if err := repo.Insert(ctx, rec); err != nil {
		t.Fatal(err)
	}
	modified := broker.OrderStatus{OrderID: "O1", Type: broker.Limit, Quantity: 1, Price: 128, Status: broker.Open}
	if changed, err := repo.Apply(ctx, "a1", modified); err != nil || !changed {
		t.Fatalf("modify must update the journal: changed=%v err=%v", changed, err)
	}
	if changed, _ := repo.Apply(ctx, "a1", modified); changed {
		t.Fatal("same state again must be a no-op")
	}
	modified.Status = broker.Cancelled
	if changed, _ := repo.Apply(ctx, "a1", modified); !changed {
		t.Fatal("cancel must update the journal")
	}
	got, err := repo.ByClientOrderID(ctx, "a1", "client-0001")
	if err != nil {
		t.Fatal(err)
	}
	if got.Price != 128 || got.Status != broker.Cancelled {
		t.Fatalf("want price 128 CANCELLED, got %v %s", got.Price, got.Status)
	}
}
