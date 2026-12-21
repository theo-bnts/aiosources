package httpapi

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/theo-bnts/aiosources/internal/inbound"
	"github.com/theo-bnts/aiosources/internal/model"
)

type requestPolicy struct {
	clients inbound.Resolver
	limits  model.PublicLimits
}

// A short, bounded cache prevents anonymous requests (including rejected ones)
// from querying settings tables on every call. Failed reads fail admission
// closed. Administrator saves invalidate it immediately on this process.
type requestPolicyCache struct {
	mu      sync.RWMutex
	until   time.Time
	value   requestPolicy
	err     error
	loading chan struct{}
	epoch   uint64
	load    func(context.Context) (requestPolicy, error)
}

func (c *requestPolicyCache) get(ctx context.Context) (requestPolicy, error) {
	for {
		if err := ctx.Err(); err != nil {
			return requestPolicy{}, err
		}
		c.mu.RLock()
		if time.Now().Before(c.until) {
			value, err := c.value, c.err
			c.mu.RUnlock()
			return value, err
		}
		c.mu.RUnlock()

		c.mu.Lock()
		if time.Now().Before(c.until) {
			value, err := c.value, c.err
			c.mu.Unlock()
			return value, err
		}
		if pending := c.loading; pending != nil {
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return requestPolicy{}, ctx.Err()
			case <-pending:
			}
			continue
		}
		pending, epoch := make(chan struct{}), c.epoch
		c.loading = pending
		c.mu.Unlock()

		// This snapshot is shared by other callers. A disconnected visitor must
		// not cancel its refresh and cache that cancellation for everyone else.
		loadContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		value, loadErr := c.load(loadContext)
		cancel()

		ttl := time.Second
		if loadErr != nil {
			ttl = 250 * time.Millisecond
		}
		c.mu.Lock()
		if epoch == c.epoch {
			c.value, c.err, c.until = value, loadErr, time.Now().Add(ttl)
		}
		c.loading = nil
		close(pending)
		c.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return requestPolicy{}, err
		}
		return value, loadErr
	}
}

func (c *requestPolicyCache) invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.until = time.Time{}
	c.epoch++
	c.mu.Unlock()
}

func (s *server) initRequestPolicy() {
	c := &requestPolicyCache{load: func(ctx context.Context) (requestPolicy, error) {
		network, err := s.options.Store.Connections.NetworkSettingsCached(ctx)
		if err != nil {
			return requestPolicy{}, err
		}
		resolver, err := inbound.New(network.Incoming)
		if err != nil {
			return requestPolicy{}, err
		}
		return requestPolicy{clients: resolver, limits: *network.PublicLimits}, nil
	}}
	s.policies = c
	s.public = &publicAdmission{policy: c.get}
	s.auth.clientAddress = func(r *http.Request) string {
		policy, err := c.get(r.Context())
		if err != nil {
			return inbound.Direct(r)
		}
		return policy.clients.ClientIP(r)
	}
}
