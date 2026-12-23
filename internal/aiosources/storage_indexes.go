package aiosources

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// indexTick builds or drops at most one optional index. A build can last far
// longer than other background work, so database maintenance cancels it; an
// interrupted build starts over at a later tick.
func (s *Service) indexTick(reconcile func(context.Context) (bool, error)) (bool, error) {
	release, ok := s.beginBackgroundTick()
	if !ok {
		return false, nil
	}
	defer release()
	ctx, cancel := context.WithTimeout(s.ctx, 30*time.Minute)
	defer cancel()
	s.mu.Lock()
	if s.dbMaintenance {
		cancel()
	}
	s.stopIndexing = cancel
	s.mu.Unlock()
	return reconcile(ctx)
}

func (s *Service) storageIndexes() {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	failed := false
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-timer.C:
		}
		changed, err := s.indexTick(s.DB.ReconcileStorageIndexes)
		if s.ctx.Err() != nil {
			return
		}
		problem := err != nil && !errors.Is(err, context.Canceled)
		if problem && !failed {
			slog.Warn("Optional search index change will be retried")
		}
		failed = problem
		delay := 10 * time.Second
		if changed {
			delay = time.Second
		}
		timer.Reset(delay)
	}
}
