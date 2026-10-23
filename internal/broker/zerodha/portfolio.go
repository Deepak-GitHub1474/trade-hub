package zerodha

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"strconv"

	"trade-hub/internal/broker"
)

const (
	positionsPath = "/portfolio/positions"
	holdingsPath  = "/portfolio/holdings"
	fundsPath     = "/user/margins/equity"
	marginPath    = "/margins/basket?consider_positions=false&mode=compact"
)

type positionRow struct {
	Exchange          string  `json:"exchange"`
	InstrumentToken   int64   `json:"instrument_token"`
	TradingSymbol     string  `json:"tradingsymbol"`
	Product           string  `json:"product"`
	Quantity          int     `json:"quantity"`
	OvernightQuantity int     `json:"overnight_quantity"`
	BuyQuantity       int     `json:"buy_quantity"`
	SellQuantity      int     `json:"sell_quantity"`
	BuyPrice          float64 `json:"buy_price"`
	SellPrice         float64 `json:"sell_price"`
	BuyValue          float64 `json:"buy_value"`
	SellValue         float64 `json:"sell_value"`
	AveragePrice      float64 `json:"average_price"`
}

type holdingRow struct {
	Exchange           string  `json:"exchange"`
	InstrumentToken    int64   `json:"instrument_token"`
	TradingSymbol      string  `json:"tradingsymbol"`
	ISIN               string  `json:"isin"`
	Quantity           int     `json:"quantity"`
	T1Quantity         int     `json:"t1_quantity"`
	CollateralQuantity int     `json:"collateral_quantity"`
	AveragePrice       float64 `json:"average_price"`
	LastPrice          float64 `json:"last_price"`
	ClosePrice         float64 `json:"close_price"`
	PnL                float64 `json:"pnl"`
}

func (z *Zerodha) Positions(ctx context.Context, s broker.Session) ([]broker.Position, error) {
	var data struct {
		Net []positionRow `json:"net"`
	}
	if err := z.do(ctx, s, http.MethodGet, positionsPath, nil, &data); err != nil {
		return nil, err
	}
	out := make([]broker.Position, 0, len(data.Net))
	for _, r := range data.Net {
		out = append(out, broker.Position{
			Token: z.catalog.canonical(r.Exchange, r.InstrumentToken), Exchange: r.Exchange, Symbol: r.TradingSymbol,
			Product: product(r.Product), Quantity: r.Quantity, OvernightQuantity: r.OvernightQuantity,
			BuyQuantity: r.BuyQuantity, SellQuantity: r.SellQuantity, BuyPrice: r.BuyPrice, SellPrice: r.SellPrice,
			BuyValue: r.BuyValue, SellValue: r.SellValue, AveragePrice: r.AveragePrice,
		})
	}
	return out, nil
}

func (z *Zerodha) Holdings(ctx context.Context, s broker.Session) ([]broker.Holding, error) {
	var rows []holdingRow
	if err := z.do(ctx, s, http.MethodGet, holdingsPath, nil, &rows); err != nil {
		return nil, err
	}
	out := make([]broker.Holding, 0, len(rows))
	for _, r := range rows {
		out = append(out, broker.Holding{
			Token: z.catalog.canonical(r.Exchange, r.InstrumentToken), Exchange: r.Exchange, Symbol: r.TradingSymbol,
			ISIN: r.ISIN, Quantity: r.Quantity + r.CollateralQuantity, T1Quantity: r.T1Quantity,
			AveragePrice: r.AveragePrice, LastPrice: r.LastPrice, ClosePrice: r.ClosePrice, PnL: r.PnL,
		})
	}
	return out, nil
}

func (z *Zerodha) Funds(ctx context.Context, s broker.Session) (broker.Funds, error) {
	var data struct {
		Available struct {
			LiveBalance    float64 `json:"live_balance"`
			OpeningBalance float64 `json:"opening_balance"`
			Collateral     float64 `json:"collateral"`
			IntradayPayin  float64 `json:"intraday_payin"`
		} `json:"available"`
		Utilised struct {
			Debits        float64 `json:"debits"`
			Exposure      float64 `json:"exposure"`
			Span          float64 `json:"span"`
			OptionPremium float64 `json:"option_premium"`
			Payout        float64 `json:"payout"`
			Realised      float64 `json:"m2m_realised"`
			Unrealised    float64 `json:"m2m_unrealised"`
		} `json:"utilised"`
	}
	if err := z.do(ctx, s, http.MethodGet, fundsPath, nil, &data); err != nil {
		return broker.Funds{}, err
	}
	return broker.Funds{
		Available: data.Available.LiveBalance, Used: data.Utilised.Debits,
		OpeningBalance: data.Available.OpeningBalance + data.Available.IntradayPayin,
		PayIn:          data.Available.IntradayPayin, PayOut: data.Utilised.Payout, Collateral: data.Available.Collateral,
		Span: data.Utilised.Span, Exposure: data.Utilised.Exposure, OptionPremium: data.Utilised.OptionPremium,
		RealisedPnL: data.Utilised.Realised, UnrealisedPnL: data.Utilised.Unrealised,
	}, nil
}

func (z *Zerodha) Margin(ctx context.Context, s broker.Session, orders []broker.Order) (float64, error) {
	legs := make([]any, len(orders))
	for i, o := range orders {
		legs[i] = map[string]any{
			"exchange": o.Instrument.Exchange, "tradingsymbol": o.Instrument.Symbol,
			"transaction_type": string(o.Side), "variety": "regular", "product": string(o.Product),
			"order_type": string(o.Type), "quantity": o.Quantity, "price": o.Price, "trigger_price": o.TriggerPrice,
		}
	}
	var data struct {
		Initial struct {
			Total float64 `json:"total"`
		} `json:"initial"`
		Final struct {
			Total float64 `json:"total"`
		} `json:"final"`
	}
	if err := z.do(ctx, s, http.MethodPost, marginPath, legs, &data); err != nil {
		return 0, err
	}
	total := data.Final.Total
	if total == 0 {
		total = data.Initial.Total
	}
	return math.Round(total*100) / 100, nil
}

func (z *Zerodha) Convert(ctx context.Context, s broker.Session, c broker.Convert) error {
	kind := "day"
	if c.Overnight {
		kind = "overnight"
	}
	form := url.Values{
		"tradingsymbol": {c.Instrument.Symbol}, "exchange": {c.Instrument.Exchange},
		"transaction_type": {string(c.Side)}, "position_type": {kind}, "quantity": {strconv.Itoa(c.Quantity)},
		"old_product": {string(c.From)}, "new_product": {string(c.To)},
	}
	return z.do(ctx, s, http.MethodPut, positionsPath, form, nil)
}
