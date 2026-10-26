package angel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"trade-hub/internal/broker"
)

func TestTradesBorrowTokenFromBook(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case tradesPath:
			w.Write([]byte(`{"status":true,"data":[{"orderid":"O1","fillid":"F1","tradingsymbol":"PNB-EQ","transactiontype":"BUY","producttype":"DELIVERY","fillsize":"2","fillprice":"121.5","filltime":"10:15:02"}]}`))
		case bookPath:
			w.Write([]byte(`{"status":true,"data":[{"orderid":"O1","symboltoken":"10666","exchange":"NSE"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := &catalog{byBroker: map[string]string{"NSE|10666": "NSE:EQ:PNB"}}
	a := &Angel{net: broker.NewNetwork(0), base: srv.URL, catalog: c}
	rows, err := a.Trades(context.Background(), broker.Session{Token: "t", Key: "k"})
	if err != nil || len(rows) != 1 {
		t.Fatalf("got %v %v", rows, err)
	}
	tr := rows[0]
	if tr.Token != "NSE:EQ:PNB" || tr.Exchange != "NSE" || tr.Quantity != 2 || tr.Price != 121.5 ||
		tr.Side != broker.Buy || tr.Product != broker.CNC || tr.TradeID != "F1" || tr.Time != "10:15:02" {
		t.Fatalf("got %+v", tr)
	}
}
