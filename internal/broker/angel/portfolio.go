package angel

import (
	"context"
	"math"
	"net/http"
	"strconv"

	"trade-hub/internal/broker"
)

const (
	positionsPath = "/rest/secure/angelbroking/order/v1/getPosition"
	holdingsPath  = "/rest/secure/angelbroking/portfolio/v1/getAllHolding"
	fundsPath     = "/rest/secure/angelbroking/user/v1/getRMS"
	marginPath    = "/rest/secure/angelbroking/margin/v1/batch"
	convertPath   = "/rest/secure/angelbroking/order/v1/convertPosition"
)

type positionRow struct {
	Exchange      string `json:"exchange"`
	SymbolToken   string `json:"symboltoken"`
	TradingSymbol string `json:"tradingsymbol"`
	ProductType   string `json:"producttype"`
	NetQty        num    `json:"netqty"`
	BuyQty        num    `json:"buyqty"`
	SellQty       num    `json:"sellqty"`
	CarryBuyQty   num    `json:"cfbuyqty"`
	CarrySellQty  num    `json:"cfsellqty"`
	BuyAvg        num    `json:"totalbuyavgprice"`
	SellAvg       num    `json:"totalsellavgprice"`
	BuyValue      num    `json:"totalbuyvalue"`
	SellValue     num    `json:"totalsellvalue"`
	NetPrice      num    `json:"avgnetprice"`
}

type holdingRow struct {
	Exchange      string `json:"exchange"`
	SymbolToken   string `json:"symboltoken"`
	TradingSymbol string `json:"tradingsymbol"`
	ISIN          string `json:"isin"`
	Quantity      num    `json:"quantity"`
	T1Quantity    num    `json:"t1quantity"`
	AveragePrice  num    `json:"averageprice"`
	LTP           num    `json:"ltp"`
	Close         num    `json:"close"`
	PnL           num    `json:"profitandloss"`
}

func (a *Angel) Positions(ctx context.Context, s broker.Session) ([]broker.Position, error) {
	var rows []positionRow
	if err := a.do(ctx, s, http.MethodGet, positionsPath, nil, &rows); err != nil {
		return nil, err
	}
	out := make([]broker.Position, 0, len(rows))
	for _, r := range rows {
		out = append(out, broker.Position{
			Token: a.catalog.canonical(r.Exchange, r.SymbolToken), Exchange: r.Exchange, Symbol: r.TradingSymbol,
			Product: product(r.ProductType), Quantity: int(r.NetQty),
			OvernightQuantity: int(r.CarryBuyQty) - int(r.CarrySellQty),
			BuyQuantity:       int(r.BuyQty + r.CarryBuyQty), SellQuantity: int(r.SellQty + r.CarrySellQty),
			BuyPrice: float64(r.BuyAvg), SellPrice: float64(r.SellAvg), BuyValue: float64(r.BuyValue),
			SellValue: float64(r.SellValue), AveragePrice: float64(r.NetPrice),
		})
	}
	return out, nil
}

func (a *Angel) Holdings(ctx context.Context, s broker.Session) ([]broker.Holding, error) {
	var data struct {
		Holdings []holdingRow `json:"holdings"`
	}
	if err := a.do(ctx, s, http.MethodGet, holdingsPath, nil, &data); err != nil {
		return nil, err
	}
	out := make([]broker.Holding, 0, len(data.Holdings))
	for _, r := range data.Holdings {
		out = append(out, broker.Holding{
			Token: a.catalog.canonical(r.Exchange, r.SymbolToken), Exchange: r.Exchange, Symbol: r.TradingSymbol,
			ISIN: r.ISIN, Quantity: int(r.Quantity), T1Quantity: int(r.T1Quantity),
			AveragePrice: float64(r.AveragePrice), LastPrice: float64(r.LTP), ClosePrice: float64(r.Close),
			PnL: float64(r.PnL),
		})
	}
	return out, nil
}

func (a *Angel) Funds(ctx context.Context, s broker.Session) (broker.Funds, error) {
	var data struct {
		Cash          num `json:"availablecash"`
		Utilised      num `json:"utiliseddebits"`
		Available     num `json:"net"`
		PayIn         num `json:"availableintradaypayin"`
		PayOut        num `json:"utilisedpayout"`
		Collateral    num `json:"collateral"`
		Span          num `json:"utilisedspan"`
		Exposure      num `json:"utilisedexposure"`
		OptionPremium num `json:"utilisedoptionpremium"`
		Realised      num `json:"m2mrealized"`
		Unrealised    num `json:"m2munrealized"`
	}
	if err := a.do(ctx, s, http.MethodGet, fundsPath, nil, &data); err != nil {
		return broker.Funds{}, err
	}
	return broker.Funds{
		Available: float64(data.Available), Used: float64(data.Utilised),
		OpeningBalance: float64(data.Cash + data.Utilised), PayIn: float64(data.PayIn),
		PayOut: float64(data.PayOut), Collateral: float64(data.Collateral), Span: float64(data.Span),
		Exposure: float64(data.Exposure), OptionPremium: float64(data.OptionPremium),
		RealisedPnL: float64(data.Realised), UnrealisedPnL: float64(data.Unrealised),
	}, nil
}

func (a *Angel) Margin(ctx context.Context, s broker.Session, orders []broker.Order) (float64, error) {
	legs := make([]any, len(orders))
	for i, o := range orders {
		legs[i] = map[string]any{
			"exchange": o.Instrument.Exchange, "qty": o.Quantity, "price": o.Price,
			"productType": products[o.Product], "token": o.Instrument.BrokerToken,
			"tradeType": string(o.Side), "orderType": orderTypes[o.Type].name,
		}
	}
	var data struct {
		Total num `json:"totalMarginRequired"`
	}
	err := a.do(ctx, s, http.MethodPost, marginPath, map[string]any{"positions": legs}, &data)
	return math.Round(float64(data.Total)*100) / 100, err
}

func (a *Angel) Convert(ctx context.Context, s broker.Session, c broker.Convert) error {
	kind := "DAY"
	if c.Overnight {
		kind = "NET"
	}
	body := map[string]any{
		"exchange": c.Instrument.Exchange, "symboltoken": c.Instrument.BrokerToken,
		"tradingsymbol": c.Instrument.Symbol, "symbolname": "",
		"oldproducttype": products[c.From], "newproducttype": products[c.To],
		"transactiontype": string(c.Side), "quantity": strconv.Itoa(c.Quantity), "type": kind,
	}
	return a.do(ctx, s, http.MethodPost, convertPath, body, nil)
}
