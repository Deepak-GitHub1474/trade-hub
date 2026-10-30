package zerodha

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"trade-hub/internal/broker"
)

const (
	placePath  = "/orders/regular"
	bookPath   = "/orders"
	tradesPath = "/trades"
)

type orderRow struct {
	OrderID         string  `json:"order_id"`
	Tag             string  `json:"tag"`
	Status          string  `json:"status"`
	StatusMessage   string  `json:"status_message"`
	TradingSymbol   string  `json:"tradingsymbol"`
	Exchange        string  `json:"exchange"`
	InstrumentToken int64   `json:"instrument_token"`
	TransactionType string  `json:"transaction_type"`
	OrderType       string  `json:"order_type"`
	Product         string  `json:"product"`
	Quantity        int     `json:"quantity"`
	FilledQuantity  int     `json:"filled_quantity"`
	Price           float64 `json:"price"`
	TriggerPrice    float64 `json:"trigger_price"`
	AveragePrice    float64 `json:"average_price"`
	OrderTimestamp  string  `json:"order_timestamp"`
	ExchangeTime    string  `json:"exchange_update_timestamp"`
}

type tradeRow struct {
	TradeID         string  `json:"trade_id"`
	OrderID         string  `json:"order_id"`
	Exchange        string  `json:"exchange"`
	TradingSymbol   string  `json:"tradingsymbol"`
	InstrumentToken int64   `json:"instrument_token"`
	Product         string  `json:"product"`
	TransactionType string  `json:"transaction_type"`
	Quantity        int     `json:"quantity"`
	AveragePrice    float64 `json:"average_price"`
	FillTimestamp   string  `json:"fill_timestamp"`
}

func placeForm(o broker.Order) url.Values {
	form := url.Values{
		"tradingsymbol":     {o.Instrument.Symbol},
		"exchange":          {o.Instrument.Exchange},
		"transaction_type":  {string(o.Side)},
		"order_type":        {string(o.Type)},
		"product":           {string(o.Product)},
		"quantity":          {strconv.Itoa(o.Quantity)},
		"price":             {money(o.Price)},
		"trigger_price":     {money(o.TriggerPrice)},
		"validity":          {"DAY"},
		"market_protection": {"-1"},
	}
	if o.OrderTag != "" {
		form.Set("tag", o.OrderTag)
	}
	return form
}

func modifyForm(m broker.Modify) url.Values {
	form := url.Values{
		"order_type": {string(m.Type)},
		"quantity":   {strconv.Itoa(m.Quantity)},
		"price":      {money(m.Price)},
		"validity":   {"DAY"},
	}
	if m.TriggerPrice > 0 {
		form.Set("trigger_price", money(m.TriggerPrice))
	}
	return form
}

func (z *Zerodha) Place(ctx context.Context, s broker.Session, o broker.Order) (string, error) {
	var data struct {
		OrderID string `json:"order_id"`
	}
	err := z.do(ctx, s, http.MethodPost, placePath, placeForm(o), &data)
	return data.OrderID, err
}

func (z *Zerodha) Modify(ctx context.Context, s broker.Session, m broker.Modify) error {
	return z.do(ctx, s, http.MethodPut, placePath+"/"+url.PathEscape(m.OrderID), modifyForm(m), nil)
}

func (z *Zerodha) Cancel(ctx context.Context, s broker.Session, c broker.Cancel) error {
	return z.do(ctx, s, http.MethodDelete, placePath+"/"+url.PathEscape(c.OrderID), nil, nil)
}

func (z *Zerodha) Orders(ctx context.Context, s broker.Session) ([]broker.OrderStatus, error) {
	var rows []orderRow
	if err := z.do(ctx, s, http.MethodGet, bookPath, nil, &rows); err != nil {
		return nil, err
	}
	out := make([]broker.OrderStatus, 0, len(rows))
	for _, r := range rows {
		out = append(out, z.orderStatus(r))
	}
	return out, nil
}

func (z *Zerodha) orderStatus(r orderRow) broker.OrderStatus {
	when := r.ExchangeTime
	if when == "" {
		when = r.OrderTimestamp
	}
	return broker.OrderStatus{
		OrderID: r.OrderID, OrderTag: r.Tag, Token: z.catalog.canonical(r.Exchange, r.InstrumentToken),
		Exchange: r.Exchange, Symbol: r.TradingSymbol, Side: broker.Side(r.TransactionType),
		Product: product(r.Product), Type: orderType(r.OrderType), Quantity: r.Quantity,
		FilledQuantity: r.FilledQuantity, Price: r.Price, TriggerPrice: r.TriggerPrice,
		AveragePrice: r.AveragePrice, Status: status(r.Status), Message: strings.TrimSpace(r.StatusMessage),
		UpdatedAt: parseTime(when),
	}
}

func (z *Zerodha) Trades(ctx context.Context, s broker.Session) ([]broker.Trade, error) {
	var rows []tradeRow
	if err := z.do(ctx, s, http.MethodGet, tradesPath, nil, &rows); err != nil {
		return nil, err
	}
	out := make([]broker.Trade, 0, len(rows))
	for _, r := range rows {
		out = append(out, broker.Trade{
			TradeID: r.TradeID, OrderID: r.OrderID, Token: z.catalog.canonical(r.Exchange, r.InstrumentToken),
			Exchange: r.Exchange, Symbol: r.TradingSymbol, Side: broker.Side(r.TransactionType),
			Product: product(r.Product), Quantity: r.Quantity, Price: r.AveragePrice, Time: tradeTime(r.FillTimestamp),
		})
	}
	return out, nil
}
