package database

import (
	"context"
	"encoding/json"
	"time"

	"github.com/redis/go-redis/v9"
)

func Cached[T any](ctx context.Context, rdb *redis.Client, key string, ttl time.Duration, load func() (T, error)) (T, error) {
	if raw, err := rdb.Get(ctx, key).Bytes(); err == nil {
		var v T
		if json.Unmarshal(raw, &v) == nil {
			return v, nil
		}
	}
	v, err := load()
	if err != nil {
		return v, err
	}
	if raw, err := json.Marshal(v); err == nil {
		rdb.Set(ctx, key, raw, ttl)
	}
	return v, nil
}

func Forget(ctx context.Context, rdb *redis.Client, keys ...string) {
	rdb.Del(ctx, keys...)
}
