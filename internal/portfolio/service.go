package portfolio

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"

	"trade-hub/internal/account"
	"trade-hub/internal/broker"
	"trade-hub/internal/database"
)

const callTimeout = 10 * time.Second

type Service struct {
	accounts *account.Service
	redis    *redis.Client
}

func NewService(acc *account.Service, rdb *redis.Client) *Service {
	return &Service{accounts: acc, redis: rdb}
}

func (s *Service) Positions(ctx context.Context, req Request) ([]broker.Position, error) {
	return read(ctx, s, req, database.KeyPositions, 2*time.Second, broker.Broker.Positions, []broker.Position{})
}

func (s *Service) Holdings(ctx context.Context, req Request) ([]broker.Holding, error) {
	return read(ctx, s, req, database.KeyHoldings, 5*time.Second, broker.Broker.Holdings, []broker.Holding{})
}

func (s *Service) Trades(ctx context.Context, req Request) ([]broker.Trade, error) {
	return read(ctx, s, req, database.KeyTrades, 3*time.Second, broker.Broker.Trades, []broker.Trade{})
}

func (s *Service) Funds(ctx context.Context, req Request) (broker.Funds, error) {
	return read(ctx, s, req, database.KeyFunds, 3*time.Second, broker.Broker.Funds, broker.Funds{})
}

func read[T any](ctx context.Context, s *Service, req Request, kind string, ttl time.Duration,
	fetch func(broker.Broker, context.Context, broker.Session) (T, error), empty T) (T, error) {
	acc, err := s.accounts.Resolve(ctx, req.UserID, req.AccountID)
	if err != nil {
		return empty, err
	}
	key := database.AccountKey(kind, acc.ID.Hex())
	return database.Cached(ctx, s.redis, key, ttl, func() (T, error) {
		out := empty
		err := s.accounts.WithSession(ctx, acc, func(b broker.Broker, sess broker.Session) error {
			callCtx, cancel := context.WithTimeout(ctx, callTimeout)
			defer cancel()
			v, err := fetch(b, callCtx, sess)
			if err == nil {
				out = v
			}
			return err
		})
		return out, err
	})
}
