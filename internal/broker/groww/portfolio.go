package groww

import (
	"context"
	"math"
	"net/http"

	"trade-hub/internal/broker"
)

const (
	positionsPath = "/v1/positions/user"
	holdingsPath  = "/v1/holdings/user"
	fundsPath     = "/v1/margins/detail/user"
	marginPath    = "/v1/margins/detail/orders"
)

type positionRow struct {
	TradingSymbol   string  `json:"trading_symbol"`
	Exchange        string  `json:"exchange"`
	Product         string  `json:"product"`
	Quantity        int     `json:"quantity"`
	CreditQuantity  int     `json:"credit_quantity"`
	CreditPrice     float64 `json:"credit_price"`
	DebitQuantity   int     `json:"debit_quantity"`
	DebitPrice      float64 `json:"debit_price"`
	CarryCreditQty  int     `json:"carry_forward_credit_quantity"`
	CarryCreditPx   float64 `json:"carry_forward_credit_price"`
	CarryDebitQty   int     `json:"carry_forward_debit_quantity"`
	CarryDebitPx    float64 `json:"carry_forward_debit_price"`
	NetCarryForward int     `json:"net_carry_forward_quantity"`
	NetPrice        float64 `json:"net_price"`
}

type holdingRow struct {
	ISIN          string  `json:"isin"`
	TradingSymbol string  `json:"trading_symbol"`
	Quantity      float64 `json:"quantity"`
	T1Quantity    float64 `json:"t1_quantity"`
	AveragePrice  float64 `json:"average_price"`
}

func (g *Groww) Positions(ctx context.Context, s broker.Session) ([]broker.Position, error) {
	out := []broker.Position{}
	for _, segment := range segments {
		var data struct {
			Positions []positionRow `json:"positions"`
		}
		if err := g.do(ctx, s, http.MethodGet, positionsPath+"?segment="+segment, nil, &data); err != nil {
			return nil, err
		}
		for _, r := range data.Positions {
			out = append(out, g.position(r))
		}
	}
	return out, nil
}

func (g *Groww) position(r positionRow) broker.Position {
	buyQty, sellQty := r.CreditQuantity+r.CarryCreditQty, r.DebitQuantity+r.CarryDebitQty
	buyValue := float64(r.CreditQuantity)*r.CreditPrice + float64(r.CarryCreditQty)*r.CarryCreditPx
	sellValue := float64(r.DebitQuantity)*r.DebitPrice + float64(r.CarryDebitQty)*r.CarryDebitPx
	token := g.catalog.canonical(r.Exchange, r.TradingSymbol)
	return broker.Position{
		Token: token, Exchange: venue(token, r.Exchange), Symbol: r.TradingSymbol, Product: product(r.Product),
		Quantity: r.Quantity, OvernightQuantity: r.NetCarryForward, BuyQuantity: buyQty, SellQuantity: sellQty,
		BuyPrice: average(buyValue, buyQty), SellPrice: average(sellValue, sellQty),
		BuyValue: buyValue, SellValue: sellValue, AveragePrice: r.NetPrice,
	}
}

func (g *Groww) Holdings(ctx context.Context, s broker.Session) ([]broker.Holding, error) {
	var data struct {
		Holdings []holdingRow `json:"holdings"`
	}
	if err := g.do(ctx, s, http.MethodGet, holdingsPath, nil, &data); err != nil {
		return nil, err
	}
	out := make([]broker.Holding, 0, len(data.Holdings))
	for _, r := range data.Holdings {
		out = append(out, broker.Holding{
			Token: g.catalog.canonical("NSE", r.TradingSymbol), Exchange: "NSE", Symbol: r.TradingSymbol, ISIN: r.ISIN,
			Quantity: int(r.Quantity), T1Quantity: int(r.T1Quantity), AveragePrice: r.AveragePrice,
		})
	}
	return out, nil
}

func (g *Groww) Funds(ctx context.Context, s broker.Session) (broker.Funds, error) {
	var data struct {
		ClearCash           float64 `json:"clear_cash"`
		NetMarginUsed       float64 `json:"net_margin_used"`
		CollateralAvailable float64 `json:"collateral_available"`
		Fno                 struct {
			Span     float64 `json:"span_margin_used"`
			Exposure float64 `json:"exposure_margin_used"`
		} `json:"fno_margin_details"`
		Equity struct {
			CncAvailable float64 `json:"cnc_balance_available"`
		} `json:"equity_margin_details"`
	}
	if err := g.do(ctx, s, http.MethodGet, fundsPath, nil, &data); err != nil {
		return broker.Funds{}, err
	}
	available := data.Equity.CncAvailable
	if available == 0 {
		available = data.ClearCash
	}
	return broker.Funds{
		Available: available, Used: data.NetMarginUsed, OpeningBalance: data.ClearCash,
		Collateral: data.CollateralAvailable, Span: data.Fno.Span, Exposure: data.Fno.Exposure,
	}, nil
}

func (g *Groww) Margin(ctx context.Context, s broker.Session, orders []broker.Order) (float64, error) {
	bySegment := map[string][]any{}
	for _, o := range orders {
		leg := map[string]any{
			"trading_symbol": o.Instrument.Symbol, "transaction_type": string(o.Side), "quantity": o.Quantity,
			"order_type": orderType(o.Type), "product": string(o.Product), "exchange": o.Instrument.Exchange,
			"segment": segmentOf(o.Instrument.Kind),
		}
		if o.Price > 0 {
			leg["price"] = money(o.Price)
		}
		segment := segmentOf(o.Instrument.Kind)
		bySegment[segment] = append(bySegment[segment], leg)
	}
	total := 0.0
	for _, segment := range segments {
		legs := bySegment[segment]
		if len(legs) == 0 {
			continue
		}
		var data struct {
			Total float64 `json:"total_requirement"`
		}
		if err := g.do(ctx, s, http.MethodPost, marginPath+"?segment="+segment, legs, &data); err != nil {
			return 0, err
		}
		total += data.Total
	}
	return math.Round(total*100) / 100, nil
}

func (g *Groww) Convert(context.Context, broker.Session, broker.Convert) error {
	return broker.Refused("Groww does not support position conversion through its API. Convert it in the Groww app.")
}

func average(value float64, qty int) float64 {
	if qty == 0 {
		return 0
	}
	return math.Round(value/float64(qty)*100) / 100
}
