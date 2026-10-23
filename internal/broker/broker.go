package broker

import (
	"context"
	"fmt"
	"time"
)

type (
	Side      string
	Product   string
	OrderType string
	Status    string
)

const (
	Buy  Side = "BUY"
	Sell Side = "SELL"

	MIS  Product = "MIS"
	CNC  Product = "CNC"
	NRML Product = "NRML"

	Market    OrderType = "MARKET"
	Limit     OrderType = "LIMIT"
	StopLimit OrderType = "SL"
	StopMkt   OrderType = "SL-M"

	Open           Status = "OPEN"
	TriggerPending Status = "TRIGGER_PENDING"
	Complete       Status = "COMPLETE"
	Cancelled      Status = "CANCELLED"
	Rejected       Status = "REJECTED"
)

const (
	KindEquity = "EQ"
	KindFuture = "FUT"
	KindOption = "OPT"
)

type Credentials map[string]string

type Session struct {
	Token     string    `json:"token"`
	Key       string    `json:"key"`
	ExpiresAt time.Time `json:"expires_at"`
}

type Instrument struct {
	Token       string
	Exchange    string
	Kind        string
	Symbol      string
	BrokerToken string
	LotSize     int
	TickSize    float64
}

type Order struct {
	OrderTag     string
	Instrument   Instrument
	Side         Side
	Product      Product
	Type         OrderType
	Quantity     int
	Price        float64
	TriggerPrice float64
}

type Modify struct {
	OrderID string
	Order
}

type Cancel struct {
	OrderID    string
	Type       OrderType
	Instrument Instrument
}

type Convert struct {
	Instrument Instrument
	Side       Side
	Quantity   int
	From       Product
	To         Product
	Overnight  bool
}

type OrderStatus struct {
	OrderID        string    `json:"order_id"`
	OrderTag       string    `json:"order_tag,omitempty"`
	Token          string    `json:"token,omitempty"`
	Exchange       string    `json:"exchange"`
	Symbol         string    `json:"symbol"`
	Side           Side      `json:"side"`
	Product        Product   `json:"product"`
	Type           OrderType `json:"type"`
	Quantity       int       `json:"quantity"`
	FilledQuantity int       `json:"filled_quantity"`
	Price          float64   `json:"price"`
	TriggerPrice   float64   `json:"trigger_price"`
	AveragePrice   float64   `json:"average_price"`
	Status         Status    `json:"status"`
	Message        string    `json:"message,omitempty"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type Position struct {
	Token             string  `json:"token,omitempty"`
	Exchange          string  `json:"exchange"`
	Symbol            string  `json:"symbol"`
	Product           Product `json:"product"`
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

type Holding struct {
	Token        string  `json:"token,omitempty"`
	Exchange     string  `json:"exchange"`
	Symbol       string  `json:"symbol"`
	ISIN         string  `json:"isin"`
	Quantity     int     `json:"quantity"`
	T1Quantity   int     `json:"t1_quantity"`
	AveragePrice float64 `json:"average_price"`
	LastPrice    float64 `json:"last_price"`
	ClosePrice   float64 `json:"close_price"`
	PnL          float64 `json:"pnl"`
}

type Trade struct {
	TradeID  string  `json:"trade_id"`
	OrderID  string  `json:"order_id"`
	Token    string  `json:"token,omitempty"`
	Exchange string  `json:"exchange"`
	Symbol   string  `json:"symbol"`
	Side     Side    `json:"side"`
	Product  Product `json:"product"`
	Quantity int     `json:"quantity"`
	Price    float64 `json:"price"`
	Time     string  `json:"time"`
}

type Funds struct {
	Available      float64 `json:"available"`
	Used           float64 `json:"used"`
	OpeningBalance float64 `json:"opening_balance"`
	PayIn          float64 `json:"pay_in"`
	PayOut         float64 `json:"pay_out"`
	Collateral     float64 `json:"collateral"`
	Span           float64 `json:"span"`
	Exposure       float64 `json:"exposure"`
	OptionPremium  float64 `json:"option_premium"`
	RealisedPnL    float64 `json:"realised_pnl"`
	UnrealisedPnL  float64 `json:"unrealised_pnl"`
}

type Broker interface {
	Name() string
	Check(creds Credentials) error
	CanLogin(creds Credentials) bool
	Login(ctx context.Context, creds Credentials) (Session, error)
	LoginURL(creds Credentials, redirectURL, state string) (string, error)
	Connect(ctx context.Context, creds Credentials, params map[string]string) (Session, error)
	Instrument(ctx context.Context, token string) (Instrument, error)
	Place(ctx context.Context, s Session, o Order) (string, error)
	Modify(ctx context.Context, s Session, m Modify) error
	Cancel(ctx context.Context, s Session, c Cancel) error
	Margin(ctx context.Context, s Session, orders []Order) (float64, error)
	Convert(ctx context.Context, s Session, c Convert) error
	Orders(ctx context.Context, s Session) ([]OrderStatus, error)
	Trades(ctx context.Context, s Session) ([]Trade, error)
	Positions(ctx context.Context, s Session) ([]Position, error)
	Holdings(ctx context.Context, s Session) ([]Holding, error)
	Funds(ctx context.Context, s Session) (Funds, error)
	Stream(ctx context.Context, s Session, onUpdate func(OrderStatus)) error
}

type Registry map[string]Broker

func (r Registry) Get(name string) (Broker, error) {
	if b, ok := r[name]; ok {
		return b, nil
	}
	return nil, Invalid(fmt.Sprintf("Broker %q is not supported.", name))
}
