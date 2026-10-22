package angel

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"trade-hub/internal/broker"
)

const (
	placePath  = "/rest/secure/angelbroking/order/v1/placeOrder"
	modifyPath = "/rest/secure/angelbroking/order/v1/modifyOrder"
	cancelPath = "/rest/secure/angelbroking/order/v1/cancelOrder"
	bookPath   = "/rest/secure/angelbroking/order/v1/getOrderBook"
	tradesPath = "/rest/secure/angelbroking/order/v1/getTradeBook"
)

type tradeRow struct {
	OrderID         string `json:"orderid"`
	FillID          string `json:"fillid"`
	TradingSymbol   string `json:"tradingsymbol"`
	SymbolToken     string `json:"symboltoken"`
	Exchange        string `json:"exchange"`
	TransactionType string `json:"transactiontype"`
	ProductType     string `json:"producttype"`
	FillSize        num    `json:"fillsize"`
	FillPrice       num    `json:"fillprice"`
	FillTime        string `json:"filltime"`
}

type orderBody struct {
	Variety         string `json:"variety"`
	OrderID         string `json:"orderid,omitempty"`
	TradingSymbol   string `json:"tradingsymbol"`
	SymbolToken     string `json:"symboltoken"`
	Exchange        string `json:"exchange"`
	TransactionType string `json:"transactiontype"`
	OrderType       string `json:"ordertype"`
	ProductType     string `json:"producttype"`
	Duration        string `json:"duration"`
	Price           string `json:"price"`
	TriggerPrice    string `json:"triggerprice"`
	Quantity        string `json:"quantity"`
	SquareOff       string `json:"squareoff,omitempty"`
	StopLoss        string `json:"stoploss,omitempty"`
	ScripConsent    string `json:"scripconsent,omitempty"`
	OrderTag        string `json:"ordertag,omitempty"`
}

type bookRow struct {
	OrderID         string `json:"orderid"`
	OrderTag        string `json:"ordertag"`
	TradingSymbol   string `json:"tradingsymbol"`
	SymbolToken     string `json:"symboltoken"`
	Exchange        string `json:"exchange"`
	TransactionType string `json:"transactiontype"`
	OrderType       string `json:"ordertype"`
	ProductType     string `json:"producttype"`
	Quantity        num    `json:"quantity"`
	FilledShares    num    `json:"filledshares"`
	AveragePrice    num    `json:"averageprice"`
	Price           num    `json:"price"`
	TriggerPrice    num    `json:"triggerprice"`
	OrderStatus     string `json:"orderstatus"`
	Text            string `json:"text"`
	UpdateTime      string `json:"updatetime"`
}

func newBody(o broker.Order) orderBody {
	t := orderTypes[o.Type]
	return orderBody{
		Variety: t.variety, TradingSymbol: o.Instrument.Symbol, SymbolToken: o.Instrument.BrokerToken,
		Exchange: o.Instrument.Exchange, TransactionType: string(o.Side), OrderType: t.name,
		ProductType: products[o.Product], Duration: "DAY", Price: money(o.Price),
		TriggerPrice: money(o.TriggerPrice), Quantity: strconv.Itoa(o.Quantity),
	}
}

func (a *Angel) Place(ctx context.Context, s broker.Session, o broker.Order) (string, error) {
	body := newBody(o)
	body.SquareOff, body.StopLoss, body.ScripConsent, body.OrderTag = "0", "0", "yes", o.OrderTag
	var data struct {
		OrderID string `json:"orderid"`
	}
	err := a.do(ctx, s, http.MethodPost, placePath, body, &data)
	return data.OrderID, err
}

func (a *Angel) Modify(ctx context.Context, s broker.Session, m broker.Modify) error {
	body := newBody(m.Order)
	body.OrderID = m.OrderID
	return a.do(ctx, s, http.MethodPost, modifyPath, body, nil)
}

func (a *Angel) Cancel(ctx context.Context, s broker.Session, c broker.Cancel) error {
	variety := "NORMAL"
	if t, ok := orderTypes[c.Type]; ok {
		variety = t.variety
	}
	return a.do(ctx, s, http.MethodPost, cancelPath, map[string]string{"variety": variety, "orderid": c.OrderID}, nil)
}

func (a *Angel) Orders(ctx context.Context, s broker.Session) ([]broker.OrderStatus, error) {
	var rows []bookRow
	if err := a.do(ctx, s, http.MethodGet, bookPath, nil, &rows); err != nil {
		return nil, err
	}
	out := make([]broker.OrderStatus, 0, len(rows))
	for _, r := range rows {
		out = append(out, a.orderStatus(r))
	}
	return out, nil
}

func (a *Angel) orderStatus(r bookRow) broker.OrderStatus {
	return broker.OrderStatus{
		OrderID: r.OrderID, OrderTag: r.OrderTag, Token: a.catalog.canonical(r.Exchange, r.SymbolToken),
		Exchange: r.Exchange, Symbol: r.TradingSymbol, Side: broker.Side(r.TransactionType),
		Product: product(r.ProductType), Type: orderType(r.OrderType), Quantity: int(r.Quantity),
		FilledQuantity: int(r.FilledShares), Price: float64(r.Price), TriggerPrice: float64(r.TriggerPrice),
		AveragePrice: float64(r.AveragePrice), Status: status(r.OrderStatus), Message: strings.TrimSpace(r.Text),
		UpdatedAt: parseTime(r.UpdateTime),
	}
}

func (a *Angel) Trades(ctx context.Context, s broker.Session) ([]broker.Trade, error) {
	var rows []tradeRow
	if err := a.do(ctx, s, http.MethodGet, tradesPath, nil, &rows); err != nil {
		return nil, err
	}
	var book map[string]bookRow
	out := make([]broker.Trade, 0, len(rows))
	for _, r := range rows {
		if r.SymbolToken == "" {
			if book == nil {
				book = a.bookByID(ctx, s)
			}
			if o, ok := book[r.OrderID]; ok {
				r.SymbolToken, r.Exchange = o.SymbolToken, o.Exchange
			}
		}
		out = append(out, broker.Trade{
			TradeID: r.FillID, OrderID: r.OrderID, Token: a.catalog.canonical(r.Exchange, r.SymbolToken),
			Exchange: r.Exchange, Symbol: r.TradingSymbol, Side: broker.Side(r.TransactionType),
			Product: product(r.ProductType), Quantity: int(r.FillSize), Price: float64(r.FillPrice), Time: r.FillTime,
		})
	}
	return out, nil
}

func (a *Angel) bookByID(ctx context.Context, s broker.Session) map[string]bookRow {
	var rows []bookRow
	out := map[string]bookRow{}
	if err := a.do(ctx, s, http.MethodGet, bookPath, nil, &rows); err != nil {
		return out
	}
	for _, r := range rows {
		out[r.OrderID] = r
	}
	return out
}
