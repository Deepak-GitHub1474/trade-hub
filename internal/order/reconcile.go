package order

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"trade-hub/internal/broker"
	"trade-hub/internal/response"
)

const (
	reconcileEvery = 15 * time.Second
	reconcileSpan  = 24 * time.Hour
	missingAfter   = 2 * time.Minute
)

func (s *Service) Reconcile(ctx context.Context) {
	t := time.NewTicker(reconcileEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.reconcile(ctx, time.Now())
		}
	}
}

func (s *Service) reconcile(ctx context.Context, now time.Time) {
	live, err := s.store.Live(ctx, now.Add(-reconcileSpan))
	if err != nil {
		s.log.Warn("reconcile: load", "err", err)
		return
	}
	byAccount := map[string][]Record{}
	for _, rec := range live {
		byAccount[rec.AccountID] = append(byAccount[rec.AccountID], rec)
	}
	for accountID, recs := range byAccount {
		if ctx.Err() != nil {
			return
		}
		s.reconcileAccount(ctx, now, accountID, recs)
	}
}

func (s *Service) reconcileAccount(ctx context.Context, now time.Time, accountID string, recs []Record) {
	acc, err := s.accounts.Resolve(ctx, recs[0].UserID, accountID)
	var gone *response.Error
	switch {
	case errors.As(err, &gone) && gone.Code() == response.CodeNotFound:
		s.dropAccount(ctx, accountID)
		return
	case err != nil:
		s.log.Warn("reconcile: account", "account_id", accountID, "err", err)
		return
	}
	var book []broker.OrderStatus
	err = s.accounts.WithSession(ctx, acc, func(b broker.Broker, sess broker.Session) error {
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		var readErr error
		book, readErr = b.Orders(callCtx, sess)
		return readErr
	})
	if err != nil {
		s.log.Warn("reconcile: order book", "account_id", accountID, "err", err)
		return
	}
	for _, rec := range recs {
		if st, ok := find(book, rec); ok {
			s.Apply(ctx, accountID, st)
			continue
		}
		if (rec.Status == Pending || rec.Status == Unknown) && now.Sub(rec.CreatedAt) > missingAfter {
			s.settleMissing(ctx, rec)
		}
	}
}

func (s *Service) dropAccount(ctx context.Context, accountID string) {
	n, err := s.store.DeleteAccount(ctx, accountID)
	if err != nil {
		s.log.Warn("reconcile: drop removed account orders", "account_id", accountID, "err", err)
		return
	}
	s.log.Info("orders of removed account deleted", "account_id", accountID, "count", n)
}

func (s *Service) settleMissing(ctx context.Context, rec Record) {
	err := s.store.Set(ctx, rec.ID, bson.M{"status": Failed, "message": "This order was not found at the broker."})
	if err != nil {
		s.log.Warn("reconcile: settle missing", "id", rec.ID.Hex(), "err", err)
	}
}

func find(book []broker.OrderStatus, rec Record) (broker.OrderStatus, bool) {
	for _, st := range book {
		if (rec.OrderID != "" && st.OrderID == rec.OrderID) || (rec.OrderTag != "" && st.OrderTag == rec.OrderTag) {
			return st, true
		}
	}
	return broker.OrderStatus{}, false
}
