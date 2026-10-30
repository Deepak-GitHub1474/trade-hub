package groww

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"trade-hub/internal/broker"
)

const (
	placePath     = "/v1/order/create"
	modifyPath    = "/v1/order/modify"
	cancelPath    = "/v1/order/cancel"
	bookPath      = "/v1/order/list"
	detailPath    = "/v1/order/detail/"
	referencePath = "/v1/order/status/reference/"
	tradesPath    = "/v1/order/trades/"
	pageSize      = 100
	tradePageSize = 50
	maxPages      = 20
	tradeReadGap  = 100 * time.Millisecond
)

type tradeRow struct {
	TradeID   string  `json:"groww_trade_id"`
	Quantity  int     `json:"quantity"`
	Price     float64 `json:"price"`
	TradeTime string  `json:"trade_date_time"`
	CreatedAt string  `json:"created_at"`
}

type orderRow struct {
	OrderID         string  `json:"groww_order_id"`
	Reference       string  `json:"order_reference_id"`
	Status          string  `json:"order_status"`
	Remark          string  `json:"remark"`
	TradingSymbol   string  `json:"trading_symbol"`
	Exchange        string  `json:"exchange"`
	Segment         string  `json:"segment"`
	TransactionType string  `json:"transaction_type"`
	OrderType       string  `json:"order_type"`
	Product         string  `json:"product"`
	Quantity        int     `json:"quantity"`
	FilledQuantity  int     `json:"filled_quantity"`
	Price           float64 `json:"price"`
	TriggerPrice    float64 `json:"trigger_price"`
	AveragePrice    float64 `json:"average_fill_price"`
	CreatedAt       string  `json:"created_at"`
	ExchangeTime    string  `json:"exchange_time"`
}

type placeBody struct {
	TradingSymbol   string  `json:"trading_symbol"`
	Quantity        int     `json:"quantity"`
	Price           float64 `json:"price,omitempty"`
	TriggerPrice    float64 `json:"trigger_price,omitempty"`
	Validity        string  `json:"validity"`
	Exchange        string  `json:"exchange"`
	Segment         string  `json:"segment"`
	Product         string  `json:"product"`
	OrderType       string  `json:"order_type"`
	TransactionType string  `json:"transaction_type"`
	Reference       string  `json:"order_reference_id"`
}

func placeRequest(o broker.Order) placeBody {
	return placeBody{
		TradingSymbol: o.Instrument.Symbol, Quantity: o.Quantity, Price: money(o.Price),
		TriggerPrice: money(o.TriggerPrice), Validity: "DAY", Exchange: o.Instrument.Exchange,
		Segment: segmentOf(o.Instrument.Kind), Product: string(o.Product), OrderType: orderType(o.Type),
		TransactionType: string(o.Side), Reference: o.OrderTag,
	}
}

func (g *Groww) Place(ctx context.Context, s broker.Session, o broker.Order) (string, error) {
	var data struct {
		OrderID string `json:"groww_order_id"`
		Status  string `json:"order_status"`
		Remark  string `json:"remark"`
	}
	err := g.do(ctx, s, http.MethodPost, placePath, placeRequest(o), &data)
	if err == errDuplicate && o.OrderTag != "" {
		return g.byReference(ctx, s, o.OrderTag, segmentOf(o.Instrument.Kind))
	}
	if err == nil && strings.EqualFold(data.Status, "FAILED") {
		return data.OrderID, broker.Refused(strings.TrimSpace(data.Remark))
	}
	return data.OrderID, err
}

func (g *Groww) byReference(ctx context.Context, s broker.Session, ref, segment string) (string, error) {
	var data struct {
		OrderID string `json:"groww_order_id"`
	}
	err := g.do(ctx, s, http.MethodGet, referencePath+url.PathEscape(ref)+"?segment="+segment, nil, &data)
	return data.OrderID, err
}

func (g *Groww) Modify(ctx context.Context, s broker.Session, m broker.Modify) error {
	body := map[string]any{
		"groww_order_id": m.OrderID, "segment": segmentOf(m.Instrument.Kind), "order_type": orderType(m.Type),
		"quantity": m.Quantity, "price": money(m.Price),
	}
	if m.TriggerPrice > 0 {
		body["trigger_price"] = money(m.TriggerPrice)
	}
	return g.do(ctx, s, http.MethodPost, modifyPath, body, nil)
}

func (g *Groww) Cancel(ctx context.Context, s broker.Session, c broker.Cancel) error {
	if c.Instrument.Token == "" {
		return broker.Invalid("Groww needs the instrument to cancel an order.")
	}
	body := map[string]string{"groww_order_id": c.OrderID, "segment": segmentOf(c.Instrument.Kind)}
	return g.do(ctx, s, http.MethodPost, cancelPath, body, nil)
}

func (g *Groww) Orders(ctx context.Context, s broker.Session) ([]broker.OrderStatus, error) {
	rows, err := g.book(ctx, s)
	if err != nil {
		return nil, err
	}
	out := make([]broker.OrderStatus, 0, len(rows))
	for _, r := range rows {
		out = append(out, g.orderStatus(r))
	}
	return out, nil
}

func (g *Groww) book(ctx context.Context, s broker.Session) ([]orderRow, error) {
	var rows []orderRow
	for _, segment := range segments {
		for page := 0; page < maxPages; page++ {
			var data struct {
				List []orderRow `json:"order_list"`
			}
			path := bookPath + "?segment=" + segment + "&page=" + strconv.Itoa(page) + "&page_size=" + strconv.Itoa(pageSize)
			if err := g.do(ctx, s, http.MethodGet, path, nil, &data); err != nil {
				return nil, err
			}
			for i := range data.List {
				if data.List[i].Segment == "" {
					data.List[i].Segment = segment
				}
			}
			rows = append(rows, data.List...)
			if len(data.List) < pageSize {
				break
			}
		}
	}
	return rows, nil
}

func (g *Groww) detail(ctx context.Context, s broker.Session, id, segment string) (broker.OrderStatus, error) {
	var r orderRow
	if err := g.do(ctx, s, http.MethodGet, detailPath+url.PathEscape(id)+"?segment="+segment, nil, &r); err != nil {
		return broker.OrderStatus{}, err
	}
	if r.Segment == "" {
		r.Segment = segment
	}
	return g.orderStatus(r), nil
}

func (g *Groww) orderStatus(r orderRow) broker.OrderStatus {
	when := r.ExchangeTime
	if when == "" {
		when = r.CreatedAt
	}
	token := g.catalog.canonical(r.Exchange, r.TradingSymbol)
	return broker.OrderStatus{
		OrderID: r.OrderID, OrderTag: r.Reference, Token: token, Exchange: venue(token, r.Exchange),
		Symbol: r.TradingSymbol, Side: broker.Side(strings.ToUpper(r.TransactionType)), Product: product(r.Product),
		Type: parseOrderType(r.OrderType), Quantity: r.Quantity, FilledQuantity: r.FilledQuantity,
		Price: r.Price, TriggerPrice: r.TriggerPrice, AveragePrice: r.AveragePrice, Status: status(r.Status),
		Message: strings.TrimSpace(r.Remark), UpdatedAt: parseTime(when),
	}
}

func (g *Groww) Trades(ctx context.Context, s broker.Session) ([]broker.Trade, error) {
	rows, err := g.book(ctx, s)
	if err != nil {
		return nil, err
	}
	out := []broker.Trade{}
	read := 0
	for _, r := range rows {
		if r.FilledQuantity == 0 {
			continue
		}
		if read > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(tradeReadGap):
			}
		}
		read++
		fills, err := g.fills(ctx, s, r)
		if err != nil && !broker.Is(err, broker.CodeRejected) {
			return nil, err
		}
		if len(fills) == 0 {
			fills = []broker.Trade{g.orderTrade(r)}
		}
		out = append(out, fills...)
	}
	return out, nil
}

func (g *Groww) fills(ctx context.Context, s broker.Session, r orderRow) ([]broker.Trade, error) {
	st := g.orderStatus(r)
	var out []broker.Trade
	for page := 0; page < maxPages; page++ {
		var data struct {
			List []tradeRow `json:"trade_list"`
		}
		path := tradesPath + url.PathEscape(r.OrderID) + "?segment=" + r.Segment +
			"&page=" + strconv.Itoa(page) + "&page_size=" + strconv.Itoa(tradePageSize)
		if err := g.do(ctx, s, http.MethodGet, path, nil, &data); err != nil {
			return nil, err
		}
		for _, t := range data.List {
			when := t.TradeTime
			if when == "" {
				when = t.CreatedAt
			}
			out = append(out, broker.Trade{
				TradeID: t.TradeID, OrderID: r.OrderID, Token: st.Token, Exchange: st.Exchange, Symbol: r.TradingSymbol,
				Side: st.Side, Product: st.Product, Quantity: t.Quantity, Price: t.Price,
				Time: parseTime(when).Format("15:04:05"),
			})
		}
		if len(data.List) < tradePageSize {
			break
		}
	}
	return out, nil
}

func (g *Groww) orderTrade(r orderRow) broker.Trade {
	st := g.orderStatus(r)
	return broker.Trade{
		TradeID: r.OrderID, OrderID: r.OrderID, Token: st.Token, Exchange: st.Exchange, Symbol: r.TradingSymbol,
		Side: st.Side, Product: st.Product, Quantity: r.FilledQuantity, Price: r.AveragePrice,
		Time: st.UpdatedAt.Format("15:04:05"),
	}
}

func venue(token, exchange string) string {
	if i := strings.IndexByte(token, ':'); i > 0 {
		return token[:i]
	}
	return exchange
}
