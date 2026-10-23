package basket

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"trade-hub/internal/account"
	"trade-hub/internal/broker"
	"trade-hub/internal/order"
	"trade-hub/internal/response"
)

const (
	maxBaskets = 50
	maxLegs    = 20
	maxName    = 60
)

var clientPrefixPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,60}$`)

type store interface {
	List(ctx context.Context, userID string) ([]Basket, error)
	Count(ctx context.Context, userID string) (int64, error)
	Insert(ctx context.Context, b Basket) error
	Replace(ctx context.Context, b Basket) error
	Delete(ctx context.Context, userID string, id bson.ObjectID) error
}

type orders interface {
	Place(ctx context.Context, req order.PlaceRequest) (order.Record, error)
	Margin(ctx context.Context, userID, accountID string, tickets []order.Ticket) (order.MarginReply, error)
}

type Service struct {
	store  store
	orders orders
	log    *slog.Logger
}

func NewService(st store, ord orders, log *slog.Logger) *Service {
	return &Service{store: st, orders: ord, log: log.With("module", "basket")}
}

func (s *Service) List(ctx context.Context, req ListRequest) ([]Basket, error) {
	if err := account.CheckUser(req.UserID); err != nil {
		return nil, err
	}
	return s.store.List(ctx, req.UserID)
}

func (s *Service) Save(ctx context.Context, req SaveRequest) (Basket, error) {
	if err := account.CheckUser(req.UserID); err != nil {
		return Basket{}, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || utf8.RuneCountInString(name) > maxName {
		return Basket{}, invalid("name must be 1-%d characters.", maxName)
	}
	if err := checkLegs(req.Legs); err != nil {
		return Basket{}, err
	}
	b := Basket{UserID: req.UserID, Name: name, Legs: req.Legs, UpdatedAt: time.Now().UTC()}
	if req.ID == "" {
		count, err := s.store.Count(ctx, req.UserID)
		if err != nil {
			return Basket{}, err
		}
		if count >= maxBaskets {
			return Basket{}, response.New(response.CodeConflict, "You can keep up to "+strconv.Itoa(maxBaskets)+" baskets. Delete one first.")
		}
		b.ID = bson.NewObjectID()
		return b, s.store.Insert(ctx, b)
	}
	id, err := parseID(req.ID)
	if err != nil {
		return Basket{}, err
	}
	b.ID = id
	return b, notFound(s.store.Replace(ctx, b))
}

func (s *Service) Delete(ctx context.Context, req DeleteRequest) error {
	if err := account.CheckUser(req.UserID); err != nil {
		return err
	}
	id, err := parseID(req.ID)
	if err != nil {
		return err
	}
	return notFound(s.store.Delete(ctx, req.UserID, id))
}

func (s *Service) Place(ctx context.Context, req PlaceRequest) ([]LegResult, error) {
	if !clientPrefixPattern.MatchString(req.ClientOrderID) {
		return nil, invalid("client_order_id must be 8-60 letters, digits, '-' or '_'.")
	}
	if err := checkLegs(req.Legs); err != nil {
		return nil, err
	}
	results := make([]LegResult, len(req.Legs))
	hedgeFailed := false
	for _, i := range hedgeFirst(req.Legs) {
		results[i].Leg = i
		if hedgeFailed && req.Legs[i].Side == broker.Sell {
			results[i].Code, results[i].Message = response.CodeConflict, "Skipped because a buy leg was not placed."
			continue
		}
		rec, err := s.orders.Place(ctx, order.PlaceRequest{
			UserID: req.UserID, AccountID: req.AccountID,
			ClientOrderID: req.ClientOrderID + "-" + strconv.Itoa(i), Ticket: req.Legs[i],
		})
		if !rec.ID.IsZero() {
			results[i].Order = &rec
		}
		if err != nil {
			results[i].Code, results[i].Message = response.Describe(err)
			if req.Legs[i].Side == broker.Buy && rec.Status != order.Unknown {
				hedgeFailed = true
			}
		}
	}
	s.log.Info("basket placed", "user_id", req.UserID, "account_id", req.AccountID, "legs", len(req.Legs))
	return results, nil
}

func (s *Service) Margin(ctx context.Context, req MarginRequest) (order.MarginReply, error) {
	if err := checkLegs(req.Legs); err != nil {
		return order.MarginReply{}, err
	}
	return s.orders.Margin(ctx, req.UserID, req.AccountID, req.Legs)
}

func hedgeFirst(legs []order.Ticket) []int {
	idx := make([]int, 0, len(legs))
	for _, side := range []broker.Side{broker.Buy, broker.Sell} {
		for i, l := range legs {
			if l.Side == side {
				idx = append(idx, i)
			}
		}
	}
	return idx
}

func checkLegs(legs []order.Ticket) error {
	if len(legs) == 0 || len(legs) > maxLegs {
		return invalid("A basket needs 1-%d legs.", maxLegs)
	}
	for i, l := range legs {
		if err := order.CheckTicket(l); err != nil {
			return invalid("Leg %d: %s", i+1, err.Error())
		}
	}
	return nil
}

func parseID(raw string) (bson.ObjectID, error) {
	id, err := bson.ObjectIDFromHex(raw)
	if err != nil {
		return id, response.New(response.CodeBadRequest, "Basket id is invalid.")
	}
	return id, nil
}

func notFound(err error) error {
	if errors.Is(err, errNotFound) {
		return response.New(response.CodeNotFound, "Basket not found.")
	}
	return err
}

func invalid(format string, args ...any) error {
	return response.New(response.CodeInvalidOrder, fmt.Sprintf(format, args...))
}
