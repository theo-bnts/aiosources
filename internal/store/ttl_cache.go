package store

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/model"
)

// ttlCache provides a coalescing singleflight short-TTL cache with epoch-safe
// invalidation so concurrent callers share one database read while local writes
// never observe stale cached values.
type ttlCache[T any] struct {
	mu      sync.Mutex
	value   T
	until   time.Time
	loading chan struct{}
	epoch   uint64
}

func (c *ttlCache[T]) invalidate() {
	c.mu.Lock()
	c.until = time.Time{}
	c.epoch++
	c.mu.Unlock()
}

func (c *ttlCache[T]) get(ctx context.Context, ttl time.Duration, load func(context.Context) (T, error)) (T, error) {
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

func cloneAIOConfig(c model.AIOConfig) model.AIOConfig {
	c.SoftwarePlatforms = slices.Clone(c.SoftwarePlatforms)
	c.OpenLibraryLanguages = slices.Clone(c.OpenLibraryLanguages)
	c.MusicBrainzTypes = slices.Clone(c.MusicBrainzTypes)
	c.MusicBrainzLanguages = slices.Clone(c.MusicBrainzLanguages)
	c.Trackers = maps.Clone(c.Trackers)
	return c
}

func cloneNestedStringMap(in map[string]map[string]string) map[string]map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]map[string]string, len(in))
	for k, v := range in {
		out[k] = maps.Clone(v)
	}
	return out
}

func cloneNetworkSettings(n model.NetworkSettings) model.NetworkSettings {
	n.Proxies = slices.Clone(n.Proxies)
	n.Overrides = maps.Clone(n.Overrides)
	n.RoleRouting = cloneNestedStringMap(n.RoleRouting)
	n.UserRouting = cloneNestedStringMap(n.UserRouting)
	if n.Incoming != nil {
		inc := *n.Incoming
		inc.TrustedProxies = slices.Clone(inc.TrustedProxies)
		n.Incoming = &inc
	}
	if n.PublicLimits != nil {
		lim := *n.PublicLimits
		n.PublicLimits = &lim
	}
	return n
}

func cloneVirusTotalSettings(v model.VirusTotalSettings) model.VirusTotalSettings {
	v.UserOverrides = maps.Clone(v.UserOverrides)
	v.Categories = slices.Clone(v.Categories)
	return v
}

func cloneStorageRetention(r model.StorageRetentionSettings) model.StorageRetentionSettings {
	r.Days = maps.Clone(r.Days)
	return r
}

// withTx runs fn inside a database transaction on pool, rolling back on error
// and wrapping begin/commit failures through databaseError.
func withTx(ctx context.Context, pool *pgxpool.Pool, op string, fn func(pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return databaseError("begin "+op, err)
	}
	defer rollback(tx)
	if err := fn(tx); err != nil {
		return err
	}
	return databaseError("commit "+op, tx.Commit(ctx))
}

// withReadTx runs fn inside a read-only transaction on pool.
func withReadTx(ctx context.Context, pool *pgxpool.Pool, op string, fn func(pgx.Tx) error) error {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return databaseError("begin "+op, err)
	}
	defer rollback(tx)
	if err := fn(tx); err != nil {
		return err
	}
	return databaseError("finish "+op, tx.Commit(ctx))
}
