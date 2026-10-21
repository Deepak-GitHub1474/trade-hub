package angel

import (
	"encoding/json"
	"testing"
	"time"

	"trade-hub/internal/broker"
)

func TestTOTP(t *testing.T) {
	code, err := totp("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ", time.Unix(59, 0))
	if err != nil || code != "287082" {
		t.Fatalf("want RFC 6238 code 287082, got %q %v", code, err)
	}
	if _, err := totp("not base32!", time.Now()); err == nil {
		t.Fatal("want error for bad secret")
	}
}

func TestDecode(t *testing.T) {
	var data struct {
		OrderID string `json:"orderid"`
	}
	if err := decode(200, []byte(`{"status":true,"message":"SUCCESS","errorcode":"","data":{"orderid":"201020000000080"}}`), &data); err != nil || data.OrderID != "201020000000080" {
		t.Fatalf("want order id, got %q %v", data.OrderID, err)
	}
	cases := []struct {
		name string
		code int
		body string
		want string
	}{
		{"expired token in 200", 200, `{"status":false,"message":"Invalid Token","errorcode":"AG8001","data":null}`, broker.CodeSessionExpired},
		{"refused order", 200, `{"status":"false","message":"Invalid symboltoken","errorcode":"AB4012","data":null}`, broker.CodeRejected},
		{"plain text rate limit", 403, `Access denied because of exceeding access rate`, broker.CodeRateLimited},
		{"gateway error", 502, `<html>bad gateway</html>`, broker.CodeUnavailable},
		{"server error envelope", 500, `{"status":false,"message":"Something went wrong","errorcode":"AB1004"}`, broker.CodeUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := decode(tc.code, []byte(tc.body), nil); !broker.Is(err, tc.want) {
				t.Fatalf("want %s, got %v", tc.want, err)
			}
		})
	}
}

func TestInstrument(t *testing.T) {
	cases := []struct {
		in    scrip
		token string
		lot   int
		tick  float64
	}{
		{scrip{Token: "2885", Symbol: "RELIANCE-EQ", Name: "RELIANCE", Exchange: "NSE", LotSize: 1, TickSize: 10}, "NSE:EQ:RELIANCE", 1, 0.1},
		{scrip{Token: "35001", Symbol: "NIFTY27OCT26FUT", Name: "NIFTY", Expiry: "27OCT2026", Strike: -1, LotSize: 75, InstrumentType: "FUTIDX", Exchange: "NFO", TickSize: 10}, "NFO:FUT:NIFTY:20261027", 75, 0.1},
		{scrip{Token: "40125", Symbol: "NIFTY27OCT2625050CE", Name: "NIFTY", Expiry: "27OCT2026", Strike: 2505000, LotSize: 75, InstrumentType: "OPTIDX", Exchange: "NFO", TickSize: 5}, "NFO:OPT:NIFTY:20261027:25050:CE", 75, 0.05},
		{scrip{Token: "8101", Symbol: "SENSEX26OCT3082500PE", Name: "SENSEX", Expiry: "30OCT2026", Strike: 8250000, LotSize: 20, InstrumentType: "OPTIDX", Exchange: "BFO", TickSize: 5}, "BFO:OPT:SENSEX:20261030:82500:PE", 20, 0.05},
	}
	for _, tc := range cases {
		inst, ok := instrument(tc.in)
		if !ok || inst.Token != tc.token || inst.LotSize != tc.lot || inst.TickSize != tc.tick || inst.BrokerToken != tc.in.Token {
			t.Fatalf("%s: got %+v ok=%v", tc.token, inst, ok)
		}
	}
	for _, skip := range []scrip{
		{Symbol: "NIFTY", Name: "NIFTY", Exchange: "NSE", InstrumentType: "AMXIDX"},
		{Symbol: "RELIANCE-BE", Name: "RELIANCE", Exchange: "NSE"},
		{Symbol: "RELIANCE26OCTFUT", Name: "RELIANCE", Expiry: "30OCT2026", InstrumentType: "FUTSTK", Exchange: "BFO"},
		{Symbol: "GOLD26NOVFUT", Name: "GOLD", Expiry: "05NOV2026", InstrumentType: "FUTCOM", Exchange: "MCX"},
	} {
		if _, ok := instrument(skip); ok {
			t.Fatalf("want %s skipped", skip.Symbol)
		}
	}
}

func TestScripStrings(t *testing.T) {
	var s scrip
	raw := `{"token":"40125","symbol":"NIFTY27OCT2625050CE","name":"NIFTY","expiry":"27OCT2026","strike":"2505000.000000","lotsize":"75","instrumenttype":"OPTIDX","exch_seg":"NFO","tick_size":"5.000000"}`
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		t.Fatal(err)
	}
	if inst, ok := instrument(s); !ok || inst.Token != "NFO:OPT:NIFTY:20261027:25050:CE" {
		t.Fatalf("got %+v", inst)
	}
}

func TestOrderBookRow(t *testing.T) {
	a := &Angel{catalog: &catalog{byBroker: map[string]string{"NSE|2885": "NSE:EQ:RELIANCE"}}}
	var rows []bookRow
	raw := `[{"orderid":"201020000000080","ordertag":"ad68f0602eb87da3","tradingsymbol":"RELIANCE-EQ","symboltoken":"2885","exchange":"NSE","transactiontype":"BUY","ordertype":"STOPLOSS_LIMIT","producttype":"DELIVERY","quantity":"10","filledshares":"4","averageprice":2850.5,"price":2851,"triggerprice":"2849.5","orderstatus":"trigger pending","text":" ","updatetime":"20-Oct-2026 09:20:01"}]`
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatal(err)
	}
	st := a.orderStatus(rows[0])
	want := broker.OrderStatus{
		OrderID: "201020000000080", OrderTag: "ad68f0602eb87da3", Token: "NSE:EQ:RELIANCE", Exchange: "NSE",
		Symbol: "RELIANCE-EQ", Side: broker.Buy, Product: broker.CNC, Type: broker.StopLimit, Quantity: 10,
		FilledQuantity: 4, Price: 2851, TriggerPrice: 2849.5, AveragePrice: 2850.5, Status: broker.TriggerPending,
		UpdatedAt: time.Date(2026, 10, 20, 9, 20, 1, 0, ist),
	}
	if !st.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("time: got %v", st.UpdatedAt)
	}
	st.UpdatedAt = want.UpdatedAt
	if st != want {
		t.Fatalf("got %+v", st)
	}
}

func TestPlaceBody(t *testing.T) {
	inst := broker.Instrument{Exchange: "NFO", Symbol: "NIFTY27OCT2625050CE", BrokerToken: "40125"}
	body := newBody(broker.Order{Instrument: inst, Side: broker.Sell, Product: broker.NRML, Type: broker.StopMkt, Quantity: 75, TriggerPrice: 120.5})
	if body.Variety != "STOPLOSS" || body.OrderType != "STOPLOSS_MARKET" || body.ProductType != "CARRYFORWARD" ||
		body.Quantity != "75" || body.TriggerPrice != "120.5" || body.Price != "0" || body.SymbolToken != "40125" {
		t.Fatalf("got %+v", body)
	}
}

func TestStreamFrames(t *testing.T) {
	a := &Angel{catalog: &catalog{}}
	if _, ok, err := a.update([]byte("pong")); ok || err != nil {
		t.Fatal("pong must be ignored")
	}
	if _, ok, err := a.update([]byte(`{"status-code":"200","order-status":"AB00","orderData":{"orderid":""}}`)); ok || err != nil {
		t.Fatal("connect frame must be ignored")
	}
	st, ok, err := a.update([]byte(`{"status-code":"200","order-status":"AB05","orderData":{"orderid":"201020000000081","orderstatus":"complete","filledshares":"75","quantity":"75"}}`))
	if err != nil || !ok || st.Status != broker.Complete || st.FilledQuantity != 75 {
		t.Fatalf("got %+v ok=%v err=%v", st, ok, err)
	}
	if _, _, err := a.update([]byte(`{"status-code":"401","error-message":"Invalid token"}`)); !broker.Is(err, broker.CodeSessionExpired) {
		t.Fatalf("want session expired, got %v", err)
	}
}

func TestNextMidnight(t *testing.T) {
	now := time.Date(2026, 10, 20, 23, 59, 0, 0, ist)
	if got := nextMidnight(now); !got.Equal(time.Date(2026, 10, 21, 0, 0, 0, 0, ist)) {
		t.Fatalf("got %v", got)
	}
	if got := untilRefresh(time.Date(2026, 10, 20, 8, 0, 0, 0, ist)); got != 24*time.Hour {
		t.Fatalf("got %v", got)
	}
}
