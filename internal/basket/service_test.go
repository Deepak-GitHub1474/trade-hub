package basket

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"trade-hub/internal/broker"
	"trade-hub/internal/order"
	"trade-hub/internal/response"
)

type memStore struct {
	baskets map[bson.ObjectID]Basket
}

func (m *memStore) List(_ context.Context, userID string) ([]Basket, error) {
	out := []Basket{}
	for _, b := range m.baskets {
		if b.UserID == userID {
			out = append(out, b)
		}
	}
	return out, nil
}

func (m *memStore) Count(ctx context.Context, userID string) (int64, error) {
	list, _ := m.List(ctx, userID)
	return int64(len(list)), nil
}

func (m *memStore) Insert(_ context.Context, b Basket) error {
	m.baskets[b.ID] = b
	return nil
}

func (m *memStore) Replace(_ context.Context, b Basket) error {
	if old, ok := m.baskets[b.ID]; !ok || old.UserID != b.UserID {
		return errNotFound
	}
	m.baskets[b.ID] = b
	return nil
}

func (m *memStore) Delete(_ context.Context, userID string, id bson.ObjectID) error {
	if old, ok := m.baskets[id]; !ok || old.UserID != userID {
		return errNotFound
	}
	delete(m.baskets, id)
	return nil
}

type fakeOrders struct {
	placed []string
	fail   map[string]bool
}

func (f *fakeOrders) Place(_ context.Context, req order.PlaceRequest) (order.Record, error) {
	f.placed = append(f.placed, req.Token)
	rec := order.Record{ID: bson.NewObjectID(), ClientOrderID: req.ClientOrderID, Status: broker.Open}
	if f.fail[req.Token] {
		rec.Status = broker.Rejected
		return rec, broker.Refused("Insufficient funds")
	}
	return rec, nil
}

func (f *fakeOrders) Margin(_ context.Context, _, _ string, tickets []order.Ticket) (order.MarginReply, error) {
	return order.MarginReply{Required: float64(len(tickets)) * 100}, nil
}

func setup() (*Service, *fakeOrders) {
	ord := &fakeOrders{fail: map[string]bool{}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewService(&memStore{baskets: map[bson.ObjectID]Basket{}}, ord, log), ord
}

func leg(token string, side broker.Side) order.Ticket {
	return order.Ticket{Token: token, Side: side, Product: broker.NRML, Type: broker.Market, Quantity: 75}
}

func code(err error) string {
	c, _ := response.Describe(err)
	return c
}

func TestSave(t *testing.T) {
	svc, _ := setup()
	ctx := context.Background()
	b, err := svc.Save(ctx, SaveRequest{UserID: "u1", Name: " Iron fly ", Legs: []order.Ticket{leg("A", broker.Buy)}})
	if err != nil || b.Name != "Iron fly" || b.ID.IsZero() {
		t.Fatalf("got %+v %v", b, err)
	}
	b2, err := svc.Save(ctx, SaveRequest{UserID: "u1", ID: b.ID.Hex(), Name: "Renamed", Legs: b.Legs})
	if err != nil || b2.ID != b.ID {
		t.Fatalf("replace: %+v %v", b2, err)
	}
	if _, err := svc.Save(ctx, SaveRequest{UserID: "u2", ID: b.ID.Hex(), Name: "Theirs", Legs: b.Legs}); code(err) != response.CodeNotFound {
		t.Fatalf("other user must not edit, got %v", err)
	}
	if err := svc.Delete(ctx, DeleteRequest{UserID: "u2", ID: b.ID.Hex()}); code(err) != response.CodeNotFound {
		t.Fatalf("other user must not delete, got %v", err)
	}
	list, _ := svc.List(ctx, ListRequest{UserID: "u1"})
	if len(list) != 1 || list[0].Name != "Renamed" {
		t.Fatalf("list %+v", list)
	}

	bad := []SaveRequest{
		{UserID: "u1", Name: "", Legs: []order.Ticket{leg("A", broker.Buy)}},
		{UserID: "u1", Name: "x", Legs: nil},
		{UserID: "u1", Name: "x", Legs: make([]order.Ticket, maxLegs+1)},
		{UserID: "u1", Name: "x", Legs: []order.Ticket{{Token: "A", Side: broker.Buy, Product: broker.MIS, Type: broker.Limit, Quantity: 1}}},
	}
	for i, req := range bad {
		if _, err := svc.Save(ctx, req); code(err) != response.CodeInvalidOrder {
			t.Fatalf("case %d: want invalid, got %v", i, err)
		}
	}
}

func TestPlaceHedgeFirst(t *testing.T) {
	svc, ord := setup()
	legs := []order.Ticket{leg("SELL1", broker.Sell), leg("BUY1", broker.Buy), leg("SELL2", broker.Sell), leg("BUY2", broker.Buy)}
	res, err := svc.Place(context.Background(), PlaceRequest{UserID: "u1", ClientOrderID: "basket-0001", Legs: legs})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"BUY1", "BUY2", "SELL1", "SELL2"}
	for i := range want {
		if ord.placed[i] != want[i] {
			t.Fatalf("want order %v, got %v", want, ord.placed)
		}
	}
	for i, r := range res {
		if r.Leg != i || r.Order == nil || r.Order.ClientOrderID == "" || r.Code != "" {
			t.Fatalf("leg %d: %+v", i, r)
		}
	}
}

func TestPlaceSkipsSellsWhenHedgeFails(t *testing.T) {
	svc, ord := setup()
	ord.fail["BUY1"] = true
	legs := []order.Ticket{leg("SELL1", broker.Sell), leg("BUY1", broker.Buy)}
	res, err := svc.Place(context.Background(), PlaceRequest{UserID: "u1", ClientOrderID: "basket-0002", Legs: legs})
	if err != nil {
		t.Fatal(err)
	}
	if len(ord.placed) != 1 || res[1].Code != broker.CodeRejected || res[0].Code != response.CodeConflict || res[0].Order != nil {
		t.Fatalf("placed %v results %+v", ord.placed, res)
	}
}

func TestMargin(t *testing.T) {
	svc, _ := setup()
	got, err := svc.Margin(context.Background(), MarginRequest{UserID: "u1", Legs: []order.Ticket{leg("A", broker.Buy), leg("B", broker.Sell)}})
	if err != nil || got.Required != 200 {
		t.Fatalf("got %+v %v", got, err)
	}
}
