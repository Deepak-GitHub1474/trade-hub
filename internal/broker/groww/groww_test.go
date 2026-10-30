package groww

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"trade-hub/internal/broker"
)

func TestDecode(t *testing.T) {
	var data struct {
		OrderID string `json:"groww_order_id"`
	}
	if err := decode(200, []byte(`{"status":"SUCCESS","payload":{"groww_order_id":"GMK1"}}`), &data, false); err != nil || data.OrderID != "GMK1" {
		t.Fatalf("want order id, got %q %v", data.OrderID, err)
	}
	cases := []struct {
		name string
		code int
		body string
		want string
	}{
		{"not authorised", 401, `{"status":"FAILURE","error":{"code":"GA005","message":"User not authorised"}}`, broker.CodeSessionExpired},
		{"refused", 400, `{"status":"FAILURE","error":{"code":"GA001","message":"Insufficient balance"}}`, broker.CodeRejected},
		{"rate limit", 429, `Too many requests`, broker.CodeRateLimited},
		{"gateway", 502, `<html>bad gateway</html>`, broker.CodeUnavailable},
		{"server", 500, `{"status":"FAILURE","error":{"code":"GA000","message":"Internal error"}}`, broker.CodeUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := decode(tc.code, []byte(tc.body), nil, false); !broker.Is(err, tc.want) {
				t.Fatalf("want %s, got %v", tc.want, err)
			}
		})
	}
	if err := decode(400, []byte(`{"status":"FAILURE","error":{"code":"GA007","message":"dup"}}`), nil, false); err != errDuplicate {
		t.Fatalf("want duplicate, got %v", err)
	}
}

const sample = `exchange,exchange_token,trading_symbol,groww_symbol,name,instrument_type,segment,series,isin,underlying_symbol,underlying_exchange_token,expiry_date,strike_price,lot_size,tick_size,freeze_quantity,is_reserved,buy_allowed,sell_allowed,internal_trading_symbol,is_intraday
NSE,2885,RELIANCE,NSE-RELIANCE,Reliance Industries,EQ,CASH,EQ,INE002A01018,,,,,1,0.1,,,1,1,RELIANCE-EQ,1
NSE,2031,M&M,NSE-M&M,Mahindra & Mahindra,EQ,CASH,EQ,INE101A01026,,,,,1,0.1,,,1,1,M&M-EQ,1
NSE,9999,SMEX,NSE-SMEX,Some SME,EQ,CASH,SM,INE000000000,,,,,1,0.05,,,1,1,SMEX-SM,1
BSE,500325,RELIANCE,BSE-RELIANCE,Reliance Industries,EQ,CASH,A,INE002A01018,,,,,1,0.05,,,1,1,RELIANCE,1
NSE,58875,NIFTY26DECFUT,NSE-NIFTY-29Dec26-FUT,,FUT,FNO,,,NIFTY,26000,2026-12-29,-0.01,65,0.1,3511,0,1,1,NIFTY26DECFUT,0
NSE,144240,RELIANCE26DEC1100PE,NSE-RELIANCE-29Dec26-1100-PE,,PE,FNO,,,RELIANCE,2885,2026-12-29,1100,500,0.05,20001,0,1,1,RELIANCE26DEC1100PE,0
BSE,1135498,SENSEX26N1273200CE,BSE-SENSEX-12Nov26-73200-CE,,CE,FNO,,,SENSEX,1,2026-11-12,73200,20,0.05,1001,0,1,1,SENSEX26N1273200CE,0
MCX,1,GOLD26DECFUT,MCX-GOLD,,FUT,COMMODITY,,,GOLD,1,2026-12-05,0,1,1,1,0,1,1,GOLD,0
`

func TestParse(t *testing.T) {
	byToken, byBroker, err := parse(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]broker.Instrument{
		"NSE:EQ:RELIANCE":                   {Token: "NSE:EQ:RELIANCE", Exchange: "NSE", Kind: broker.KindEquity, Symbol: "RELIANCE", BrokerToken: "2885", LotSize: 1, TickSize: 0.1},
		"NSE:EQ:M&M":                        {Token: "NSE:EQ:M&M", Exchange: "NSE", Kind: broker.KindEquity, Symbol: "M&M", BrokerToken: "2031", LotSize: 1, TickSize: 0.1},
		"NFO:FUT:NIFTY:20261229":            {Token: "NFO:FUT:NIFTY:20261229", Exchange: "NSE", Kind: broker.KindFuture, Symbol: "NIFTY26DECFUT", BrokerToken: "58875", LotSize: 65, TickSize: 0.1},
		"NFO:OPT:RELIANCE:20261229:1100:PE": {Token: "NFO:OPT:RELIANCE:20261229:1100:PE", Exchange: "NSE", Kind: broker.KindOption, Symbol: "RELIANCE26DEC1100PE", BrokerToken: "144240", LotSize: 500, TickSize: 0.05},
		"BFO:OPT:SENSEX:20261112:73200:CE":  {Token: "BFO:OPT:SENSEX:20261112:73200:CE", Exchange: "BSE", Kind: broker.KindOption, Symbol: "SENSEX26N1273200CE", BrokerToken: "1135498", LotSize: 20, TickSize: 0.05},
	}
	if len(byToken) != len(want) {
		t.Fatalf("want %d instruments, got %d: %v", len(want), len(byToken), byToken)
	}
	for token, inst := range want {
		if byToken[token] != inst {
			t.Fatalf("%s: want %+v, got %+v", token, inst, byToken[token])
		}
		if byBroker[inst.Exchange+"|"+inst.Symbol] != token {
			t.Fatalf("%s: reverse lookup missing", token)
		}
	}
}

func TestPlaceBody(t *testing.T) {
	o := broker.Order{
		OrderTag: "a1b2c3d4e5f60718", Side: broker.Sell, Product: broker.NRML, Type: broker.StopMkt, Quantity: 65, TriggerPrice: 99.95,
		Instrument: broker.Instrument{Exchange: "NSE", Kind: broker.KindFuture, Symbol: "NIFTY26DECFUT"},
	}
	raw, _ := json.Marshal(placeRequest(o))
	var got map[string]any
	json.Unmarshal(raw, &got)
	want := map[string]any{
		"trading_symbol": "NIFTY26DECFUT", "quantity": 65.0, "trigger_price": 99.95, "validity": "DAY", "exchange": "NSE",
		"segment": "FNO", "product": "NRML", "order_type": "SL_M", "transaction_type": "SELL", "order_reference_id": "a1b2c3d4e5f60718",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s: want %v, got %v", k, v, got[k])
		}
	}
}

func TestStatus(t *testing.T) {
	cases := map[string]broker.Status{
		"NEW": broker.Open, "ACKED": broker.Open, "APPROVED": broker.Open, "OPEN": broker.Open,
		"MODIFICATION_REQUESTED": broker.Open, "CANCELLATION_REQUESTED": broker.Open,
		"TRIGGER_PENDING": broker.TriggerPending, "EXECUTED": broker.Complete, "DELIVERY_AWAITED": broker.Complete,
		"COMPLETED": broker.Complete, "CANCELLED": broker.Cancelled, "REJECTED": broker.Rejected, "FAILED": broker.Rejected,
	}
	for in, want := range cases {
		if got := status(in); got != want {
			t.Fatalf("%s: want %s, got %s", in, want, got)
		}
	}
}

func testGroww(t *testing.T, handler http.HandlerFunc) *Groww {
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c := &catalog{}
	c.byToken, c.byBroker, _ = parse(strings.NewReader(sample))
	return &Groww{net: broker.NewNetwork(0), base: srv.URL, catalog: c, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func TestLogin(t *testing.T) {
	var checksum, stamp, keyHeader string
	g := testGroww(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case tokenPath:
			keyHeader = r.Header.Get("Authorization")
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			checksum, stamp = body["checksum"], body["timestamp"]
			io.WriteString(w, `{"token":"tok","expiry":"2099-01-01T06:00:00"}`)
		case profilePath:
			if r.Header.Get("Authorization") != "Bearer tok" {
				w.WriteHeader(401)
				return
			}
			io.WriteString(w, `{"status":"SUCCESS","payload":{"ucc":"ABC123"}}`)
		}
	})
	creds := broker.Credentials{"client_id": "abc123", "api_key": "key", "api_secret": "secret"}
	sess, err := g.Login(context.Background(), creds)
	if err != nil || sess.Token != "tok" || sess.ExpiresAt.Year() != 2099 {
		t.Fatalf("got %+v %v", sess, err)
	}
	sum := sha256.Sum256([]byte("secret" + stamp))
	if keyHeader != "Bearer key" || checksum != hex.EncodeToString(sum[:]) {
		t.Fatalf("bad token request %q %q", keyHeader, checksum)
	}
	creds["client_id"] = "OTHER1"
	if _, err := g.Login(context.Background(), creds); !broker.Is(err, broker.CodeCredentials) {
		t.Fatalf("want credentials error, got %v", err)
	}
}

func TestLoginNotApproved(t *testing.T) {
	g := testGroww(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		io.WriteString(w, `{"status":"FAILURE","error":{"code":"GA005","message":"API key not approved"}}`)
	})
	_, err := g.Login(context.Background(), broker.Credentials{"client_id": "A", "api_key": "k", "api_secret": "s"})
	if !broker.Is(err, broker.CodeCredentials) || !strings.Contains(err.Error(), "Approve") {
		t.Fatalf("want approval hint, got %v", err)
	}
}

func TestPositions(t *testing.T) {
	g := testGroww(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("segment") == fno {
			io.WriteString(w, `{"status":"SUCCESS","payload":{"positions":[{"trading_symbol":"NIFTY26DECFUT","exchange":"NSE","product":"NRML","quantity":65,"credit_quantity":130,"credit_price":100,"debit_quantity":65,"debit_price":110,"carry_forward_credit_quantity":0,"net_carry_forward_quantity":0,"net_price":100}]}}`)
			return
		}
		io.WriteString(w, `{"status":"SUCCESS","payload":{"positions":[]}}`)
	})
	got, err := g.Positions(context.Background(), broker.Session{Token: "t"})
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v %v", got, err)
	}
	p := got[0]
	if p.Token != "NFO:FUT:NIFTY:20261229" || p.Exchange != "NFO" || p.BuyValue != 13000 || p.SellValue != 7150 || p.Quantity != 65 || p.Product != broker.NRML {
		t.Fatalf("got %+v", p)
	}
}

func TestMarginBySegment(t *testing.T) {
	var segs []string
	g := testGroww(t, func(w http.ResponseWriter, r *http.Request) {
		segs = append(segs, r.URL.Query().Get("segment"))
		io.WriteString(w, `{"status":"SUCCESS","payload":{"total_requirement":100.5}}`)
	})
	eq := broker.Instrument{Exchange: "NSE", Kind: broker.KindEquity, Symbol: "RELIANCE"}
	fut := broker.Instrument{Exchange: "NSE", Kind: broker.KindFuture, Symbol: "NIFTY26DECFUT"}
	total, err := g.margin(context.Background(), broker.Session{Token: "t"}, []broker.Order{
		{Instrument: eq, Side: broker.Buy, Product: broker.CNC, Type: broker.Market, Quantity: 1},
		{Instrument: fut, Side: broker.Buy, Product: broker.NRML, Type: broker.Market, Quantity: 65},
		{Instrument: fut, Side: broker.Sell, Product: broker.NRML, Type: broker.Market, Quantity: 65},
	})
	if err != nil || total != 201 || strings.Join(segs, ",") != "CASH,FNO" {
		t.Fatalf("got %v %v %v", total, segs, err)
	}
}

func TestCancelNeedsInstrument(t *testing.T) {
	var body map[string]string
	g := testGroww(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&body)
		io.WriteString(w, `{"status":"SUCCESS","payload":{"order_status":"CANCELLED"}}`)
	})
	if err := g.Cancel(context.Background(), broker.Session{Token: "t"}, broker.Cancel{OrderID: "GMK1"}); !broker.Is(err, broker.CodeInvalid) {
		t.Fatalf("want invalid, got %v", err)
	}
	inst := broker.Instrument{Token: "NFO:FUT:NIFTY:20261229", Kind: broker.KindFuture}
	if err := g.Cancel(context.Background(), broker.Session{Token: "t"}, broker.Cancel{OrderID: "GMK1", Instrument: inst}); err != nil || body["segment"] != fno {
		t.Fatalf("got %v %v", body, err)
	}
}

func TestParseUpdate(t *testing.T) {
	inner := append(bytesField(7, "GMKFO250214150557M2HR6EJF2HSE"), 0x60, 0x01)
	inner = append(append([]byte{0x08, 0x4b}, inner...), bytesField(22, "NIFTY2522025400CE")...)
	msg := append(bytesField(1, "\x09\x00\x00\x00\x00\x00\x00\xf0\x3f"), append([]byte{0x12, byte(len(inner))}, inner...)...)
	u, ok := parseUpdate(msg)
	if !ok || u.orderID != "GMKFO250214150557M2HR6EJF2HSE" || u.segment != fno {
		t.Fatalf("got %+v %v", u, ok)
	}
	if _, ok := parseUpdate([]byte{0xff, 0xff}); ok {
		t.Fatal("want garbage ignored")
	}
}

func bytesField(num int, value string) []byte {
	key := uint64(num<<3 | 2)
	var out []byte
	for key >= 0x80 {
		out = append(out, byte(key)|0x80)
		key >>= 7
	}
	out = append(out, byte(key), byte(len(value)))
	return append(out, value...)
}

func TestExpiry(t *testing.T) {
	now := time.Date(2026, 10, 23, 10, 0, 0, 0, ist)
	if got := expiry("", now); !got.Equal(time.Date(2026, 10, 24, 6, 0, 0, 0, ist)) {
		t.Fatalf("got %v", got)
	}
	if got := expiry("2026-10-24T06:00:00", now); !got.Equal(time.Date(2026, 10, 24, 6, 0, 0, 0, ist)) {
		t.Fatalf("got %v", got)
	}
}

func TestSocketGrant(t *testing.T) {
	var clientID, auth string
	g := testGroww(t, func(w http.ResponseWriter, r *http.Request) {
		clientID, auth = r.Header.Get("X-Client-Id"), r.Header.Get("Authorization")
		io.WriteString(w, `{"token":"jwt","subscriptionId":"sub-1"}`)
	})
	grant, err := g.grant(context.Background(), broker.Session{Token: "t"}, "UPUB")
	if err != nil || grant.Token != "jwt" || grant.SubscriptionID != "sub-1" {
		t.Fatalf("want grant, got %+v %v", grant, err)
	}
	if clientID != "growwapi" || auth != "Bearer t" {
		t.Fatalf("unexpected headers %q %q", clientID, auth)
	}
	g = testGroww(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"errorCode":"GA001","errorMessage":"no"}`)
	})
	if _, err := g.grant(context.Background(), broker.Session{Token: "t"}, "UPUB"); !broker.Is(err, broker.CodeUnavailable) {
		t.Fatalf("want unavailable, got %v", err)
	}
}

func TestTradesReadsFills(t *testing.T) {
	g := testGroww(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, bookPath) && r.URL.Query().Get("segment") == cash:
			io.WriteString(w, `{"status":"SUCCESS","payload":{"order_list":[
				{"groww_order_id":"G1","order_status":"EXECUTED","trading_symbol":"RELIANCE","exchange":"NSE","transaction_type":"BUY","product":"CNC","quantity":10,"filled_quantity":10,"average_fill_price":101},
				{"groww_order_id":"G2","order_status":"EXECUTED","trading_symbol":"RELIANCE","exchange":"NSE","transaction_type":"SELL","product":"CNC","quantity":5,"filled_quantity":5,"average_fill_price":102},
				{"groww_order_id":"G3","order_status":"OPEN","trading_symbol":"RELIANCE","exchange":"NSE","transaction_type":"BUY","product":"CNC","quantity":1}]}}`)
		case strings.HasPrefix(r.URL.Path, bookPath):
			io.WriteString(w, `{"status":"SUCCESS","payload":{"order_list":[]}}`)
		case r.URL.Path == tradesPath+"G1":
			if r.URL.Query().Get("segment") != cash {
				t.Errorf("trades read without segment: %s", r.URL.RawQuery)
			}
			io.WriteString(w, `{"status":"SUCCESS","payload":{"trade_list":[
				{"groww_trade_id":"T1","quantity":4,"price":100.5,"trade_date_time":"2026-10-30T10:00:01"},
				{"groww_trade_id":"T2","quantity":6,"price":101.3,"trade_date_time":"2026-10-30T10:00:02"}]}}`)
		case r.URL.Path == tradesPath+"G2":
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"status":"FAILURE","error":{"code":"GA001","message":"bad order id"}}`)
		default:
			t.Errorf("unexpected call %s", r.URL)
		}
	})
	trades, err := g.Trades(context.Background(), broker.Session{Token: "t"})
	if err != nil || len(trades) != 3 {
		t.Fatalf("want 3 trades, got %+v %v", trades, err)
	}
	if trades[0].TradeID != "T1" || trades[0].Quantity != 4 || trades[0].Price != 100.5 || trades[1].TradeID != "T2" {
		t.Fatalf("fills not read: %+v", trades[:2])
	}
	if trades[2].TradeID != "G2" || trades[2].Quantity != 5 || trades[2].Price != 102 {
		t.Fatalf("refused order should fall back to its fill: %+v", trades[2])
	}
}
