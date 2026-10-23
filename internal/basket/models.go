package basket

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"trade-hub/internal/order"
)

type Basket struct {
	ID        bson.ObjectID  `bson:"_id" json:"id"`
	UserID    string         `bson:"user_id" json:"-"`
	Name      string         `bson:"name" json:"name"`
	Legs      []order.Ticket `bson:"legs" json:"legs"`
	UpdatedAt time.Time      `bson:"updated_at" json:"updated_at"`
}

type ListRequest struct {
	UserID string `json:"user_id"`
}

type SaveRequest struct {
	UserID string         `json:"user_id"`
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Legs   []order.Ticket `json:"legs"`
}

type DeleteRequest struct {
	UserID string `json:"user_id"`
	ID     string `json:"id"`
}

type PlaceRequest struct {
	UserID        string         `json:"user_id"`
	AccountID     string         `json:"account_id"`
	ClientOrderID string         `json:"client_order_id"`
	Legs          []order.Ticket `json:"legs"`
}

type MarginRequest struct {
	UserID    string         `json:"user_id"`
	AccountID string         `json:"account_id"`
	Legs      []order.Ticket `json:"legs"`
}

type LegResult struct {
	Leg     int           `json:"leg"`
	Order   *order.Record `json:"order,omitempty"`
	Code    string        `json:"code,omitempty"`
	Message string        `json:"message,omitempty"`
}
