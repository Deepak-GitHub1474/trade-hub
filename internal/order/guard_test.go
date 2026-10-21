package order

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"trade-hub/internal/response"
)

func testGuard(t *testing.T) (*Guard, *time.Time) {
	t.Helper()
	url := os.Getenv("TEST_REDIS_URL")
	if url == "" {
		t.Skip("TEST_REDIS_URL not set")
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	rdb := redis.NewClient(opts)
	t.Cleanup(func() { rdb.Close() })
	clock := time.UnixMilli(1_800_000_000_000)
	g := NewGuard(rdb, 10)
	g.now = func() time.Time { return clock }
	return g, &clock
}

func freshAccount(t *testing.T, g *Guard) string {
	t.Helper()
	id := "test-" + t.Name() + "-" + time.Now().Format("150405.000000")
	t.Cleanup(func() { g.redis.Del(context.Background(), "th:rate:"+id) })
	return id
}

func reserveMs(t *testing.T, g *Guard, account string) int64 {
	t.Helper()
	wait, err := g.reserve(context.Background(), account)
	if err != nil {
		t.Fatal(err)
	}
	if wait < 0 {
		return -1
	}
	return wait.Milliseconds()
}

func TestGuardBurstThenSpacing(t *testing.T) {
	g, clock := testGuard(t)
	acc := freshAccount(t, g)
	for i := 0; i < 10; i++ {
		if w := reserveMs(t, g, acc); w != 0 {
			t.Fatalf("burst order %d: want no wait, got %dms", i+1, w)
		}
	}
	for i := 1; i <= 20; i++ {
		if w := reserveMs(t, g, acc); w != int64(i*100) {
			t.Fatalf("order %d: want %dms wait, got %dms", 10+i, i*100, w)
		}
	}
	if w := reserveMs(t, g, acc); w != -1 {
		t.Fatalf("over 2s of queue: want rejection, got %dms", w)
	}
	if w := reserveMs(t, g, acc); w != -1 {
		t.Fatalf("a rejected order must not take a slot, got %dms", w)
	}
	*clock = clock.Add(100 * time.Millisecond)
	if w := reserveMs(t, g, acc); w != 2000 {
		t.Fatalf("after 100ms one slot frees: want 2000ms, got %dms", w)
	}
	*clock = clock.Add(5 * time.Second)
	if w := reserveMs(t, g, acc); w != 0 {
		t.Fatalf("after idle: want no wait, got %dms", w)
	}
}

func TestGuardAccountsAreIndependent(t *testing.T) {
	g, _ := testGuard(t)
	busy, quiet := freshAccount(t, g), freshAccount(t, g)+"-q"
	t.Cleanup(func() { g.redis.Del(context.Background(), "th:rate:"+quiet) })
	for i := 0; i < 30; i++ {
		reserveMs(t, g, busy)
	}
	if w := reserveMs(t, g, quiet); w != 0 {
		t.Fatalf("other account must not wait, got %dms", w)
	}
}

func TestGuardAcquireAndPause(t *testing.T) {
	g, _ := testGuard(t)
	ctx := context.Background()
	acc := freshAccount(t, g)
	if err := g.Acquire(ctx, acc); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 29; i++ {
		reserveMs(t, g, acc)
	}
	var coded interface{ Code() string }
	if err := g.Acquire(ctx, acc); !errors.As(err, &coded) || coded.Code() != response.CodeRateLimited {
		t.Fatalf("want RATE_LIMITED, got %v", err)
	}
	user := "pause-" + time.Now().Format("150405.000000")
	if err := g.Paused(ctx, user); err != nil {
		t.Fatal(err)
	}
	g.redis.Set(ctx, "th:paused:"+user, 1, time.Minute)
	t.Cleanup(func() { g.redis.Del(context.Background(), "th:paused:"+user) })
	if err := g.Paused(ctx, user); !errors.As(err, &coded) || coded.Code() != response.CodeTradingPaused {
		t.Fatalf("want TRADING_PAUSED, got %v", err)
	}
}
