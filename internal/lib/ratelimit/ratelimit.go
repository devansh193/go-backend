// Package ratelimit is a fixed-window counter in Redis, shared by all API instances.
package ratelimit

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// Allow counts one hit on key and reports whether it is within limit for the current window.
func Allow(ctx context.Context, rdb *redis.Client, key string, limit int64, window time.Duration) (bool, error) {
	var incr *redis.IntCmd
	_, err := rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		incr = p.Incr(ctx, key)
		p.ExpireNX(ctx, key, window) // set TTL only on the first hit of the window
		return nil
	})
	if err != nil {
		return false, err
	}
	return incr.Val() <= limit, nil
}
