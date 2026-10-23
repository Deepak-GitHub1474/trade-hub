package order

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"trade-hub/internal/account"
	"trade-hub/internal/broker"
	"trade-hub/internal/database"
)

const (
	callTimeout  = 10 * time.Second
	bookCacheTTL = time.Second
	historyLimit = 50
	maxHistory   = 200
)

type store interface {
	Insert(ctx context.Context, rec Record) error
	ByClientOrderID(ctx context.Context, accountID, clientOrderID string) (Record, error)
	Set(ctx context.Context, id bson.ObjectID, fields bson.M) error
	Apply(ctx context.Context, accountID string, st broker.OrderStatus) (bool, error)
	Live(ctx context.Context, since time.Time) ([]Record, error)
	History(ctx context.Context, userID, accountID string, before time.Time, limit int) ([]Record, error)
	DeleteAccount(ctx context.Context, accountID string) (int64, error)
}

type accounts interface {
	Resolve(ctx context.Context, userID, accountID string) (account.Account, error)
	WithSession(ctx context.Context, a account.Account, call func(broker.Broker, broker.Session) error) error
}

type guard interface {
	Paused(ctx context.Context, userID string) error
	Acquire(ctx context.Context, accountID string) error
}

type Service struct {
	store    store
	accounts accounts
	guard    guard
	redis    *redis.Client
	log      *slog.Logger
}

func NewService(st store, acc accounts, g guard, rdb *redis.Client, log *slog.Logger) *Service {
	return &Service{store: st, accounts: acc, guard: g, redis: rdb, log: log.With("module", "order")}
}

func (s *Service) Place(ctx context.Context, req PlaceRequest) (Record, error) {
	if !clientOrderIDPattern.MatchString(req.ClientOrderID) {
		return Record{}, invalid("client_order_id must be 8-64 letters, digits, '-' or '_'.")
	}
	if err := CheckTicket(req.Ticket); err != nil {
		return Record{}, err
	}
	acc, err := s.accounts.Resolve(ctx, req.UserID, req.AccountID)
	if err != nil {
		return Record{}, err
	}
	accountID := acc.ID.Hex()
	if rec, err := s.store.ByClientOrderID(ctx, accountID, req.ClientOrderID); !errors.Is(err, errNotFound) {
		return rec, err
	}
	if err := s.guard.Paused(ctx, req.UserID); err != nil {
		return Record{}, err
	}
	if err := s.guard.Acquire(ctx, accountID); err != nil {
		return Record{}, err
	}

	var rec Record
	err = s.accounts.WithSession(ctx, acc, func(b broker.Broker, sess broker.Session) error {
		inst, err := b.Instrument(ctx, req.Token)
		if err != nil {
			return err
		}
		if err := checkInstrument(req.Ticket, inst); err != nil {
			return err
		}
		if rec.ID.IsZero() {
			rec = newRecord(req, acc)
			if err := s.store.Insert(ctx, rec); err != nil {
				rec = Record{}
				return err
			}
		}
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		rec.OrderID, err = b.Place(callCtx, sess, req.Ticket.order(inst, rec.OrderTag))
		return err
	})

	if rec.ID.IsZero() {
		if mongo.IsDuplicateKeyError(err) {
			return s.store.ByClientOrderID(ctx, accountID, req.ClientOrderID)
		}
		return Record{}, err
	}
	status, message := outcome(err)
	s.settle(ctx, &rec, status, message)
	s.log.Info("order placed", "account_id", accountID, "client_order_id", rec.ClientOrderID, "order_id", rec.OrderID, "status", status)
	return rec, err
}

func (s *Service) Modify(ctx context.Context, req ModifyRequest) error {
	if req.OrderID == "" {
		return invalid("order_id is required.")
	}
	if err := CheckTicket(req.Ticket); err != nil {
		return err
	}
	acc, err := s.accounts.Resolve(ctx, req.UserID, req.AccountID)
	if err != nil {
		return err
	}
	if err := s.guard.Acquire(ctx, acc.ID.Hex()); err != nil {
		return err
	}
	err = s.accounts.WithSession(ctx, acc, func(b broker.Broker, sess broker.Session) error {
		inst, err := b.Instrument(ctx, req.Token)
		if err != nil {
			return err
		}
		if err := checkInstrument(req.Ticket, inst); err != nil {
			return err
		}
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		return b.Modify(callCtx, sess, broker.Modify{OrderID: req.OrderID, Order: req.Ticket.order(inst, "")})
	})
	s.forgetBook(ctx, acc.ID.Hex())
	return err
}

func (s *Service) Cancel(ctx context.Context, req CancelRequest) error {
	if req.OrderID == "" {
		return invalid("order_id is required.")
	}
	acc, err := s.accounts.Resolve(ctx, req.UserID, req.AccountID)
	if err != nil {
		return err
	}
	if err := s.guard.Acquire(ctx, acc.ID.Hex()); err != nil {
		return err
	}
	err = s.accounts.WithSession(ctx, acc, func(b broker.Broker, sess broker.Session) error {
		c := broker.Cancel{OrderID: req.OrderID, Type: req.Type}
		if req.Token != "" {
			inst, err := b.Instrument(ctx, req.Token)
			if err != nil {
				return err
			}
			c.Instrument = inst
		}
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		return b.Cancel(callCtx, sess, c)
	})
	s.forgetBook(ctx, acc.ID.Hex())
	return err
}

func (s *Service) Convert(ctx context.Context, req ConvertRequest) error {
	if err := checkConvert(req); err != nil {
		return err
	}
	acc, err := s.accounts.Resolve(ctx, req.UserID, req.AccountID)
	if err != nil {
		return err
	}
	if err := s.guard.Paused(ctx, req.UserID); err != nil {
		return err
	}
	if err := s.guard.Acquire(ctx, acc.ID.Hex()); err != nil {
		return err
	}
	err = s.accounts.WithSession(ctx, acc, func(b broker.Broker, sess broker.Session) error {
		inst, err := b.Instrument(ctx, req.Token)
		if err != nil {
			return err
		}
		if err := checkConvertInstrument(req, inst); err != nil {
			return err
		}
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		return b.Convert(callCtx, sess, broker.Convert{
			Instrument: inst, Side: req.Side, Quantity: req.Quantity, From: req.From, To: req.To, Overnight: req.Overnight,
		})
	})
	if err == nil {
		s.log.Info("position converted", "account_id", acc.ID.Hex(), "token", req.Token, "from", req.From, "to", req.To)
	}
	s.ForgetReads(ctx, acc.ID.Hex())
	return err
}

func (s *Service) Margin(ctx context.Context, userID, accountID string, tickets []Ticket) (MarginReply, error) {
	for _, t := range tickets {
		if err := CheckTicket(t); err != nil {
			return MarginReply{}, err
		}
	}
	acc, err := s.accounts.Resolve(ctx, userID, accountID)
	if err != nil {
		return MarginReply{}, err
	}
	var out MarginReply
	err = s.accounts.WithSession(ctx, acc, func(b broker.Broker, sess broker.Session) error {
		orders := make([]broker.Order, len(tickets))
		for i, t := range tickets {
			inst, err := b.Instrument(ctx, t.Token)
			if err != nil {
				return err
			}
			if err := checkInstrument(t, inst); err != nil {
				return err
			}
			orders[i] = t.order(inst, "")
		}
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		var err error
		out.Required, err = b.Margin(callCtx, sess, orders)
		return err
	})
	return out, err
}

func (s *Service) List(ctx context.Context, req ListRequest) ([]broker.OrderStatus, error) {
	acc, err := s.accounts.Resolve(ctx, req.UserID, req.AccountID)
	if err != nil {
		return nil, err
	}
	return database.Cached(ctx, s.redis, bookKey(acc.ID.Hex()), bookCacheTTL, func() ([]broker.OrderStatus, error) {
		var book []broker.OrderStatus
		err := s.accounts.WithSession(ctx, acc, func(b broker.Broker, sess broker.Session) error {
			callCtx, cancel := context.WithTimeout(ctx, callTimeout)
			defer cancel()
			var err error
			book, err = b.Orders(callCtx, sess)
			return err
		})
		if book == nil {
			book = []broker.OrderStatus{}
		}
		return book, err
	})
}

func (s *Service) History(ctx context.Context, req HistoryRequest) ([]Record, error) {
	if _, err := s.accounts.Resolve(ctx, req.UserID, req.AccountID); err != nil {
		return nil, err
	}
	limit := req.Limit
	if limit <= 0 {
		limit = historyLimit
	}
	before := req.Before
	if before.IsZero() {
		before = time.Now().UTC()
	}
	return s.store.History(ctx, req.UserID, req.AccountID, before, min(limit, maxHistory))
}

func (s *Service) Apply(ctx context.Context, accountID string, st broker.OrderStatus) {
	if _, err := s.store.Apply(ctx, accountID, st); err != nil {
		s.log.Warn("order update not saved", "account_id", accountID, "order_id", st.OrderID, "err", err)
	}
	s.forgetBook(ctx, accountID)
}

func (s *Service) settle(ctx context.Context, rec *Record, status broker.Status, message string) {
	rec.Status, rec.Message = status, message
	fields := bson.M{"status": status, "message": message}
	if rec.OrderID != "" {
		fields["order_id"] = rec.OrderID
	}
	if err := s.store.Set(ctx, rec.ID, fields); err != nil {
		s.log.Error("order journal update failed; reconcile will retry", "id", rec.ID.Hex(), "err", err)
	}
}

func (s *Service) forgetBook(ctx context.Context, accountID string) {
	if s.redis != nil {
		database.Forget(ctx, s.redis, bookKey(accountID))
	}
}

func (s *Service) ForgetReads(ctx context.Context, accountID string) {
	if s.redis == nil {
		return
	}
	kinds := []string{database.KeyBook, database.KeyPositions, database.KeyHoldings, database.KeyTrades, database.KeyFunds}
	keys := make([]string, len(kinds))
	for i, kind := range kinds {
		keys[i] = database.AccountKey(kind, accountID)
	}
	database.Forget(ctx, s.redis, keys...)
}

func outcome(err error) (broker.Status, string) {
	switch {
	case err == nil:
		return broker.Open, ""
	case broker.Is(err, broker.CodeRejected):
		return broker.Rejected, err.Error()
	case broker.Is(err, broker.CodeInvalid), broker.Is(err, broker.CodeNotFound),
		broker.Is(err, broker.CodeRateLimited), broker.Is(err, broker.CodeSessionExpired),
		broker.Is(err, broker.CodeCredentials):
		return Failed, err.Error()
	default:
		return Unknown, "The broker did not confirm this order in time. Checking its order book."
	}
}

func newRecord(req PlaceRequest, acc account.Account) Record {
	now := time.Now().UTC()
	return Record{
		ID: bson.NewObjectID(), UserID: acc.UserID, AccountID: acc.ID.Hex(), ClientOrderID: req.ClientOrderID,
		OrderTag: newTag(), Token: req.Token, Side: req.Side, Product: req.Product, Type: req.Type,
		Quantity: req.Quantity, Price: req.Price, TriggerPrice: req.TriggerPrice,
		Status: Pending, CreatedAt: now, UpdatedAt: now,
	}
}

func newTag() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func bookKey(accountID string) string { return database.AccountKey(database.KeyBook, accountID) }
