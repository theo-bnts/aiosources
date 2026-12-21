package store

import (
	"context"
	"errors"
	"sync"
	"time"
)

const decisionCountsCacheThreshold = 100 * time.Millisecond

// Lowered in tests to exercise cache invalidation and cancellation.
var (
	decisionCountsCacheMinRows int64 = 50_000
	decisionCountsDetachGrace        = 60 * time.Second
)

type decisionCountCache struct {
	mu          sync.Mutex
	snapshot    *decisionCountsSnapshot
	flight      *decisionCountFlight
	runningDone chan struct{}
	generation  uint64
	epochCount  int64
}

type decisionCountFlight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	grace   *time.Timer
	waiters int
	snap    decisionCountsSnapshot
	err     error
}

func (s *Store) invalidateDecisionCounts() {
	s.decisions.mu.Lock()
	s.decisions.generation++
	s.decisions.snapshot = nil
	if s.decisions.flight != nil {
		if s.decisions.flight.grace != nil {
			s.decisions.flight.grace.Stop()
			s.decisions.flight.grace = nil
		}
		s.decisions.flight.cancel()
		s.decisions.flight = nil
	}
	s.decisions.mu.Unlock()
	s.torznabCountMu.Lock()
	s.torznabCountGen++
	s.torznabCounts = nil
	s.torznabCountMu.Unlock()
}

func (s *Store) cachedDecisionCounts(ctx context.Context, reader rowsQuerier) (decisionCountsSnapshot, bool) {
	s.decisions.mu.Lock()
	cached := s.decisions.snapshot
	s.decisions.mu.Unlock()
	if cached == nil || !cached.cacheable() || !sameDecisionEpochs(ctx, reader, cached.providerEpochs) {
		return decisionCountsSnapshot{}, false
	}
	return *cached, true
}

func (s *Store) hasFreshDecisionCounts(ctx context.Context) bool {
	_, ok := s.cachedDecisionCounts(ctx, s.pool)
	return ok
}

func (snap decisionCountsSnapshot) cacheable() bool {
	return snap.totals.total >= decisionCountsCacheMinRows || snap.computeDuration >= decisionCountsCacheThreshold
}

// Concurrent statistics requests share one read on the background pool. A
// navigation away cancels it only once the last interested caller has left.
func (s *Store) decisionCounts(ctx context.Context) (decisionCountsSnapshot, error) {
	if cached, ok := s.cachedDecisionCounts(ctx, s.pool); ok {
		return cached, nil
	}
	if err := ctx.Err(); err != nil {
		return decisionCountsSnapshot{}, err
	}
	flight, err := s.startDecisionCountsRefresh()
	if err != nil {
		return decisionCountsSnapshot{}, err
	}
	select {
	case <-flight.done:
		return flight.snap, flight.err
	case <-ctx.Done():
		s.decisions.mu.Lock()
		flight.waiters--
		if flight.waiters == 0 && s.decisions.flight == flight {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) && decisionCountsDetachGrace > 0 {
				if flight.grace != nil {
					flight.grace.Stop()
				}
				f := flight
				flight.grace = time.AfterFunc(decisionCountsDetachGrace, func() {
					s.decisions.mu.Lock()
					if s.decisions.flight == f && f.waiters == 0 {
						s.decisions.flight = nil
						f.cancel()
					}
					s.decisions.mu.Unlock()
				})
			} else {
				if flight.grace != nil {
					flight.grace.Stop()
					flight.grace = nil
				}
				s.decisions.flight = nil
				flight.cancel()
			}
		}
		s.decisions.mu.Unlock()
		return decisionCountsSnapshot{}, ctx.Err()
	}
}

func (s *Store) startDecisionCountsRefresh() (*decisionCountFlight, error) {
	s.mu.Lock()
	s.decisions.mu.Lock()
	if s.decisions.flight != nil {
		existing := s.decisions.flight
		existing.waiters++
		if existing.grace != nil {
			existing.grace.Stop()
			existing.grace = nil
		}
		s.decisions.mu.Unlock()
		s.mu.Unlock()
		return existing, nil
	}
	parent, release, err := s.beginBackgroundRefreshLocked()
	if err != nil {
		s.decisions.mu.Unlock()
		s.mu.Unlock()
		return nil, err
	}
	refreshCtx, cancel := context.WithTimeout(parent, 3*time.Minute)
	flight := &decisionCountFlight{done: make(chan struct{}), cancel: cancel, waiters: 1}
	prevDone := s.decisions.runningDone
	if prevDone == nil {
		s.decisions.runningDone = flight.done
	}
	gen := s.decisions.generation
	s.decisions.flight = flight
	s.decisions.mu.Unlock()
	s.mu.Unlock()

	go func() {
		defer release()
		defer func() {
			s.decisions.mu.Lock()
			if flight.grace != nil {
				flight.grace.Stop()
				flight.grace = nil
			}
			if s.decisions.runningDone == flight.done {
				s.decisions.runningDone = nil
			}
			if s.decisions.flight == flight {
				s.decisions.flight = nil
			}
			s.decisions.mu.Unlock()
			close(flight.done)
		}()
		defer cancel()
		if prevDone != nil {
			select {
			case <-prevDone:
			case <-refreshCtx.Done():
				flight.err = refreshCtx.Err()
				return
			}
			s.decisions.mu.Lock()
			if refreshCtx.Err() != nil {
				s.decisions.mu.Unlock()
				flight.err = refreshCtx.Err()
				return
			}
			s.decisions.runningDone = flight.done
			s.decisions.mu.Unlock()
		}
		snap, err := s.computeDecisionCounts(refreshCtx)
		flight.snap = snap
		flight.err = err
		if err == nil {
			s.decisions.mu.Lock()
			if s.decisions.generation == gen && s.decisions.flight == flight {
				s.decisions.snapshot = &snap
			}
			s.decisions.mu.Unlock()
		}
	}()
	return flight, nil
}
