package stream

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"trade-hub/internal/account"
	"trade-hub/internal/broker"
	"trade-hub/internal/bus"
	"trade-hub/internal/order"
	"trade-hub/internal/response"
)

const (
	leaseFor     = 3 * time.Minute
	sweepEvery   = 30 * time.Second
	retryFirst   = time.Second
	retryMax     = time.Minute
	stableAfter  = time.Minute
	updatePrefix = "trade.update."
)

type Update struct {
	AccountID string             `json:"account_id"`
	Order     broker.OrderStatus `json:"order"`
}

type LeaseRequest struct {
	UserID string `json:"user_id"`
}

type LeaseReply struct {
	Accounts  int `json:"accounts"`
	ExpiresIn int `json:"expires_in"`
}

type lease struct {
	cancel context.CancelFunc
	until  time.Time
}

type Manager struct {
	ctx      context.Context
	accounts *account.Service
	orders   *order.Service
	srv      *bus.Server
	log      *slog.Logger

	mu   sync.Mutex
	live map[string]*lease
}

func NewManager(ctx context.Context, acc *account.Service, ord *order.Service, srv *bus.Server, log *slog.Logger) *Manager {
	return &Manager{ctx: ctx, accounts: acc, orders: ord, srv: srv, log: log.With("module", "stream"), live: map[string]*lease{}}
}

func (m *Manager) Register() error {
	return m.srv.Routes(map[string]bus.Handler{
		"trade.stream.lease": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[LeaseRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			n, err := m.Lease(ctx, req.UserID)
			return bus.Reply("Live order updates on.", LeaseReply{Accounts: n, ExpiresIn: int(leaseFor.Seconds())}, err)
		},
	})
}

func (m *Manager) Lease(ctx context.Context, userID string) (int, error) {
	accounts, err := m.accounts.Accounts(ctx, userID)
	if err != nil {
		return 0, err
	}
	until := time.Now().Add(leaseFor)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, acc := range accounts {
		id := acc.ID.Hex()
		if l, ok := m.live[id]; ok {
			l.until = until
			continue
		}
		runCtx, cancel := context.WithCancel(m.ctx)
		m.live[id] = &lease{cancel: cancel, until: until}
		go m.run(runCtx, acc)
	}
	return len(accounts), nil
}

func (m *Manager) Drop(accountID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if l, ok := m.live[accountID]; ok {
		l.cancel()
		delete(m.live, accountID)
	}
}

func (m *Manager) Sweep(ctx context.Context) {
	t := time.NewTicker(sweepEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			m.stopAll()
			return
		case now := <-t.C:
			m.expire(now)
		}
	}
}

func (m *Manager) expire(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, l := range m.live {
		if now.After(l.until) {
			l.cancel()
			delete(m.live, id)
		}
	}
}

func (m *Manager) stopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, l := range m.live {
		l.cancel()
		delete(m.live, id)
	}
}

func (m *Manager) run(ctx context.Context, acc account.Account) {
	id := acc.ID.Hex()
	subject := updatePrefix + acc.UserID
	retry := retryFirst
	for ctx.Err() == nil {
		started := time.Now()
		err := m.accounts.WithSession(ctx, acc, func(b broker.Broker, sess broker.Session) error {
			return b.Stream(ctx, sess, func(st broker.OrderStatus) {
				m.orders.Apply(ctx, id, st)
				m.orders.ForgetReads(ctx, id)
				m.srv.Publish(subject, Update{AccountID: id, Order: st})
			})
		})
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > stableAfter {
			retry = retryFirst
		}
		m.log.Warn("order stream dropped", "account_id", id, "err", err, "retry_in", retry.String())
		select {
		case <-ctx.Done():
			return
		case <-time.After(retry):
		}
		retry = min(retry*2, retryMax)
	}
}
