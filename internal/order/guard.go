package order

import (
	"context"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"trade-hub/internal/database"
	"trade-hub/internal/response"
)

const maxRateWait = 2 * time.Second

var reserveSlot = redis.NewScript(`
local now = tonumber(ARGV[1])
local interval = tonumber(ARGV[2])
local burst = tonumber(ARGV[3])
local max_wait = tonumber(ARGV[4])
local tat = tonumber(redis.call('GET', KEYS[1]) or now)
if tat < now then tat = now end
local wait = tat - burst - now
if wait > max_wait then return -1 end
local next_tat = tat + interval
redis.call('SET', KEYS[1], next_tat, 'PX', next_tat - now + interval)
if wait < 0 then return 0 end
return wait
`)

type Guard struct {
	redis    *redis.Client
	interval time.Duration
	burst    time.Duration
	now      func() time.Time
}

func NewGuard(rdb *redis.Client, perSecond int) *Guard {
	interval := time.Second / time.Duration(perSecond)
	return &Guard{redis: rdb, interval: interval, burst: interval * time.Duration(perSecond-1), now: time.Now}
}

func (g *Guard) Paused(ctx context.Context, userID string) error {
	paused, err := g.redis.Exists(ctx, "th:paused", "th:paused:"+userID).Result()
	if err != nil {
		return err
	}
	if paused > 0 {
		return response.New(response.CodeTradingPaused, "Trading is paused right now.")
	}
	return nil
}

func (g *Guard) Acquire(ctx context.Context, accountID string) error {
	wait, err := g.reserve(ctx, accountID)
	if err != nil {
		return err
	}
	if wait < 0 {
		return response.New(response.CodeRateLimited, "Too many orders on this account right now. Please try again.")
	}
	if wait == 0 {
		return nil
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (g *Guard) reserve(ctx context.Context, accountID string) (time.Duration, error) {
	ms := func(d time.Duration) string { return strconv.FormatInt(d.Milliseconds(), 10) }
	now := strconv.FormatInt(g.now().UnixMilli(), 10)
	wait, err := reserveSlot.Run(ctx, g.redis, []string{database.AccountKey(database.KeyRate, accountID)},
		now, ms(g.interval), ms(g.burst), ms(maxRateWait)).Int64()
	if err != nil {
		return 0, err
	}
	return time.Duration(wait) * time.Millisecond, nil
}
