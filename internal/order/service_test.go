package order

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"trade-hub/internal/account"
	"trade-hub/internal/broker"
	"trade-hub/internal/broker/paper"
	"trade-hub/internal/response"
)

type memStore struct {
	mu   sync.Mutex
	recs map[bson.ObjectID]Record
}

func (m *memStore) Insert(_ context.Context, rec Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recs[rec.ID] = rec
	return nil
}

func (m *memStore) ByClientOrderID(_ context.Context, accountID, clientOrderID string) (Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rec := range m.recs {
		if rec.AccountID == accountID && rec.ClientOrderID == clientOrderID {
			return rec, nil
		}
	}
	return Record{}, errNotFound
}

func (m *memStore) Set(_ context.Context, id bson.ObjectID, fields bson.M) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.recs[id]
	if v, ok := fields["status"]; ok {
		rec.Status = v.(broker.Status)
	}
	if v, ok := fields["order_id"]; ok {
		rec.OrderID = v.(string)
	}
	m.recs[id] = rec
	return nil
}

func (m *memStore) Apply(_ context.Context, accountID string, st broker.OrderStatus) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, rec := range m.recs {
		if rec.AccountID == accountID && (rec.OrderID == st.OrderID || rec.OrderTag == st.OrderTag) {
			rec.Status, rec.OrderID, rec.FilledQuantity = st.Status, st.OrderID, st.FilledQuantity
			m.recs[id] = rec
			return true, nil
		}
	}
	return false, nil
}

func (m *memStore) Live(context.Context, time.Time) ([]Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Record
	for _, rec := range m.recs {
		switch rec.Status {
		case Pending, Unknown, broker.Open, broker.TriggerPending:
			out = append(out, rec)
		}
	}
	return out, nil
}

func (m *memStore) DeleteAccount(_ context.Context, accountID string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for id, rec := range m.recs {
		if rec.AccountID == accountID {
			delete(m.recs, id)
			n++
		}
	}
	return n, nil
}

func (m *memStore) History(context.Context, string, string, time.Time, int) ([]Record, error) {
	return nil, nil
}

func (m *memStore) only(t *testing.T) Record {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.recs) != 1 {
		t.Fatalf("want 1 record, got %d", len(m.recs))
	}
	for _, rec := range m.recs {
		return rec
	}
	return Record{}
}

type fakeBroker struct {
	*paper.Paper
	placeErr error
	placed   int
}

func (f *fakeBroker) Place(ctx context.Context, s broker.Session, o broker.Order) (string, error) {
	f.placed++
	if f.placeErr != nil {
		return "", f.placeErr
	}
	return f.Paper.Place(ctx, s, o)
}

type oneAccount struct {
	acc account.Account
	b   broker.Broker
}

func (o oneAccount) Resolve(context.Context, string, string) (account.Account, error) {
	return o.acc, nil
}

func (o oneAccount) WithSession(_ context.Context, _ account.Account, call func(broker.Broker, broker.Session) error) error {
	return call(o.b, broker.Session{Token: "paper:T1"})
}

type noAccount struct{ oneAccount }

func (noAccount) Resolve(context.Context, string, string) (account.Account, error) {
	return account.Account{}, response.New(response.CodeNotFound, "Broker account not found.")
}

type openGuard struct{}

func (openGuard) Paused(context.Context, string) error { return nil }

func (openGuard) Acquire(context.Context, string) error { return nil }

func setup(placeErr error) (*Service, *memStore, *fakeBroker) {
	st := &memStore{recs: map[bson.ObjectID]Record{}}
	b := &fakeBroker{Paper: paper.New(), placeErr: placeErr}
	acc := account.Account{ID: bson.NewObjectID(), UserID: "u1", Broker: "paper"}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewService(st, oneAccount{acc: acc, b: b}, openGuard{}, nil, log), st, b
}

func ticket() PlaceRequest {
	return PlaceRequest{UserID: "u1", ClientOrderID: "client-0001", Ticket: Ticket{
		Token: "NSE:EQ:INFY", Side: broker.Buy, Product: broker.MIS, Type: broker.Limit, Quantity: 2, Price: 1500,
	}}
}

func TestPlaceIsIdempotent(t *testing.T) {
	svc, st, b := setup(nil)
	first, err := svc.Place(context.Background(), ticket())
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.Place(context.Background(), ticket())
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID || b.placed != 1 {
		t.Fatalf("duplicate place: ids %s/%s, broker calls %d", first.ID.Hex(), second.ID.Hex(), b.placed)
	}
	if rec := st.only(t); rec.Status != broker.Open || rec.OrderID == "" {
		t.Fatalf("want OPEN with order id, got %s %q", rec.Status, rec.OrderID)
	}
}

func TestPlaceOutcomes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want broker.Status
	}{
		{"timeout is unknown, never retried", context.DeadlineExceeded, Unknown},
		{"network is unknown", broker.Unavailable("down"), Unknown},
		{"broker refusal is rejected", broker.Refused("margin"), broker.Rejected},
		{"rate limit fails", broker.RateLimited("slow down"), Failed},
		{"expired session fails", broker.SessionExpired("login"), Failed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, st, b := setup(tc.err)
			rec, err := svc.Place(context.Background(), ticket())
			if !errors.Is(err, tc.err) {
				t.Fatalf("want error %v, got %v", tc.err, err)
			}
			if rec.Status != tc.want || st.only(t).Status != tc.want || b.placed != 1 {
				t.Fatalf("want %s after 1 call, got %s after %d", tc.want, rec.Status, b.placed)
			}
		})
	}
}

func TestPlaceValidation(t *testing.T) {
	cases := map[string]func(*PlaceRequest){
		"short client id":   func(r *PlaceRequest) { r.ClientOrderID = "x" },
		"zero quantity":     func(r *PlaceRequest) { r.Quantity = 0 },
		"limit no price":    func(r *PlaceRequest) { r.Price = 0 },
		"market with price": func(r *PlaceRequest) { r.Type, r.TriggerPrice = broker.Market, 10 },
		"off tick":          func(r *PlaceRequest) { r.Price = 1500.03 },
		"cnc on option":     func(r *PlaceRequest) { r.Token, r.Product = "NFO:OPT:NIFTY:20261027:25000:CE", broker.CNC },
		"nrml on equity":    func(r *PlaceRequest) { r.Product = broker.NRML },
		"bad side":          func(r *PlaceRequest) { r.Side = "HOLD" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			svc, st, b := setup(nil)
			req := ticket()
			mutate(&req)
			if _, err := svc.Place(context.Background(), req); err == nil {
				t.Fatal("want validation error")
			}
			if len(st.recs) != 0 || b.placed != 0 {
				t.Fatalf("invalid order reached journal or broker")
			}
		})
	}
}

func TestReconcile(t *testing.T) {
	svc, st, b := setup(context.DeadlineExceeded)
	if _, err := svc.Place(context.Background(), ticket()); err == nil {
		t.Fatal("want timeout")
	}
	rec := st.only(t)

	b.placeErr = nil
	if _, err := b.Paper.Place(context.Background(), broker.Session{Token: "paper:T1"}, broker.Order{
		Instrument: broker.Instrument{Token: rec.Token}, Side: rec.Side, Product: rec.Product,
		Type: broker.Market, Quantity: rec.Quantity, Price: rec.Price, OrderTag: rec.OrderTag,
	}); err != nil {
		t.Fatal(err)
	}
	svc.reconcile(context.Background(), time.Now())
	if got := st.only(t); got.Status != broker.Complete || got.OrderID == "" {
		t.Fatalf("want COMPLETE found by tag, got %s %q", got.Status, got.OrderID)
	}

	svc, st, _ = setup(context.DeadlineExceeded)
	if _, err := svc.Place(context.Background(), ticket()); err == nil {
		t.Fatal("want timeout")
	}
	svc.reconcile(context.Background(), time.Now())
	if got := st.only(t); got.Status != Unknown {
		t.Fatalf("too early to give up, got %s", got.Status)
	}
	svc.reconcile(context.Background(), time.Now().Add(missingAfter+time.Second))
	if got := st.only(t); got.Status != Failed {
		t.Fatalf("want FAILED once missing past window, got %s", got.Status)
	}
}

func TestReconcileDropsRemovedAccount(t *testing.T) {
	svc, st, _ := setup(nil)
	if _, err := svc.Place(context.Background(), ticket()); err != nil {
		t.Fatal(err)
	}
	svc.accounts = noAccount{}
	svc.reconcile(context.Background(), time.Now())
	if len(st.recs) != 0 {
		t.Fatalf("orders of a removed account must be deleted, %d left", len(st.recs))
	}
}

func TestConvert(t *testing.T) {
	svc, _, b := setup(nil)
	ctx := context.Background()
	buy := ticket()
	buy.Type, buy.Quantity = broker.Market, 5
	if _, err := svc.Place(ctx, buy); err != nil {
		t.Fatal(err)
	}
	req := ConvertRequest{UserID: "u1", Token: "NSE:EQ:INFY", Side: broker.Buy, Quantity: 3, From: broker.MIS, To: broker.CNC}
	if err := svc.Convert(ctx, req); err != nil {
		t.Fatal(err)
	}
	positions, _ := b.Positions(ctx, broker.Session{Token: "paper:T1"})
	held := map[broker.Product]int{}
	for _, p := range positions {
		held[p.Product] = p.Quantity
	}
	if held[broker.MIS] != 2 || held[broker.CNC] != 3 {
		t.Fatalf("want MIS 2 and CNC 3, got %v", held)
	}

	cases := []struct {
		name string
		edit func(*ConvertRequest)
		code string
	}{
		{"same product", func(r *ConvertRequest) { r.To = broker.MIS }, response.CodeInvalidOrder},
		{"nrml for equity", func(r *ConvertRequest) { r.To = broker.NRML }, response.CodeInvalidOrder},
		{"zero quantity", func(r *ConvertRequest) { r.Quantity = 0 }, response.CodeInvalidOrder},
		{"more than held", func(r *ConvertRequest) { r.Quantity = 9 }, broker.CodeRejected},
		{"wrong side", func(r *ConvertRequest) { r.Side = broker.Sell }, broker.CodeRejected},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := req
			tc.edit(&r)
			err := svc.Convert(ctx, r)
			var coded interface{ Code() string }
			if !errors.As(err, &coded) || coded.Code() != tc.code {
				t.Fatalf("want %s, got %v", tc.code, err)
			}
		})
	}
}
