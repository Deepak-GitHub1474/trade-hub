package account

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"trade-hub/internal/broker"
)

type Account struct {
	ID          bson.ObjectID `bson:"_id"`
	UserID      string        `bson:"user_id"`
	Broker      string        `bson:"broker"`
	ClientID    string        `bson:"client_id"`
	AccountTag  string        `bson:"account_tag"`
	IP          string        `bson:"ip,omitempty"`
	Credentials []byte        `bson:"credentials"`
	CreatedAt   time.Time     `bson:"created_at"`
	UpdatedAt   time.Time     `bson:"updated_at"`
}

type View struct {
	ID         string    `json:"id"`
	Broker     string    `json:"broker"`
	ClientID   string    `json:"client_id"`
	AccountTag string    `json:"account_tag"`
	IP         string    `json:"ip"`
	LoggedIn   bool      `json:"logged_in"`
	CreatedAt  time.Time `json:"created_at"`
}

type LinkRequest struct {
	UserID      string            `json:"user_id"`
	Broker      string            `json:"broker"`
	AccountTag  string            `json:"account_tag"`
	Credentials map[string]string `json:"credentials"`
}

type ListRequest struct {
	UserID string `json:"user_id"`
}

type UpdateRequest struct {
	UserID      string            `json:"user_id"`
	AccountID   string            `json:"account_id"`
	AccountTag  *string           `json:"account_tag"`
	IP          *string           `json:"ip"`
	Credentials map[string]string `json:"credentials"`
}

type LoginURLRequest struct {
	UserID      string `json:"user_id"`
	AccountID   string `json:"account_id"`
	RedirectURL string `json:"redirect_url"`
}

type LoginURLReply struct {
	URL string `json:"url"`
}

type ConnectRequest struct {
	UserID    string            `json:"user_id"`
	AccountID string            `json:"account_id"`
	Params    map[string]string `json:"params"`
}

type UnlinkRequest struct {
	UserID    string `json:"user_id"`
	AccountID string `json:"account_id"`
}

func (a Account) View() View {
	return View{ID: a.ID.Hex(), Broker: a.Broker, ClientID: a.ClientID, AccountTag: a.AccountTag, IP: a.ip(), CreatedAt: a.CreatedAt}
}

func (a Account) ip() string {
	if a.IP == broker.IPv6 {
		return broker.IPv6
	}
	return broker.IPv4
}
