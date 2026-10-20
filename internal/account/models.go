package account

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type Account struct {
	ID          bson.ObjectID `bson:"_id"`
	UserID      string        `bson:"user_id"`
	Broker      string        `bson:"broker"`
	ClientID    string        `bson:"client_id"`
	Label       string        `bson:"label"`
	Credentials []byte        `bson:"credentials"`
	CreatedAt   time.Time     `bson:"created_at"`
	UpdatedAt   time.Time     `bson:"updated_at"`
}

type View struct {
	ID        string    `json:"id"`
	Broker    string    `json:"broker"`
	ClientID  string    `json:"client_id"`
	Label     string    `json:"label"`
	CreatedAt time.Time `json:"created_at"`
}

type LinkRequest struct {
	UserID      string            `json:"user_id"`
	Broker      string            `json:"broker"`
	Label       string            `json:"label"`
	Credentials map[string]string `json:"credentials"`
}

type ListRequest struct {
	UserID string `json:"user_id"`
}

type UnlinkRequest struct {
	UserID    string `json:"user_id"`
	AccountID string `json:"account_id"`
}

func (a Account) View() View {
	return View{ID: a.ID.Hex(), Broker: a.Broker, ClientID: a.ClientID, Label: a.Label, CreatedAt: a.CreatedAt}
}
