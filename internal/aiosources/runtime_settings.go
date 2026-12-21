package aiosources

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

// Capacities may shrink while work is active. Existing work finishes; queued
// work observes the new limit without replacing channels or losing permits.
type capacityGate struct {
	mu     sync.Mutex
	active int
	wake   chan struct{}
}

func (g *capacityGate) try(limit int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.active >= limit {
		return false
	}
	g.active++
	return true
}

func (g *capacityGate) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.active--
	if g.wake != nil {
		close(g.wake)
		g.wake = nil
	}
}

func (g *capacityGate) count() int { g.mu.Lock(); defer g.mu.Unlock(); return g.active }

func (s *serviceRuntime) acquireCapacity(ctx context.Context, gate *capacityGate, key string, wait bool) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		limit, err := s.DB.Runtime.RuntimeValue(ctx, "debrid", key)
		if err != nil {
			return err
		}
		gate.mu.Lock()
		if gate.active < limit {
			gate.active++
			gate.mu.Unlock()
			return nil
		}
		if gate.wake == nil {
			gate.wake = make(chan struct{})
		}
		wake := gate.wake
		gate.mu.Unlock()
		if !wait {
			return model.ErrBusy
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (s *serviceRuntime) outgoingTimeout(ctx context.Context, key string) (time.Duration, error) {
	seconds, err := s.DB.Runtime.RuntimeValue(ctx, "outgoing", key)
	return time.Duration(seconds) * time.Second, err
}

// Leave time for reading completed observations, rechecking access and
// delivering the response when a provider is slow.
func responseWorkContext(ctx context.Context, budget time.Duration) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok {
		remaining := max(0, time.Until(deadline))
		budget = min(budget, remaining-min(remaining/5, time.Second))
	}
	return context.WithTimeout(ctx, budget)
}

func (s *serviceRuntime) prepareOutgoingClient(ctx context.Context, base *http.Client, timeoutKey string, preserveCustomTimeout bool) (http.Client, error) {
	var client http.Client
	if base != nil {
		client = *base
	}
	client.CheckRedirect = outbound.NoRedirect
	if !preserveCustomTimeout || client.Timeout == 0 {
		timeout, err := s.outgoingTimeout(ctx, timeoutKey)
		if err != nil {
			return http.Client{}, err
		}
		client.Timeout = timeout
	}
	return client, nil
}
