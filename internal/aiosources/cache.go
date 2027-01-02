package aiosources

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

type debridCache struct {
	*serviceRuntime
	flights             map[string]*flight
	refreshActive       map[string]bool
	refreshCooldown     map[string]time.Time
	probes              map[string]*adProbe
	localLocks          map[string]chan struct{}
	visitorPreparations map[string]visitorPreparation
	recentVisitorMisses map[string]model.AIOAvailability
	serviceNotices      map[string]serviceNotice
	slots               capacityGate
	cleanupSlots        capacityGate
	cleanupDispatch     capacityGate
	// Public probes have their own capacity, preserving room for administrator work.
	publicProbes map[string]*capacityGate
}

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

func (s *debridCache) hasActiveFlight(service, account, resource string, hashes []string) bool {
	identity := flightIdentity(service, account, resource, hashes)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flights[identity] != nil
}

func (s *debridCache) automaticFlights() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	active := 0
	for _, f := range s.flights {
		if f.automatic {
			active++
		}
	}
	return active
}

func (s *debridCache) cacheFlightTriggered(service, key, resource string, hashes []string, c model.AIOConfig, trigger string, warm bool) (*flight, error) {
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
	release := s.detachLocked()
	go func() {
		defer release()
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
		if f.automatic {
			f.err = s.acquireCapacity(ctx, &s.slots, "cache_jobs", true)
		} else {
			f.err = s.acquireCheckSlot(ctx, &s.slots, "cache_jobs", accountCheckSlot, false)
		}
		if f.err != nil {
			return
		}
		defer s.slots.release()
		f.err = s.checkResourceTriggered(withFlight(ctx, f), service, key, resource, hashes, c, trigger)
	}()
	return f, nil
}

// joinFlight waits for a shared check until the caller's own deadline.
// Subscribing keeps each verified item saved as soon as it is known.
func (s *debridCache) joinFlight(ctx context.Context, service, key, resource string, hashes []string, c model.AIOConfig, trigger string) error {
	f, err := s.cacheFlightTriggered(service, key, resource, hashes, c, trigger, false)
	if err != nil {
		return err
	}
	_, unsubscribe := f.subscribe()
	defer unsubscribe()
	select {
	case <-f.done:
		return f.err
	case <-ctx.Done():
		return callerError(ctx)
	}
}

func freshResource(v model.AIOResource, hashes []string, now time.Time, ttl time.Duration) bool {
	return slices.Equal(v.Hashes, hashes) && !now.Before(v.CheckedAt) && now.Sub(v.CheckedAt) < ttl
}

// resourceDue applies the saved retry delay. The last check before expiry
// renews evidence that would otherwise lapse during a longer delay.
func resourceDue(v model.AIOResource, now time.Time, ttl time.Duration, policy map[string]int) bool {
	finalAt := v.CheckedAt.Add(ttl - 2*time.Minute)
	if !now.Before(finalAt) && v.LastAttempt.Before(finalAt) {
		return true
	}
	delay := model.RetryBackoff(v.Retry-1, time.Duration(policy["delay_minutes"])*time.Minute, time.Duration(policy["maximum_hours"])*time.Hour)
	return now.Sub(v.LastAttempt) >= delay
}

type resourceCheck struct {
	state  model.AIOResource
	hashes []string
	retry  bool
}

// planResourceCheck keeps the releases to ask for now, those without a usable
// answer. The retry delay paces automatic checks and the releases that the last
// check left without an answer. A person never waits for it to renew an answer.
func (s *debridCache) planResourceCheck(ctx context.Context, c model.AIOConfig, service, account, resource string, hashes []string, trigger string) (resourceCheck, error) {
	now := time.Now()
	ttl := time.Duration(c.CacheMinutes) * time.Minute
	check := resourceCheck{retry: true}
	usable, err := s.DB.Availability.AIOAvailability(ctx, service, account, hashes, c.AvailabilityWindow(now))
	if err != nil {
		return check, err
	}
	check.hashes = withoutAnswer(hashes, usable)
	if len(check.hashes) == 0 {
		return check, nil
	}
	state, found, err := s.DB.Availability.AIOResource(ctx, service, account, resource)
	if err != nil {
		return check, err
	}
	if !found || !freshResource(state, hashes, now, ttl) {
		check.state = model.AIOResource{Key: resource, Service: service, Account: account, Hashes: hashes, CheckedAt: now}
		return check, nil
	}
	check.state = state
	policy, err := s.DB.Runtime.RuntimeValues(ctx, "debrid_retries")
	if err != nil || resourceDue(state, now, ttl, policy) {
		return check, err
	}
	check.retry = false
	if trigger == "automatic" {
		check.hashes = nil
		return check, nil
	}
	answered, err := s.DB.Availability.AIOAvailability(ctx, service, account, check.hashes, model.AvailabilityWindow{After: state.LastAttempt})
	if err != nil {
		return check, err
	}
	waiting := withoutAnswer(check.hashes, answered)
	check.hashes = slices.DeleteFunc(check.hashes, func(hash string) bool { return slices.Contains(waiting, hash) })
	return check, nil
}

func withoutAnswer(hashes []string, answers []model.AIOAvailability) []string {
	answered := make(map[string]bool, len(answers))
	for _, item := range answers {
		answered[item.Hash] = true
	}
	return slices.DeleteFunc(slices.Clone(hashes), func(hash string) bool { return answered[hash] })
}

func (s *debridCache) checkResourceTriggered(ctx context.Context, service, key, resource string, hashes []string, c model.AIOConfig, trigger string) (checkResult error) {
	account := fingerprint(key)
	release, locked, err := s.DB.AIOLock(ctx, "resource:"+service+":"+account+":"+resource)
	if err != nil {
		return err
	}
	if !locked {
		return nil
	}
	defer release()
	generation, err := s.DB.Availability.AIOCacheGeneration(ctx)
	if err != nil {
		return err
	}
	check, err := s.planResourceCheck(ctx, c, service, account, resource, hashes, trigger)
	if err != nil || len(check.hashes) == 0 {
		return err
	}
	v, todo := check.state, check.hashes
	history, err := s.beginOperation(ctx, "cache", service, trigger, resource, "resource:"+service+":"+account+":"+resource)
	if err != nil {
		return err
	}
	defer func() { history.finish(ctx, checkResult) }()
	ctx = debrid.WithRecorder(ctx, history)
	history.checkpoint(ctx, "availability")
	v.Generation = generation
	v.LastAttempt = time.Now()
	if check.retry {
		v.Retry++
	}
	if err := s.DB.Availability.SaveAIOResource(ctx, v); err != nil {
		return err
	}
	var checkErr error
	activeFlight := currentFlight(ctx)
	if service != "alldebrid" {
		totalSaved := 0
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
					if saveErr := s.DB.Availability.SaveAIOAvailability(ctx, service, account, item); saveErr != nil {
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
				currentGen, genErr := s.DB.Availability.AIOCacheGeneration(saveCtx)
				if genErr != nil {
					saveCancel()
					return genErr
				}
				if currentGen == generation {
					for i := range remaining {
						remaining[i].Generation = generation
					}
					if saveErr := s.DB.Availability.SaveAIOAvailabilityBatch(saveCtx, service, account, remaining); saveErr != nil {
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
			totalSaved += saved
			if e != nil {
				if ctx.Err() != nil {
					if errors.Is(ctx.Err(), context.DeadlineExceeded) && totalSaved == 0 {
						var pe *debrid.Error
						if errors.As(e, &pe) && pe.Code == "timeout" {
							return pe
						}
					}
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
func (s *debridCache) withHash(ctx context.Context, account, hash string, work func() error) error {
	release, err := s.waitLock(ctx, "magnet:"+account+":"+hash)
	if err != nil {
		return err
	}
	defer release()
	return work()
}

// waitLock waits for a lock shared by every instance. Callers of this process
// queue in memory first: each attempt on PostgreSQL opens a connection.
func (s *debridCache) waitLock(ctx context.Context, lockKey string) (func(), error) {
	for {
		s.mu.Lock()
		if s.localLocks == nil {
			s.localLocks = map[string]chan struct{}{}
		}
		if wait, busy := s.localLocks[lockKey]; busy {
			s.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-wait:
			}
			continue
		}
		s.localLocks[lockKey] = make(chan struct{})
		s.mu.Unlock()
		break
	}
	leave := func() {
		s.mu.Lock()
		close(s.localLocks[lockKey])
		delete(s.localLocks, lockKey)
		s.mu.Unlock()
	}
	for {
		release, locked, err := s.DB.AIOLock(ctx, lockKey)
		if err == nil && locked {
			return func() {
				release()
				leave()
			}, nil
		}
		if err == nil {
			err = outbound.Wait(ctx, 100*time.Millisecond)
		}
		if err != nil {
			leave()
			return nil, err
		}
	}
}

func (s *debridCache) availability(ctx context.Context, c model.AIOConfig, resource string, hashes []string, trigger string) (map[string]map[string]model.AIOAvailability, error) {
	out, _, err := s.availabilityWithErrors(ctx, c, resource, hashes, trigger)
	return out, err
}
func (s *debridCache) availabilityWithErrors(ctx context.Context, c model.AIOConfig, resource string, hashes []string, trigger string) (map[string]map[string]model.AIOAvailability, map[string]string, error) {
	sort.Strings(hashes)
	hashes = uniqueStrings(hashes)
	out := map[string]map[string]model.AIOAvailability{}
	keys := map[string]string{}
	defer clear(keys)
	window := c.AvailabilityWindow(time.Now())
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
		shared, err := s.DB.Availability.SharedAvailability(ctx, service, hashes, window)
		if err != nil {
			return nil, nil, err
		}
		out[service] = map[string]model.AIOAvailability{}
		for _, a := range shared {
			out[service][a.Hash] = a
		}
		missing := withoutAnswer(hashes, shared)
		if len(missing) == 0 {
			continue
		}
		if service == "deepbrid" {
			prepared, err := s.DB.Availability.AIOPreparations(ctx, service, fingerprint(key), missing)
			if err != nil {
				return nil, nil, err
			}
			if len(prepared) == 0 {
				continue
			}
		}
		resourceState, found, err := s.DB.Availability.AIOResource(ctx, service, fingerprint(key), resource)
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
			}
		}
		if serviceErrors[service] == "" {
			if code := s.serviceNotice(service, key); code != "" {
				serviceErrors[service] = code
			}
		}
		// The response did not wait for a warm resource: its last uncached answers
		// are shown until the running check replaces them.
		items, err := s.DB.Availability.AIOAvailability(ctx, service, fingerprint(key), hashes, model.AvailabilityWindow{After: window.After})
		if err != nil {
			return nil, nil, err
		}
		mergeAccountAvailability(out[service], service, items)
		s.scheduleBackgroundChecks(ctx, service, key, resource, hashes, out[service], c, false, 0, 0, trigger)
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
