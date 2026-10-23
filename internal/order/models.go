package order

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"trade-hub/internal/broker"
)

const (
	Pending broker.Status = "PENDING"
	Unknown broker.Status = "UNKNOWN"
	Failed  broker.Status = "FAILED"
)

type Record struct {
	ID             bson.ObjectID    `bson:"_id" json:"id"`
	UserID         string           `bson:"user_id" json:"-"`
	AccountID      string           `bson:"account_id" json:"account_id"`
	ClientOrderID  string           `bson:"client_order_id" json:"client_order_id"`
	OrderTag       string           `bson:"order_tag" json:"-"`
	OrderID        string           `bson:"order_id,omitempty" json:"order_id,omitempty"`
	Token          string           `bson:"token" json:"token"`
	Side           broker.Side      `bson:"side" json:"side"`
	Product        broker.Product   `bson:"product" json:"product"`
	Type           broker.OrderType `bson:"type" json:"type"`
	Quantity       int              `bson:"quantity" json:"quantity"`
	Price          float64          `bson:"price" json:"price"`
	TriggerPrice   float64          `bson:"trigger_price" json:"trigger_price"`
	Status         broker.Status    `bson:"status" json:"status"`
	FilledQuantity int              `bson:"filled_quantity" json:"filled_quantity"`
	AveragePrice   float64          `bson:"average_price" json:"average_price"`
	Message        string           `bson:"message,omitempty" json:"message,omitempty"`
	CreatedAt      time.Time        `bson:"created_at" json:"created_at"`
	UpdatedAt      time.Time        `bson:"updated_at" json:"updated_at"`
}

type Ticket struct {
	Token        string           `bson:"token" json:"token"`
	Side         broker.Side      `bson:"side" json:"side"`
	Product      broker.Product   `bson:"product" json:"product"`
	Type         broker.OrderType `bson:"type" json:"type"`
	Quantity     int              `bson:"quantity" json:"quantity"`
	Price        float64          `bson:"price" json:"price"`
	TriggerPrice float64          `bson:"trigger_price" json:"trigger_price"`
}

type PlaceRequest struct {
	UserID        string `json:"user_id"`
	AccountID     string `json:"account_id"`
	ClientOrderID string `json:"client_order_id"`
	Ticket
}

type ModifyRequest struct {
	UserID    string `json:"user_id"`
	AccountID string `json:"account_id"`
	OrderID   string `json:"order_id"`
	Ticket
}

type MarginRequest struct {
	UserID    string `json:"user_id"`
	AccountID string `json:"account_id"`
	Ticket
}

type MarginReply struct {
	Required float64 `json:"required"`
}

type ConvertRequest struct {
	UserID    string         `json:"user_id"`
	AccountID string         `json:"account_id"`
	Token     string         `json:"token"`
	Side      broker.Side    `json:"side"`
	Quantity  int            `json:"quantity"`
	From      broker.Product `json:"from"`
	To        broker.Product `json:"to"`
	Overnight bool           `json:"overnight"`
}

type CancelRequest struct {
	UserID    string           `json:"user_id"`
	AccountID string           `json:"account_id"`
	OrderID   string           `json:"order_id"`
	Type      broker.OrderType `json:"type"`
	Token     string           `json:"token"`
}

type ListRequest struct {
	UserID    string `json:"user_id"`
	AccountID string `json:"account_id"`
}

type HistoryRequest struct {
	UserID    string    `json:"user_id"`
	AccountID string    `json:"account_id"`
	Before    time.Time `json:"before"`
	Limit     int       `json:"limit"`
}

func (t Ticket) order(inst broker.Instrument, tag string) broker.Order {
	return broker.Order{
		OrderTag: tag, Instrument: inst, Side: t.Side, Product: t.Product, Type: t.Type,
		Quantity: t.Quantity, Price: t.Price, TriggerPrice: t.TriggerPrice,
	}
}
