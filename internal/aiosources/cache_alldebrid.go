package aiosources

import (
	"context"
	"errors"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
)

type adProbe struct {
	done    chan struct{}
	cancel  context.CancelFunc
	callers int
	result  model.AIOAvailability
	err     error
}

func (s *debridCache) adCheck(ctx context.Context, key, hash string) (model.AIOAvailability, error) {
	identity := fingerprint(key) + ":" + hash
	s.mu.Lock()
	p := s.probes[identity]
	if p == nil {
		// Callers share this probe, so it only stops once all of them have left.
		shared, cancel := context.WithCancel(context.WithoutCancel(ctx))
		p = &adProbe{done: make(chan struct{}), cancel: cancel}
		if !s.startProbeLocked(shared, func(ctx context.Context) {
			p.result, p.err = s.adCheckOwned(ctx, key, hash)
			cancel()
			s.mu.Lock()
			if s.probes[identity] == p {
				delete(s.probes, identity)
			}
			close(p.done)
			s.mu.Unlock()
		}) {
			s.mu.Unlock()
			cancel()
			return model.AIOAvailability{}, context.Canceled
		}
		s.probes[identity] = p
	}
	p.callers++
	s.mu.Unlock()
	select {
	case <-p.done:
		return p.result, p.err
	case <-ctx.Done():
		s.mu.Lock()
		if p.callers--; p.callers == 0 {
			p.cancel()
			if s.probes[identity] == p {
				delete(s.probes, identity)
			}
		}
		s.mu.Unlock()
		return model.AIOAvailability{}, ctx.Err()
	}
}
func (s *debridCache) adCheckOwned(ctx context.Context, key, hash string) (model.AIOAvailability, error) {
	account := fingerprint(key)
	result := model.AIOAvailability{Hash: hash}
	err := s.withHash(ctx, account, hash, func() error {
		if err := s.cleanupHash(ctx, key, hash, false); err != nil {
			return err
		}
		inventory, err := s.Providers.ADInventory(ctx, key)
		if err != nil {
			return err
		}
		existing := debrid.ExistingAD(inventory, hash)
		var id int64
		owned := false
		if existing != nil {
			id = existing.ID
			result.Cached = *existing.Status == debrid.ADReadyStatus
		} else {
			added, e := s.addTemporaryMagnet(ctx, key, hash, hash)
			id = added.ID
			if id > 0 {
				owned = true
				for _, m := range inventory {
					if m.ID == id {
						owned = false
					}
				}
			}
			if owned {
				persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				err = s.DB.Availability.AddAIOCleanup(persistCtx, model.AIOCleanup{Account: account, Hash: hash, ID: id})
				cancel()
				if err != nil {
					// Ownership is already confirmed. If durable storage fails, compensate
					// directly rather than abandoning a provider-side download.
					cleanupCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
					deletion := s.Providers.ADDelete(cleanupCtx, key, id)
					stop()
					if deletion != nil {
						s.observe("cleanup", deletion)
					}
					return err
				}
			}
			if owned {
				defer s.enqueueCleanup(ctx, key, hash)
			}
			if e != nil {
				return e
			}
			result.Cached = *added.Ready
		}
		result.CheckedAt = time.Now()
		if result.Cached {
			files, e := s.Providers.ADFiles(ctx, key, id)
			if e != nil {
				return e
			}
			result.Files = files
			result.Shareable = owned && len(files) > 0
		}
		return nil
	})
	return result, err
}
func (s *debridCache) enqueueCleanup(parent context.Context, key, hash string) {
	lifetime, running := s.runningContext()
	if !running {
		return
	}
	limit, policyErr := s.DB.Runtime.RuntimeValue(lifetime, "debrid", "cleanup_jobs")
	if policyErr != nil {
		return
	}

	s.mu.Lock()
	if !s.runningLocked() {
		s.mu.Unlock()
		return
	}
	// Ownership is already durable. Leave excess jobs for recovery instead of
	// opening an unbounded number of database locks or provider requests.
	if !s.cleanupDispatch.try(limit) {
		s.mu.Unlock()
		return
	}
	// Admitted during a maintenance pause too: the check that owes this cleanup
	// is still awaited, and a restore would forget who owns the temporary item.
	release := s.detachLocked()
	s.mu.Unlock()
	go func() {
		defer release()
		defer s.cleanupDispatch.release()
		ctx, cancel := context.WithTimeout(lifetime, 60*time.Second)
		defer cancel()
		// Keep the safe operation reference, without inheriting the caller's
		// cancellation into cleanup whose ownership is already durable.
		ctx = debrid.InheritRecorder(ctx, parent)
		_ = s.withHash(ctx, fingerprint(key), hash, func() error { return s.cleanupHash(ctx, key, hash, false) })
	}()
}
func (s *debridCache) cleanupHash(ctx context.Context, key, hash string, retry bool) error {
	jobs, err := s.DB.Availability.AIOCleanup(ctx, fingerprint(key))
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if j.Hash != hash {
			continue
		}
		if j.Failed && !retry {
			return errors.New("temporary magnet cleanup requires attention")
		}
		// All ordinary deletion paths share this permit. Dispatch permits are
		// separate: a queued job waiting for a hash must not prevent its owner
		// from finishing a prior cleanup while holding that same hash lock.
		if err := s.acquireCapacity(ctx, &s.cleanupSlots, "cleanup_jobs", true); err != nil {
			return err
		}
		err = s.Providers.ADDelete(ctx, key, j.ID)
		s.cleanupSlots.release()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The job stays pending after a passing failure: the next pass retries it.
		if !temporaryCleanupFailure(err) {
			persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			saved := s.DB.Availability.FinishAIOCleanup(persist, j, err == nil)
			cancel()
			if saved != nil {
				return saved
			}
		}
		if err != nil {
			s.observe("cleanup", err)
			return err
		}
	}
	return nil
}

// temporaryCleanupFailure reports whether a later pass can succeed without the
// administrator's attention.
func temporaryCleanupFailure(err error) bool {
	switch debrid.FailureCode(err) {
	case "provider_unavailable", "rate_limit", "timeout":
		return true
	}
	return false
}

// RetryCleanup removes every temporary item still registered for the
// configured account, including those that need the administrator's attention.
func (s *debridCache) RetryCleanup(ctx context.Context) error {
	c, err := s.DB.AIOConfig(ctx)
	if err != nil {
		return err
	}
	if c.AllDebridSecret == "" {
		return model.ErrInvalid
	}
	key, err := s.key(ctx, c.AllDebridSecret)
	if err != nil {
		return err
	}
	return s.RecoverCleanup(ctx, key, true)
}

func (s *debridCache) RecoverCleanup(ctx context.Context, key string, retry bool) (cleanupResult error) {
	jobs, err := s.DB.Availability.AIOCleanup(ctx, fingerprint(key))
	if err != nil || len(jobs) == 0 {
		return err
	}
	lock := "cleanup:" + fingerprint(key)
	release, locked, err := s.DB.AIOLock(ctx, lock)
	if err != nil || !locked {
		return err
	}
	defer release()
	// An overlapping cleanup may have completed while this caller waited.
	jobs, err = s.DB.Availability.AIOCleanup(ctx, fingerprint(key))
	if err != nil || len(jobs) == 0 {
		return err
	}
	trigger := "automatic"
	if retry {
		trigger = "manual"
	}
	history, err := s.beginOperation(ctx, "cleanup", "alldebrid", trigger, "", lock)
	if err != nil {
		return err
	}
	defer func() { history.finish(ctx, cleanupResult) }()
	ctx = debrid.WithRecorder(ctx, history)
	history.checkpoint(ctx, "cleanup")
	inventory, err := s.Providers.ADInventory(ctx, key)
	if err != nil {
		return err
	}
	existing := map[int64]bool{}
	for _, m := range inventory {
		existing[m.ID] = true
	}
	for _, j := range jobs {
		if !existing[j.ID] {
			if err = s.DB.Availability.FinishAIOCleanup(ctx, j, true); err != nil {
				return err
			}
			history.run.Processed++
			history.run.Results["cleaned"]++
			continue
		}
		if j.Failed && !retry {
			continue
		}
		err = s.withHash(ctx, j.Account, j.Hash, func() error { return s.cleanupHash(ctx, key, j.Hash, retry) })
		if err != nil {
			return err
		}
		history.run.Processed++
		history.run.Results["cleaned"]++
		history.checkpoint(ctx, "cleanup")
	}
	remaining, err := s.DB.Availability.AIOCleanup(ctx, fingerprint(key))
	if err == nil && len(remaining) == 0 {
		s.observe("cleanup", nil)
	}
	return err
}
