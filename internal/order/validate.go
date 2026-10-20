package order

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"time"

	"github.com/redis/go-redis/v9"

	"trade-hub/internal/broker"
	"trade-hub/internal/response"
)

const maxQuantity = 1_000_000

var clientOrderIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

func invalid(format string, args ...any) error {
	return response.New(response.CodeInvalidOrder, fmt.Sprintf(format, args...))
}

func checkTicket(t Ticket) error {
	switch {
	case t.Token == "" || len(t.Token) > 80:
		return invalid("token is missing or invalid.")
	case t.Side != broker.Buy && t.Side != broker.Sell:
		return invalid("side must be BUY or SELL.")
	case t.Product != broker.MIS && t.Product != broker.CNC && t.Product != broker.NRML:
		return invalid("product must be MIS, CNC or NRML.")
	case t.Quantity <= 0 || t.Quantity > maxQuantity:
		return invalid("quantity must be between 1 and %d.", maxQuantity)
	case t.Price < 0 || t.TriggerPrice < 0:
		return invalid("price and trigger_price cannot be negative.")
	}
	switch t.Type {
	case broker.Market:
		if t.TriggerPrice != 0 {
			return invalid("MARKET orders take no trigger_price.")
		}
	case broker.Limit:
		if t.Price <= 0 || t.TriggerPrice != 0 {
			return invalid("LIMIT orders need a price and no trigger_price.")
		}
	case broker.StopLimit:
		if t.Price <= 0 || t.TriggerPrice <= 0 {
			return invalid("SL orders need a price and a trigger_price.")
		}
	case broker.StopMkt:
		if t.TriggerPrice <= 0 {
			return invalid("SL-M orders need a trigger_price.")
		}
	default:
		return invalid("type must be MARKET, LIMIT, SL or SL-M.")
	}
	return nil
}

func checkInstrument(t Ticket, inst broker.Instrument) error {
	if inst.LotSize > 1 && t.Quantity%inst.LotSize != 0 {
		return invalid("quantity must be a multiple of the lot size %d.", inst.LotSize)
	}
	if t.Product == broker.CNC && inst.Kind != broker.KindEquity {
		return invalid("CNC is only for equity; use NRML for futures and options.")
	}
	if t.Product == broker.NRML && inst.Kind == broker.KindEquity {
		return invalid("NRML is only for futures and options; use CNC for equity delivery.")
	}
	if t.Type != broker.Market && !onTick(t.Price, inst.TickSize) {
		return invalid("price must be a multiple of the tick size %g.", inst.TickSize)
	}
	if !onTick(t.TriggerPrice, inst.TickSize) {
		return invalid("trigger_price must be a multiple of the tick size %g.", inst.TickSize)
	}
	return nil
}

func onTick(price, tick float64) bool {
	if price == 0 || tick <= 0 {
		return true
	}
	steps := price / tick
	return math.Abs(steps-math.Round(steps)) < 1e-6
}

type Guard struct {
	redis     *redis.Client
	perMinute int
}

func NewGuard(rdb *redis.Client, perMinute int) *Guard {
	return &Guard{redis: rdb, perMinute: perMinute}
}

func (g *Guard) Check(ctx context.Context, userID string) error {
	paused, err := g.redis.Exists(ctx, "th:paused", "th:paused:"+userID).Result()
	if err != nil {
		return err
	}
	if paused > 0 {
		return response.New(response.CodeTradingPaused, "Trading is paused right now.")
	}
	key := fmt.Sprintf("th:rate:%s:%d", userID, time.Now().Unix()/60)
	n, err := g.redis.Incr(ctx, key).Result()
	if err != nil {
		return err
	}
	if n == 1 {
		g.redis.Expire(ctx, key, 70*time.Second)
	}
	if n > int64(g.perMinute) {
		return response.New(response.CodeRateLimited, "Too many orders this minute. Please wait a moment.")
	}
	return nil
}
