package postgres

import (
	"context"
	"sync"
	"time"
)

// Snapshot provides a coalescing singleflight short-TTL cache with epoch-safe
// invalidation so concurrent callers share one database read while local writes
// never observe stale cached values.
type Snapshot[T any] struct {
	mu      sync.Mutex
	value   T
	until   time.Time
	loading chan struct{}
	epoch   uint64
}

func (c *Snapshot[T]) Invalidate() {
	c.mu.Lock()
	c.until = time.Time{}
	c.epoch++
	c.mu.Unlock()
}

func (c *Snapshot[T]) Get(ctx context.Context, ttl time.Duration, load func(context.Context) (T, error)) (T, error) {
	var zero T
	for {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		c.mu.Lock()
		if time.Now().Before(c.until) {
			value := c.value
			c.mu.Unlock()
			return value, nil
		}
		if pending := c.loading; pending != nil {
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return zero, ctx.Err()
			case <-pending:
			}
			continue
		}
		pending, epoch := make(chan struct{}), c.epoch
		c.loading = pending
		c.mu.Unlock()

		loaded, err := load(ctx)

		c.mu.Lock()
		if err == nil && epoch == c.epoch {
			c.value, c.until = loaded, time.Now().Add(ttl)
		}
		c.loading = nil
		close(pending)
		c.mu.Unlock()
		if err != nil {
			return zero, err
		}
		return loaded, nil
	}
}
