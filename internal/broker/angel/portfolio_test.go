package angel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"trade-hub/internal/broker"
)

func portfolioServer(t *testing.T) *Angel {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case positionsPath:
			w.Write([]byte(`{"status":true,"data":[{"exchange":"NFO","symboltoken":"35003","tradingsymbol":"NIFTY27OCT2625000CE","producttype":"CARRYFORWARD","netqty":"75","buyqty":"75","sellqty":"0","cfbuyqty":"75","cfsellqty":"75","totalbuyavgprice":"120.5","totalsellavgprice":"118","totalbuyvalue":"18075","totalsellvalue":"8850","avgnetprice":"123"}]}`))
		case fundsPath:
			w.Write([]byte(`{"status":true,"data":{"net":"900","availablecash":"1000","utiliseddebits":"100","collateral":"50","utilisedspan":"60","utilisedexposure":"40","m2mrealized":"-5","m2munrealized":"12"}}`))
		case marginPath:
			var body struct {
				Positions []map[string]any `json:"positions"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			leg := body.Positions[0]
			if leg["productType"] != "CARRYFORWARD" || leg["tradeType"] != "SELL" || leg["orderType"] != "STOPLOSS_MARKET" || leg["token"] != "35003" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Write([]byte(`{"status":true,"data":{"totalMarginRequired":"14550.25"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return &Angel{net: broker.NewNetwork(0), base: srv.URL, catalog: &catalog{}}
}

func TestPositionsCarryForward(t *testing.T) {
	a := portfolioServer(t)
	rows, err := a.Positions(context.Background(), broker.Session{Token: "t", Key: "k"})
	if err != nil || len(rows) != 1 {
		t.Fatalf("got %v %v", rows, err)
	}
	p := rows[0]
	if p.Quantity != 75 || p.OvernightQuantity != 0 || p.BuyQuantity != 150 || p.SellQuantity != 75 ||
		p.BuyValue != 18075 || p.SellValue != 8850 || p.Product != broker.NRML {
		t.Fatalf("got %+v", p)
	}
}

func TestFundsBreakdown(t *testing.T) {
	a := portfolioServer(t)
	f, err := a.Funds(context.Background(), broker.Session{Token: "t", Key: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if f.Available != 900 || f.Used != 100 || f.OpeningBalance != 1100 || f.Collateral != 50 ||
		f.Span != 60 || f.Exposure != 40 || f.RealisedPnL != -5 || f.UnrealisedPnL != 12 {
		t.Fatalf("got %+v", f)
	}
}

func TestMargin(t *testing.T) {
	a := portfolioServer(t)
	inst := broker.Instrument{Exchange: "NFO", BrokerToken: "35003"}
	got, err := a.Margin(context.Background(), broker.Session{Token: "t", Key: "k"}, broker.Order{
		Instrument: inst, Side: broker.Sell, Product: broker.NRML, Type: broker.StopMkt, Quantity: 75, TriggerPrice: 100,
	})
	if err != nil || got != 14550.25 {
		t.Fatalf("got %v %v", got, err)
	}
}
