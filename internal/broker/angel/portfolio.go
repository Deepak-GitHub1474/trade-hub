package angel

import (
	"context"
	"net/http"

	"trade-hub/internal/broker"
)

const (
	positionsPath = "/rest/secure/angelbroking/order/v1/getPosition"
	holdingsPath  = "/rest/secure/angelbroking/portfolio/v1/getAllHolding"
	fundsPath     = "/rest/secure/angelbroking/user/v1/getRMS"
)

type positionRow struct {
	Exchange      string `json:"exchange"`
	SymbolToken   string `json:"symboltoken"`
	TradingSymbol string `json:"tradingsymbol"`
	ProductType   string `json:"producttype"`
	NetQty        num    `json:"netqty"`
	BuyQty        num    `json:"buyqty"`
	SellQty       num    `json:"sellqty"`
	BuyAvg        num    `json:"totalbuyavgprice"`
	SellAvg       num    `json:"totalsellavgprice"`
	NetPrice      num    `json:"avgnetprice"`
	LTP           num    `json:"ltp"`
	Realised      num    `json:"realised"`
	Unrealised    num    `json:"unrealised"`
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
			Product: product(r.ProductType), Quantity: int(r.NetQty), BuyQuantity: int(r.BuyQty),
			SellQuantity: int(r.SellQty), BuyPrice: float64(r.BuyAvg), SellPrice: float64(r.SellAvg),
			AveragePrice: float64(r.NetPrice), LastPrice: float64(r.LTP), Realised: float64(r.Realised),
			Unrealised: float64(r.Unrealised),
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
		Cash      num `json:"availablecash"`
		Utilised  num `json:"utiliseddebits"`
		Available num `json:"net"`
	}
	if err := a.do(ctx, s, http.MethodGet, fundsPath, nil, &data); err != nil {
		return broker.Funds{}, err
	}
	return broker.Funds{Available: float64(data.Available), Used: float64(data.Utilised), Total: float64(data.Cash)}, nil
}
