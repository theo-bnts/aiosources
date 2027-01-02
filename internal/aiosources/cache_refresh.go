package aiosources

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

const (
	maxRefreshCooldownEntries = 4096
	maxRefreshCooldown        = 5 * time.Minute
	minPublicRefreshTimeout   = 30 * time.Second
	maxPublicRefreshTimeout   = 3 * time.Minute
	defaultPublicRefreshWait  = 2 * time.Minute
)

// observationNeedsRefresh reports whether a still-valid positive cache entry
// has reached half its TTL (<= 50% lifetime remaining) and should be refreshed
// asynchronously after serving the cached response to the caller.
func observationNeedsRefresh(a model.AIOAvailability, now time.Time, ttl time.Duration) bool {
	if !a.Cached || ttl <= 0 || a.CheckedAt.IsZero() || now.Before(a.CheckedAt) {
		return false
	}
	age := now.Sub(a.CheckedAt)
	return age >= ttl/2 && age < ttl
}

func refreshCooldownDuration(ttl time.Duration) time.Duration {
	d := min(ttl/4, maxRefreshCooldown)
	if d < time.Second {
		return time.Second
	}
	return d
}

func canProactivelyRefresh(service string, public bool) bool {
	switch service {
	case "alldebrid", "debridlink", "premiumize", "torbox":
		return true
	case "realdebrid":
		// Real-Debrid observations are account-scoped (Shareable=false), so
		// visitor requests cannot persist refreshed entries to shared cache.
		return !public
	default:
		// Deepbrid only inspects previously prepared transfers.
		return false
	}
}

func collectAgingHashes(orderedHashes []string, states map[string]model.AIOAvailability, now time.Time, ttl time.Duration, limit int) []string {
	if len(orderedHashes) == 0 || len(states) == 0 || ttl <= 0 {
		return nil
	}
	seen := make(map[string]bool, len(orderedHashes))
	var aging []string
	for _, hash := range orderedHashes {
		if hash == "" || seen[hash] {
			continue
		}
		seen[hash] = true
		if obs, ok := states[hash]; ok && observationNeedsRefresh(obs, now, ttl) {
			aging = append(aging, hash)
			if limit > 0 && len(aging) >= limit {
				break
			}
		}
	}
	return aging
}

// collectUncheckedHashes keeps the order of the results, so the releases listed
// first are checked first.
func collectUncheckedHashes(orderedHashes []string, states map[string]model.AIOAvailability, limit int) []string {
	var unchecked []string
	for _, hash := range orderedHashes {
		if len(unchecked) >= limit {
			break
		}
		if _, known := states[hash]; !known {
			unchecked = append(unchecked, hash)
		}
	}
	return unchecked
}

func (s *debridCache) scheduleAgingCacheRefresh(ctx context.Context, c model.AIOConfig, resource string, orderedHashes []string, availability map[string]map[string]model.AIOAvailability, visitor *PublicInstallation, maxCached int, trigger string) {
	if !c.AutoCache || len(orderedHashes) == 0 || len(availability) == 0 || c.CacheMinutes <= 0 {
		return
	}
	ttl := time.Duration(c.CacheMinutes) * time.Minute
	now := time.Now()
	public := visitor != nil
	for _, service := range model.DebridServices() {
		if !canProactivelyRefresh(service, public) {
			continue
		}
		aging := collectAgingHashes(orderedHashes, availability[service], now, ttl, maxCached)
		if len(aging) == 0 {
			continue
		}
		key := ""
		if visitor != nil {
			key = visitor.Services[service]
		} else if ref := c.DebridSecret(service); ref != "" {
			var err error
			key, err = s.key(ctx, ref)
			if err != nil {
				continue
			}
		}
		if key == "" {
			continue
		}
		s.launchBackgroundChecks(ctx, service, key, resource, aging, c, public, trigger)
	}
}

// scheduleBackgroundChecks keeps working once the response is ready. It renews
// the cached results about to expire, then checks up to extra other releases on
// the services whose observations help every later request.
func (s *debridCache) scheduleBackgroundChecks(ctx context.Context, service, key, resource string, orderedHashes []string, states map[string]model.AIOAvailability, c model.AIOConfig, public bool, maxCached, extra int, trigger string) {
	if key == "" || c.CacheMinutes <= 0 {
		return
	}
	var hashes []string
	if c.AutoCache && canProactivelyRefresh(service, public) {
		hashes = collectAgingHashes(orderedHashes, states, time.Now(), time.Duration(c.CacheMinutes)*time.Minute, maxCached)
	}
	if model.CatalogCacheService(service) {
		hashes = append(hashes, collectUncheckedHashes(orderedHashes, states, extra)...)
	}
	if len(hashes) == 0 {
		return
	}
	s.launchBackgroundChecks(ctx, service, key, resource, hashes, c, public, trigger)
}

func (s *debridCache) launchBackgroundChecks(ctx context.Context, service, key, resource string, hashes []string, c model.AIOConfig, public bool, trigger string) {
	ttl := time.Duration(c.CacheMinutes) * time.Minute
	now := time.Now()
	scope := "shared"
	if !public {
		scope = "account:" + fingerprint(key)
	}
	s.mu.Lock()
	if !s.runningLocked() || s.maintenanceActiveLocked() {
		s.mu.Unlock()
		return
	}
	if s.refreshActive == nil {
		s.refreshActive = map[string]bool{}
	}
	if s.refreshCooldown == nil {
		s.refreshCooldown = map[string]time.Time{}
	}
	if len(s.refreshCooldown) > maxRefreshCooldownEntries {
		for k, until := range s.refreshCooldown {
			if !now.Before(until) {
				delete(s.refreshCooldown, k)
			}
		}
	}
	selected := make([]string, 0, len(hashes))
	refreshKeys := make([]string, 0, len(hashes))
	for _, hash := range hashes {
		rk := scope + ":" + service + ":" + hash
		if s.refreshActive[rk] || now.Before(s.refreshCooldown[rk]) {
			continue
		}
		selected = append(selected, hash)
		refreshKeys = append(refreshKeys, rk)
	}
	if len(selected) == 0 {
		s.mu.Unlock()
		return
	}
	identity := "refresh:" + scope + ":" + service + ":" + resource + ":" + fingerprint(strings.Join(selected, ","))
	if s.flights[identity] != nil || len(s.flights) >= 64 {
		s.mu.Unlock()
		return
	}
	for _, rk := range refreshKeys {
		s.refreshActive[rk] = true
	}
	// The check outlives its caller but keeps using that person's route.
	flightCtx, cancel := context.WithCancel(outbound.WithActor(s.ctx, outbound.ActorFrom(ctx)))
	f := &flight{done: make(chan struct{}), cancel: cancel, warm: true, backgroundSlot: accountCheckSlot}
	if public {
		f.backgroundSlot = publicCheckSlot(service)
	}
	s.flights[identity] = f
	release := s.detachLocked()
	s.mu.Unlock()

	// Clone into goroutine-local memory so caller map clearing cannot affect
	// this refresh, and drop the reference as soon as the check finishes.
	// Visitor credentials are never persisted to disk, logs or the database.
	keyCopy := strings.Clone(key)
	go func() {
		defer release()
		defer cancel()
		defer func() { keyCopy = "" }()
		defer func() {
			cooldownUntil := time.Now().Add(refreshCooldownDuration(ttl))
			// Checks that gave up their slot or never had one can start again.
			skipped := flightCtx.Err() != nil || errors.Is(f.err, model.ErrBusy)
			f.finish()
			s.mu.Lock()
			for _, rk := range refreshKeys {
				delete(s.refreshActive, rk)
				if !skipped && s.refreshCooldown != nil {
					s.refreshCooldown[rk] = cooldownUntil
				}
			}
			if s.flights[identity] == f {
				delete(s.flights, identity)
			}
			close(f.done)
			s.mu.Unlock()
		}()
		if public {
			timeout := defaultPublicRefreshWait
			if sec, err := s.DB.Runtime.RuntimeValue(flightCtx, "outgoing", "debrid_seconds"); err == nil && sec > 0 {
				timeout = min(maxPublicRefreshTimeout, max(minPublicRefreshTimeout, time.Duration(sec)*2*time.Second))
			}
			runCtx, stop := context.WithTimeout(flightCtx, timeout)
			defer stop()
			_, f.err = s.checkPublicServiceWithOptions(runCtx, service, keyCopy, resource, selected, time.Now().Add(-ttl/2), true, trigger)
			return
		}
		f.err = s.refreshAccountAvailability(flightCtx, service, keyCopy, resource, selected, c, trigger)
	}()
}

func (s *debridCache) refreshAccountAvailability(ctx context.Context, service, key, resource string, hashes []string, c model.AIOConfig, trigger string) (checkResult error) {
	if err := s.acquireCheckSlot(ctx, &s.slots, "cache_jobs", accountCheckSlot, true); err != nil {
		return err
	}
	defer s.slots.release()
	account := fingerprint(key)
	lockKey := "resource:" + service + ":" + account + ":" + resource
	release, locked, err := s.DB.AIOLock(ctx, lockKey)
	if err != nil || !locked {
		return err
	}
	defer release()
	generation, err := s.DB.Availability.AIOCacheGeneration(ctx)
	if err != nil {
		return err
	}
	ttl := time.Duration(c.CacheMinutes) * time.Minute
	now := time.Now()
	fresh := c.AvailabilityWindow(now)
	fresh.After = now.Add(-ttl / 2)
	alreadyFresh := map[string]bool{}
	if shared, err := s.DB.Availability.SharedAvailability(ctx, service, hashes, fresh); err != nil {
		return err
	} else {
		for _, item := range shared {
			alreadyFresh[item.Hash] = true
		}
	}
	if local, err := s.DB.Availability.AIOAvailability(ctx, service, account, hashes, fresh); err != nil {
		return err
	} else {
		for _, item := range local {
			alreadyFresh[item.Hash] = true
		}
	}
	todo := make([]string, 0, len(hashes))
	for _, hash := range hashes {
		if !alreadyFresh[hash] {
			todo = append(todo, hash)
		}
	}
	if len(todo) == 0 {
		s.touchAgingResource(ctx, service, account, resource, generation, now, ttl)
		return nil
	}
	history, err := s.beginOperation(ctx, "cache", service, trigger, resource, lockKey)
	if err != nil {
		return err
	}
	defer func() { history.finish(ctx, checkResult) }()
	ctx = debrid.WithRecorder(ctx, history)
	history.checkpoint(ctx, "availability")

	var checkErr error
	if service == "alldebrid" {
		checkErr = s.checkADResource(ctx, key, todo, generation, history)
	} else {
		for start := 0; start < len(todo); start += 100 {
			batch := todo[start:min(len(todo), start+100)]
			results, e := s.checkProviderAvailability(ctx, service, key, batch, false)
			saved := 0
			if len(results) > 0 {
				saveCtx, saveCancel := context.WithCancel(ctx)
				if ctx.Err() != nil {
					saveCancel()
					saveCtx, saveCancel = context.WithTimeout(context.WithoutCancel(ctx), time.Second)
				}
				currentGen, genErr := s.DB.Availability.AIOCacheGeneration(saveCtx)
				if genErr == nil && currentGen == generation {
					for i := range results {
						results[i].Generation = generation
					}
					if saveErr := s.DB.Availability.SaveAIOAvailabilityBatch(saveCtx, service, account, results); saveErr != nil {
						saveCancel()
						return saveErr
					}
					saved = len(results)
					history.run.Processed += int64(saved)
					for _, item := range results {
						if item.Cached {
							history.run.Results["cached"]++
						} else {
							history.run.Results["uncached"]++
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
	}
	if checkErr == nil {
		s.touchAgingResource(ctx, service, account, resource, generation, time.Now(), ttl)
	}
	s.observe(service, checkErr)
	s.updateServiceNotice(service, key, checkErr)
	return checkErr
}

func (s *debridCache) touchAgingResource(ctx context.Context, service, account, resource string, generation int64, now time.Time, ttl time.Duration) {
	v, found, err := s.DB.Availability.AIOResource(ctx, service, account, resource)
	if err != nil || !found || now.Before(v.CheckedAt) || now.Sub(v.CheckedAt) < ttl/2 {
		return
	}
	v.Generation = generation
	v.CheckedAt = now
	v.LastAttempt = now
	_ = s.DB.Availability.SaveAIOResource(ctx, v)
}
