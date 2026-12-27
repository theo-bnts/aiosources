package aiosources

import (
	"context"
	"errors"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
)

// startProbeLocked runs a check that may add a temporary item to an account
// apart from its caller, who can leave before that item is removed. Shutdown
// still stops and awaits it, and a maintenance pause awaits it.
func (s *debridCache) startProbeLocked(ctx context.Context, probe func(context.Context)) bool {
	if !s.runningLocked() || s.dbMaintenance {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	stop := context.AfterFunc(s.ctx, cancel)
	release := s.detachLocked()
	go func() {
		defer release()
		defer cancel()
		defer stop()
		probe(ctx)
	}()
	return true
}

// detachedProbe holds the lock of one hash for the whole check and answers a
// departing caller at once.
func detachedProbe[T any](ctx context.Context, s *debridCache, account, hash string, probe func(context.Context) (T, error)) (T, error) {
	type answer struct {
		value T
		err   error
	}
	done := make(chan answer, 1)
	s.mu.Lock()
	started := s.startProbeLocked(ctx, func(ctx context.Context) {
		var result answer
		result.err = s.withHash(ctx, account, hash, func() (err error) {
			result.value, err = probe(ctx)
			return err
		})
		done <- result
	})
	s.mu.Unlock()
	var none T
	if !started {
		return none, context.Canceled
	}
	select {
	case result := <-done:
		return result.value, result.err
	case <-ctx.Done():
		return none, callerError(ctx)
	}
}

// callerError reports an elapsed deadline like a provider timeout, so a slow
// service is named to the person waiting for it.
func callerError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return debrid.NewError("timeout", "")
	}
	return ctx.Err()
}

// addTemporaryMagnet asks AllDebrid whether it holds a torrent. Refusing the
// torrent itself is an answer too: nothing was added, and it has no copy.
func (s *debridCache) addTemporaryMagnet(ctx context.Context, key, hash, magnet string) (debrid.ADMagnet, error) {
	upload, cancel := debrid.WithUploadGrace(ctx)
	defer cancel()
	item, err := s.Providers.ADAdd(upload, key, hash, magnet)
	switch debrid.FailureCode(err) {
	case "transfer_failed", "invalid_torrent", "file_too_large":
		ready := false
		return debrid.ADMagnet{Ready: &ready}, nil
	}
	return item, err
}
