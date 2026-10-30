package zerodha

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"trade-hub/internal/broker"
)

func TestDecode(t *testing.T) {
	var data struct {
		OrderID string `json:"order_id"`
	}
	if err := decode(200, []byte(`{"status":"success","data":{"order_id":"151220000000000"}}`), &data); err != nil || data.OrderID != "151220000000000" {
		t.Fatalf("want order id, got %q %v", data.OrderID, err)
	}
	cases := []struct {
		name string
		code int
		body string
		want string
	}{
		{"expired token", 403, `{"status":"error","message":"Incorrect api_key or access_token.","error_type":"TokenException"}`, broker.CodeSessionExpired},
		{"refused order", 400, `{"status":"error","message":"Insufficient funds","error_type":"MarginException"}`, broker.CodeRejected},
		{"rate limit", 429, `{"status":"error","message":"Too many requests","error_type":"NetworkException"}`, broker.CodeRateLimited},
		{"plain text rate limit", 429, `Too many requests`, broker.CodeRateLimited},
		{"gateway error", 502, `<html>bad gateway</html>`, broker.CodeUnavailable},
		{"exchange down", 503, `{"status":"error","message":"Exchange unavailable","error_type":"NetworkException"}`, broker.CodeUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := decode(tc.code, []byte(tc.body), nil); !broker.Is(err, tc.want) {
				t.Fatalf("want %s, got %v", tc.want, err)
			}
		})
	}
}

const sample = `instrument_token,exchange_token,tradingsymbol,name,last_price,expiry,strike,tick_size,lot_size,instrument_type,segment,exchange
738561,2885,RELIANCE,RELIANCE INDUSTRIES,0,,0,0.1,1,EQ,NSE,NSE
2953217,11536,TCS-BE,TCS,0,,0,0.05,1,EQ,NSE,NSE
5633,22,NIFTYBEESINAV,NIFTYBEES INAV,0,,0,0.01,1,EQ,NSE,NSE
256265,1001,NIFTY 50,NIFTY 50,0,,0,0,0,EQ,INDICES,NSE
13368834,52222,NIFTY26OCTFUT,NIFTY,0,2026-10-27,0,0.1,75,FUT,NFO-FUT,NFO
12345678,48224,NIFTY26O2725050CE,NIFTY,0,2026-10-27,25050,0.05,75,CE,NFO-OPT,NFO
23456789,91691,SENSEX26O3082500.5PE,SENSEX,0,2026-10-30,82500.5,0.05,20,PE,BFO-OPT,BFO
34567890,91692,RELIANCE26OCTFUT,RELIANCE,0,2026-10-27,0,0.1,500,FUT,BFO-FUT,BFO
`

func TestParse(t *testing.T) {
	byToken, byBroker, err := parse(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]broker.Instrument{
		"NSE:EQ:RELIANCE":                    {Token: "NSE:EQ:RELIANCE", Exchange: "NSE", Kind: broker.KindEquity, Symbol: "RELIANCE", BrokerToken: "738561", LotSize: 1, TickSize: 0.1},
		"NFO:FUT:NIFTY:20261027":             {Token: "NFO:FUT:NIFTY:20261027", Exchange: "NFO", Kind: broker.KindFuture, Symbol: "NIFTY26OCTFUT", BrokerToken: "13368834", LotSize: 75, TickSize: 0.1},
		"NFO:OPT:NIFTY:20261027:25050:CE":    {Token: "NFO:OPT:NIFTY:20261027:25050:CE", Exchange: "NFO", Kind: broker.KindOption, Symbol: "NIFTY26O2725050CE", BrokerToken: "12345678", LotSize: 75, TickSize: 0.05},
		"BFO:OPT:SENSEX:20261030:82500.5:PE": {Token: "BFO:OPT:SENSEX:20261030:82500.5:PE", Exchange: "BFO", Kind: broker.KindOption, Symbol: "SENSEX26O3082500.5PE", BrokerToken: "23456789", LotSize: 20, TickSize: 0.05},
	}
	if len(byToken) != len(want) {
		t.Fatalf("want %d instruments, got %d: %v", len(want), len(byToken), byToken)
	}
	for token, inst := range want {
		if byToken[token] != inst {
			t.Fatalf("%s: want %+v, got %+v", token, inst, byToken[token])
		}
		if byBroker[inst.Exchange+"|"+inst.BrokerToken] != token {
			t.Fatalf("%s: reverse lookup missing", token)
		}
	}
}

func TestStatus(t *testing.T) {
	cases := map[string]broker.Status{
		"PUT ORDER REQ RECEIVED": broker.Open,
		"OPEN":                   broker.Open,
		"MODIFY PENDING":         broker.Open,
		"TRIGGER PENDING":        broker.TriggerPending,
		"COMPLETE":               broker.Complete,
		"CANCELLED":              broker.Cancelled,
		"LAPSED":                 broker.Cancelled,
		"REJECTED":               broker.Rejected,
	}
	for in, want := range cases {
		if got := status(in); got != want {
			t.Fatalf("%s: want %s, got %s", in, want, got)
		}
	}
}

func TestForms(t *testing.T) {
	o := broker.Order{
		OrderTag: "abc123", Side: broker.Buy, Product: broker.NRML, Type: broker.Limit, Quantity: 75, Price: 101.05,
		Instrument: broker.Instrument{Exchange: "NFO", Symbol: "NIFTY26O2725050CE"},
	}
	f := placeForm(o)
	for k, v := range map[string]string{
		"tradingsymbol": "NIFTY26O2725050CE", "exchange": "NFO", "transaction_type": "BUY", "order_type": "LIMIT",
		"product": "NRML", "quantity": "75", "price": "101.05", "trigger_price": "0", "validity": "DAY",
		"market_protection": "-1", "tag": "abc123",
	} {
		if f.Get(k) != v {
			t.Fatalf("%s: want %q, got %q", k, v, f.Get(k))
		}
	}
	m := modifyForm(broker.Modify{OrderID: "1", Order: broker.Order{Type: broker.Limit, Quantity: 75, Price: 99}})
	if m.Has("trigger_price") || m.Get("price") != "99" {
		t.Fatalf("modify form: %v", m)
	}
}

func TestUpdate(t *testing.T) {
	z := &Zerodha{catalog: &catalog{}}
	st, ok, err := z.update([]byte(`{"type":"order","data":{"order_id":"1","tag":"abc","status":"COMPLETE","transaction_type":"SELL","order_type":"SL-M","product":"MIS","quantity":10,"filled_quantity":10,"average_price":101.5,"exchange_update_timestamp":"2026-10-23 10:15:00"}}`))
	if err != nil || !ok {
		t.Fatalf("want order update, got %v %v", ok, err)
	}
	if st.OrderID != "1" || st.OrderTag != "abc" || st.Status != broker.Complete || st.Type != broker.StopMkt || st.Side != broker.Sell || st.AveragePrice != 101.5 {
		t.Fatalf("unexpected status %+v", st)
	}
	if !st.UpdatedAt.Equal(time.Date(2026, 10, 23, 10, 15, 0, 0, ist)) {
		t.Fatalf("unexpected time %v", st.UpdatedAt)
	}
	if _, ok, err := z.update([]byte(`{"type":"message","data":"hi"}`)); ok || err != nil {
		t.Fatalf("want ignored message, got %v %v", ok, err)
	}
	if _, _, err := z.update([]byte(`{"type":"error","data":"TokenException"}`)); !broker.Is(err, broker.CodeSessionExpired) {
		t.Fatalf("want session expired, got %v", err)
	}
}

func TestStreamKeepsAliveWithProtocolPings(t *testing.T) {
	pinged := make(chan struct{}, 1)
	texts := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetPingHandler(func(string) error {
			select {
			case pinged <- struct{}{}:
			default:
			}
			return conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"order","data":{"order_id":"9","status":"OPEN"}}`))
		})
		for {
			kind, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if kind == websocket.TextMessage {
				texts <- string(data)
			}
		}
	}))
	defer srv.Close()
	z := &Zerodha{net: broker.NewNetwork(0), stream: "ws" + strings.TrimPrefix(srv.URL, "http"), catalog: &catalog{}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*pingEvery)
	defer cancel()
	got := make(chan broker.OrderStatus, 1)
	go z.Stream(ctx, broker.Session{Key: "k", Token: "t"}, func(st broker.OrderStatus) { got <- st })
	select {
	case st := <-got:
		if st.OrderID != "9" {
			t.Fatalf("unexpected update %+v", st)
		}
	case text := <-texts:
		t.Fatalf("client sent a text frame %q", text)
	case <-ctx.Done():
		t.Fatal("no update after keep-alive")
	}
	select {
	case <-pinged:
	default:
		t.Fatal("no protocol ping")
	}
}

func TestConnect(t *testing.T) {
	var form url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		form, _ = url.ParseQuery(string(raw))
		io.WriteString(w, `{"status":"success","data":{"user_id":"AB1234","access_token":"tok"}}`)
	}))
	defer srv.Close()
	z := &Zerodha{net: broker.NewNetwork(0), base: srv.URL, catalog: &catalog{}}
	creds := broker.Credentials{"client_id": "ab1234", "api_key": "key", "api_secret": "secret"}

	sess, err := z.Connect(context.Background(), creds, map[string]string{"request_token": "req", "status": "success"})
	if err != nil || sess.Token != "tok" || sess.Key != "key" {
		t.Fatalf("want session, got %+v %v", sess, err)
	}
	if form.Get("checksum") != "763338dd74460b90ae4a5da9ea4258b619794676b70ead4db924803e3eba7a3e" {
		t.Fatalf("bad checksum %q", form.Get("checksum"))
	}
	if _, err := z.Connect(context.Background(), creds, map[string]string{"status": "cancelled"}); !broker.Is(err, broker.CodeInvalid) {
		t.Fatalf("want invalid, got %v", err)
	}
	creds["client_id"] = "ZZ9999"
	if _, err := z.Connect(context.Background(), creds, map[string]string{"request_token": "req"}); !broker.Is(err, broker.CodeCredentials) {
		t.Fatalf("want credentials error, got %v", err)
	}
}

func TestNextSix(t *testing.T) {
	cases := []struct{ now, want time.Time }{
		{time.Date(2026, 10, 23, 10, 0, 0, 0, ist), time.Date(2026, 10, 24, 6, 0, 0, 0, ist)},
		{time.Date(2026, 10, 23, 5, 0, 0, 0, ist), time.Date(2026, 10, 23, 6, 0, 0, 0, ist)},
	}
	for _, tc := range cases {
		if got := nextSix(tc.now); !got.Equal(tc.want) {
			t.Fatalf("%v: want %v, got %v", tc.now, tc.want, got)
		}
	}
}

func TestTradeTime(t *testing.T) {
	if got := tradeTime("2026-10-30 10:15:07"); got != "10:15:07" {
		t.Fatalf("want 10:15:07, got %q", got)
	}
	if got := tradeTime("10:15:07"); got != "10:15:07" {
		t.Fatalf("want passthrough, got %q", got)
	}
}
