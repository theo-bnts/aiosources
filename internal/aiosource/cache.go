package aiosource

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/stremio"
)

type flightContextKey struct{}

func withFlight(ctx context.Context, f *flight) context.Context {
	if f == nil {
		return ctx
	}
	return context.WithValue(ctx, flightContextKey{}, f)
}

func currentFlight(ctx context.Context) *flight {
	f, _ := ctx.Value(flightContextKey{}).(*flight)
	return f
}

func notifyFlight(ctx context.Context, item model.AIOAvailability) {
	if f := currentFlight(ctx); f != nil {
		f.notify(item)
	}
}

func flightIdentity(service, account, resource string, hashes []string) string {
	return service + ":" + account + ":" + resource + ":" + fingerprint(strings.Join(hashes, ","))
}

func (s *Service) hasActiveFlight(service, account, resource string, hashes []string) bool {
	identity := flightIdentity(service, account, resource, hashes)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flights[identity] != nil
}

func (s *Service) cacheFlight(service, key, resource string, hashes []string, c model.AIOConfig) (*flight, error) {
	return s.cacheFlightTriggered(service, key, resource, hashes, c, "playback", false)
}
func (s *Service) cacheFlightTriggered(service, key, resource string, hashes []string, c model.AIOConfig, trigger string, warm bool) (*flight, error) {
	account := fingerprint(key)
	identity := flightIdentity(service, account, resource, hashes)
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.flights[identity]
	// A follow-up owns cancellation of the warm check it replaces. Until
	// shutdown closes admission, let it propagate an already cancelled context
	// to that check. A new chain always requires a live service.
	if s.closed || s.ctx == nil || (previous == nil && s.ctx.Err() != nil) {
		return nil, model.ErrConflict
	}
	if s.maintenanceActiveLocked() {
		return nil, model.ErrBusy
	}
	if previous != nil && (warm || !previous.warm) {
		return previous, nil
	}
	if previous == nil && len(s.flights) >= 64 {
		return nil, model.ErrBusy
	}
	ctx, cancel := context.WithCancel(s.ctx)
	f := &flight{done: make(chan struct{}), cancel: cancel, warm: warm, automatic: trigger == "automatic"}
	s.flights[identity] = f
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		defer func() {
			f.finish()
			s.mu.Lock()
			if s.flights[identity] == f {
				delete(s.flights, identity)
			}
			close(f.done)
			s.mu.Unlock()
		}()
		if previous != nil {
			// An expired resource joining a warm retry needs a full check,
			// including previously positive hashes. Queue one owned follow-up
			// rather than treating the older retry as that full check.
			select {
			case <-previous.done:
			case <-ctx.Done():
				// Cancellation must reach the replaced check before this owner
				// completes, including when reset precedes this goroutine's start.
				previous.cancel()
				f.err = ctx.Err()
				return
			}
		}
		if err := s.acquireCapacity(ctx, &s.slots, "cache_jobs", true); err != nil {
			f.err = err
			return
		}
		defer s.slots.release()
		f.err = s.checkResourceTriggered(withFlight(ctx, f), service, key, resource, hashes, c, trigger)
	}()
	return f, nil
}
func RetryDelay(attempt int) time.Duration {
	return model.RetryBackoff(attempt, 15*time.Minute, 48*time.Hour)
}
func freshResource(v model.AIOResource, hashes []string, now time.Time, ttl time.Duration) bool {
	return slices.Equal(v.Hashes, hashes) && !now.Before(v.CheckedAt) && now.Sub(v.CheckedAt) < ttl
}
func (s *Service) checkResource(ctx context.Context, service, key, resource string, hashes []string, c model.AIOConfig) error {
	return s.checkResourceTriggered(ctx, service, key, resource, hashes, c, "playback")
}
func (s *Service) checkResourceTriggered(ctx context.Context, service, key, resource string, hashes []string, c model.AIOConfig, trigger string) (checkResult error) {
	if trigger == "automatic" {
		current, err := s.DB.AIOConfig(ctx)
		if err != nil {
			return err
		}
		if !current.AutoCache {
			return nil
		}
	}
	account := fingerprint(key)
	release, locked, err := s.DB.AIOLock(ctx, "resource:"+service+":"+account+":"+resource)
	if err != nil {
		return err
	}
	if !locked {
		return nil
	}
	defer release()
	generation, err := s.DB.AIOCacheGeneration(ctx)
	if err != nil {
		return err
	}
	ttl := time.Duration(c.CacheMinutes) * time.Minute
	now := time.Now()
	v, found, err := s.DB.AIOResource(ctx, service, account, resource)
	if err != nil {
		return err
	}
	full := !found || !freshResource(v, hashes, now, ttl)
	finalAt := v.CheckedAt.Add(ttl - 2*time.Minute)
	finalDue := !now.Before(finalAt) && v.LastAttempt.Before(finalAt)
	policy, err := s.DB.RuntimeValues(ctx, "debrid_retries")
	if err != nil {
		return err
	}
	retryDelay := model.RetryBackoff(v.Retry-1, time.Duration(policy["delay_minutes"])*time.Minute, time.Duration(policy["maximum_hours"])*time.Hour)
	if !full && now.Sub(v.LastAttempt) < retryDelay && !finalDue {
		return nil
	}
	todo := append([]string{}, hashes...)
	if !full {
		previous, err := s.DB.AIOAvailability(ctx, service, account, hashes, now.Add(-ttl))
		if err != nil {
			return err
		}
		positive := map[string]bool{}
		for _, a := range previous {
			if a.Cached {
				positive[a.Hash] = true
			}
		}
		todo = todo[:0]
		for _, h := range hashes {
			if !positive[h] {
				todo = append(todo, h)
			}
		}
		if len(todo) == 0 {
			return nil
		}
	}
	history, err := s.beginOperation(ctx, "cache", service, trigger, resource, "resource:"+service+":"+account+":"+resource)
	if err != nil {
		return err
	}
	defer func() { history.finish(ctx, checkResult) }()
	ctx = debrid.WithRecorder(ctx, history)
	history.checkpoint(ctx, "availability")
	if full {
		v = model.AIOResource{Key: resource, Service: service, Account: account, Hashes: hashes, CheckedAt: now}
	}
	v.Generation = generation
	v.LastAttempt = now
	v.Retry++
	if err := s.DB.SaveAIOResource(ctx, v); err != nil {
		return err
	}
	var checkErr error
	activeFlight := currentFlight(ctx)
	if service != "alldebrid" {
		for start := 0; start < len(todo); start += 100 {
			batch := todo[start:min(len(todo), start+100)]
			savedHashes := map[string]bool{}
			var streamSaveErr error
			batchCtx := ctx
			if activeFlight != nil {
				batchCtx = debrid.WithAvailabilityObserver(ctx, func(item model.AIOAvailability) {
					if ctx.Err() != nil || streamSaveErr != nil || savedHashes[item.Hash] || !activeFlight.hasWatchers() {
						return
					}
					item.Generation = generation
					if saveErr := s.DB.SaveAIOAvailability(ctx, service, account, item); saveErr != nil {
						streamSaveErr = saveErr
						return
					}
					savedHashes[item.Hash] = true
					history.run.Processed++
					if item.Cached {
						history.run.Results["cached"]++
					} else {
						history.run.Results["uncached"]++
					}
					activeFlight.notify(item)
				})
			}
			results, e := s.checkProviderAvailability(batchCtx, service, key, batch, false)
			if streamSaveErr != nil {
				return streamSaveErr
			}
			// Persist any verified partial results returned before a mid-batch
			// provider failure so successful checks are not discarded.
			saved := len(savedHashes)
			remaining := results
			if len(savedHashes) > 0 {
				remaining = make([]model.AIOAvailability, 0, len(results))
				for _, item := range results {
					if !savedHashes[item.Hash] {
						remaining = append(remaining, item)
					}
				}
			}
			if len(remaining) > 0 && (ctx.Err() == nil || errors.Is(ctx.Err(), context.DeadlineExceeded)) {
				saveCtx, saveCancel := context.WithCancel(ctx)
				if ctx.Err() != nil {
					saveCancel()
					saveCtx, saveCancel = context.WithTimeout(context.WithoutCancel(ctx), time.Second)
				}
				currentGen, genErr := s.DB.AIOCacheGeneration(saveCtx)
				if genErr != nil {
					saveCancel()
					return genErr
				}
				if currentGen == generation {
					for i := range remaining {
						remaining[i].Generation = generation
					}
					if saveErr := s.DB.SaveAIOAvailabilityBatch(saveCtx, service, account, remaining); saveErr != nil {
						saveCancel()
						return saveErr
					}
					saved += len(remaining)
					history.run.Processed += int64(len(remaining))
					for _, a := range remaining {
						if a.Cached {
							history.run.Results["cached"]++
						} else {
							history.run.Results["uncached"]++
						}
						if activeFlight != nil {
							activeFlight.notify(a)
						}
					}
				}
				saveCancel()
			}
			if e != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				history.run.Errors += int64(max(0, len(batch)-saved))
				if saved > 0 {
					history.checkpoint(ctx, "availability")
				}
				checkErr = e
				break
			}
			history.checkpoint(ctx, "availability")
		}
	} else {
		checkErr = s.checkADResource(ctx, key, todo, generation, history)
	}
	s.observe(service, checkErr)
	s.updateServiceNotice(service, key, checkErr)
	return checkErr
}
func (s *Service) withHash(ctx context.Context, account, hash string, work func() error) error {
	lockKey := "magnet:" + account + ":" + hash
	// Serialize same-process callers in memory first so concurrent requests for
	// the same hash never hammer PostgreSQL with 100ms advisory-lock polls.
	for {
		s.mu.Lock()
		if s.hashLocks == nil {
			s.hashLocks = map[string]chan struct{}{}
		}
		if wait, busy := s.hashLocks[lockKey]; busy {
			s.mu.Unlock()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-wait:
			}
			continue
		}
		done := make(chan struct{})
		s.hashLocks[lockKey] = done
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			delete(s.hashLocks, lockKey)
			close(done)
			s.mu.Unlock()
		}()
		break
	}
	for {
		release, locked, err := s.DB.AIOLock(ctx, lockKey)
		if err != nil {
			return err
		}
		if locked {
			defer release()
			return work()
		}
		if err := outbound.Wait(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
}

type adProbe struct {
	done   chan struct{}
	result model.AIOAvailability
	err    error
}

func (s *Service) adCheck(ctx context.Context, key, hash string) (model.AIOAvailability, error) {
	identity := fingerprint(key) + ":" + hash
	s.mu.Lock()
	if p := s.probes[identity]; p != nil {
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return model.AIOAvailability{}, ctx.Err()
		case <-p.done:
			return p.result, p.err
		}
	}
	p := &adProbe{done: make(chan struct{})}
	s.probes[identity] = p
	s.mu.Unlock()
	p.result, p.err = s.adCheckOwned(ctx, key, hash)
	s.mu.Lock()
	delete(s.probes, identity)
	close(p.done)
	s.mu.Unlock()
	return p.result, p.err
}
func (s *Service) adCheckOwned(ctx context.Context, key, hash string) (model.AIOAvailability, error) {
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
			added, e := s.Providers.ADAdd(ctx, key, hash, hash)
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
				err = s.DB.AddAIOCleanup(persistCtx, model.AIOCleanup{Account: account, Hash: hash, ID: id})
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
			if files, e := s.Providers.ADFiles(ctx, key, id); e == nil {
				result.Files = files
				result.Shareable = owned && len(files) > 0
			}
		}
		return nil
	})
	return result, err
}
func (s *Service) enqueueCleanup(parent context.Context, key, hash string) {
	lifetime, running := s.runningContext()
	if !running {
		return
	}
	limit, policyErr := s.DB.RuntimeValue(lifetime, "debrid", "cleanup_jobs")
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
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		defer s.cleanupDispatch.release()
		ctx, cancel := context.WithTimeout(lifetime, 60*time.Second)
		defer cancel()
		// Keep the safe operation reference, without inheriting the caller's
		// cancellation into cleanup whose ownership is already durable.
		ctx = debrid.InheritRecorder(ctx, parent)
		_ = s.withHash(ctx, fingerprint(key), hash, func() error { return s.cleanupHash(ctx, key, hash, false) })
	}()
}
func (s *Service) cleanupHash(ctx context.Context, key, hash string, retry bool) error {
	jobs, err := s.DB.AIOCleanup(ctx, fingerprint(key))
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
		persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		saved := s.DB.FinishAIOCleanup(persist, j, err == nil)
		cancel()
		if saved != nil {
			return saved
		}
		if err != nil {
			s.observe("cleanup", err)
			return err
		}
	}
	return nil
}
func (s *Service) RecoverCleanup(ctx context.Context, key string, retry bool) (cleanupResult error) {
	jobs, err := s.DB.AIOCleanup(ctx, fingerprint(key))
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
	jobs, err = s.DB.AIOCleanup(ctx, fingerprint(key))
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
			if err = s.DB.FinishAIOCleanup(ctx, j, true); err != nil {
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
	remaining, err := s.DB.AIOCleanup(ctx, fingerprint(key))
	if err == nil && len(remaining) == 0 {
		s.observe("cleanup", nil)
	}
	return err
}
func (s *Service) Availability(ctx context.Context, c model.AIOConfig, resource string, hashes []string) (map[string]map[string]model.AIOAvailability, error) {
	out, _, err := s.availabilityWithErrors(ctx, c, resource, hashes, "playback")
	return out, err
}
func (s *Service) availability(ctx context.Context, c model.AIOConfig, resource string, hashes []string, trigger string) (map[string]map[string]model.AIOAvailability, error) {
	out, _, err := s.availabilityWithErrors(ctx, c, resource, hashes, trigger)
	return out, err
}
func (s *Service) availabilityWithErrors(ctx context.Context, c model.AIOConfig, resource string, hashes []string, trigger string) (map[string]map[string]model.AIOAvailability, map[string]string, error) {
	sort.Strings(hashes)
	hashes = uniqueStrings(hashes)
	out := map[string]map[string]model.AIOAvailability{}
	keys := map[string]string{}
	defer clear(keys)
	flights := []*flight{}
	flightServices := map[string]*flight{}
	for service, name := range c.DebridSecrets() {
		if name == "" {
			continue
		}
		key, err := s.key(ctx, name)
		if err != nil {
			return nil, nil, err
		}
		keys[service] = key
		// Decide from the resource that existed before starting this check.
		// A first check writes its retry state before any observation arrives;
		// reading after launch could incorrectly treat a cold check as warm.
		shared, err := s.DB.SharedAvailability(ctx, service, hashes, time.Now().Add(-time.Duration(c.CacheMinutes)*time.Minute))
		if err != nil {
			return nil, nil, err
		}
		out[service] = map[string]model.AIOAvailability{}
		for _, a := range shared {
			out[service][a.Hash] = a
		}
		missing := []string{}
		for _, h := range hashes {
			if _, ok := out[service][h]; !ok {
				missing = append(missing, h)
			}
		}
		if len(missing) == 0 {
			continue
		}
		if service == "deepbrid" {
			prepared, err := s.DB.AIOPreparations(ctx, service, fingerprint(key), missing)
			if err != nil {
				return nil, nil, err
			}
			if len(prepared) == 0 {
				continue
			}
		}
		resourceState, found, err := s.DB.AIOResource(ctx, service, fingerprint(key), resource)
		if err != nil {
			return nil, nil, err
		}
		warm := found && freshResource(resourceState, missing, time.Now(), time.Duration(c.CacheMinutes)*time.Minute)
		f, err := s.cacheFlightTriggered(service, key, resource, missing, c, trigger, warm)
		if err == nil && (!warm || !f.warm) {
			flights = append(flights, f)
			flightServices[service] = f
		} else if err != nil && !errors.Is(err, model.ErrBusy) {
			return nil, nil, err
		}
	}
	wait, cancel := responseWorkContext(ctx, time.Duration(c.ResponseSeconds)*time.Second)
	defer cancel()
	for _, f := range flights {
		select {
		case <-f.done:
		case <-wait.Done():
		}
	}
	serviceErrors := map[string]string{}
	for service, key := range keys {
		if f := flightServices[service]; f != nil {
			select {
			case <-f.done:
				if code := stremio.ServiceErrorCode(f.err); code != "" {
					serviceErrors[service] = code
				}
			default:
				serviceErrors[service] = "timeout"
			}
		}
		if serviceErrors[service] == "" {
			if code := s.serviceNotice(service, key); code != "" {
				serviceErrors[service] = code
			}
		}
		items, err := s.DB.AIOAvailability(ctx, service, fingerprint(key), hashes, time.Now().Add(-time.Duration(c.CacheMinutes)*time.Minute))
		if err != nil {
			return nil, nil, err
		}
		mergeAccountAvailability(out[service], service, items)
		s.scheduleServiceAgingRefresh(service, key, resource, hashes, out[service], c, false, 0, trigger)
	}
	return out, serviceErrors, nil
}

func mergeAccountAvailability(target map[string]model.AIOAvailability, service string, items []model.AIOAvailability) {
	for _, a := range items {
		if current, ok := target[a.Hash]; ok && service == "alldebrid" && current.Cached && !a.Cached {
			// An inventory entry still downloading is account-specific. It
			// cannot invalidate verified, fresh provider-wide availability.
			continue
		}
		if current, ok := target[a.Hash]; !ok || a.CheckedAt.After(current.CheckedAt) {
			target[a.Hash] = a
		}
	}
}
func uniqueStrings(in []string) []string {
	out := []string{}
	for _, s := range in {
		if len(out) == 0 || out[len(out)-1] != s {
			out = append(out, s)
		}
	}
	return out
}
