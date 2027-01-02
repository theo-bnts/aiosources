package aiosources

import (
	"context"
	"errors"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
)

type publicAvailabilityStreamKey struct{}

func withPublicAvailabilityStream(ctx context.Context, emit func(model.AIOAvailability)) context.Context {
	if emit == nil {
		return ctx
	}
	return context.WithValue(ctx, publicAvailabilityStreamKey{}, emit)
}

func publicAvailabilityStream(ctx context.Context) func(model.AIOAvailability) {
	emit, _ := ctx.Value(publicAvailabilityStreamKey{}).(func(model.AIOAvailability))
	return emit
}

func (s *debridCache) checkProviderAvailability(ctx context.Context, service, key string, hashes []string, public bool) ([]model.AIOAvailability, error) {
	if service == "alldebrid" && public {
		return s.checkPublicAD(ctx, key, hashes)
	}
	if service == "deepbrid" {
		ids := map[string]string{}
		if public {
			for _, hash := range hashes {
				if item := s.visitorPreparation(service, key, hash); item.ID != "" {
					ids[hash] = item.ID
				}
			}
		} else {
			var err error
			ids, err = s.DB.Availability.AIOPreparations(ctx, service, fingerprint(key), hashes)
			if err != nil {
				return nil, err
			}
		}
		items := []model.AIOAvailability{}
		var lastErr error
		for _, hash := range hashes {
			id := ids[hash]
			if id == "" {
				continue
			}
			known, err := s.preparedFiles(ctx, key, hash, public)
			if err != nil {
				return items, err
			}
			files, err := s.Providers.DBFiles(ctx, key, id, known)
			if err != nil {
				if ctx.Err() != nil {
					if len(items) > 0 || errors.Is(ctx.Err(), context.Canceled) {
						return items, ctx.Err()
					}
					return items, err
				}
				if debrid.StopChecks(err) {
					return items, err
				}
				// A transfer in progress, failed or refused is an answer, not a failure.
				if code := debrid.FailureCode(err); !errors.Is(err, debrid.ErrPending) && code != "transfer_failed" && code != "invalid_torrent" {
					lastErr = err
				}
				continue
			}
			item := model.AIOAvailability{Hash: hash, Cached: true, CheckedAt: time.Now(), Files: files}
			debrid.EmitAvailability(ctx, item)
			items = append(items, item)
		}
		if len(items) == 0 && lastErr != nil {
			return items, lastErr
		}
		return items, nil
	}
	if service == "debridlink" {
		// One inventory per batch: reading a large account before every hash
		// would exhaust the service's request rate.
		prior, err := s.Providers.DLInventory(ctx, key)
		if err != nil {
			return nil, err
		}
		items := []model.AIOAvailability{}
		var lastErr error
		for _, hash := range hashes {
			observed, err := detachedProbe(ctx, s, service+":"+fingerprint(key), hash, func(ctx context.Context) ([]model.AIOAvailability, error) {
				// Playback may have prepared this item since the inventory.
				prepared, err := s.preparationID(ctx, service, key, hash, public)
				if err != nil {
					return nil, err
				}
				return s.Providers.DLCheck(ctx, key, hash, func(id string) bool { return prior[id] || id == prepared })
			})
			for _, item := range observed {
				debrid.EmitAvailability(ctx, item)
			}
			items = append(items, observed...)
			if err != nil {
				if ctx.Err() != nil {
					if len(items) > 0 || errors.Is(ctx.Err(), context.Canceled) {
						return items, ctx.Err()
					}
					return items, err
				}
				if debrid.StopChecks(err) {
					return items, err
				}
				lastErr = err
				continue
			}
		}
		if len(items) == 0 && lastErr != nil {
			return items, lastErr
		}
		return items, nil
	}
	return s.Providers.Check(ctx, service, key, hashes)
}

const accountCheckSlot = "account"

func publicCheckSlot(service string) string { return "public:" + service }

func (s *debridCache) preemptBackgroundChecks(slot string) {
	var cancels []context.CancelFunc
	s.mu.Lock()
	for _, f := range s.flights {
		if f.backgroundSlot == slot && f.cancel != nil {
			cancels = append(cancels, f.cancel)
		}
	}
	s.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// acquireCheckSlot gives a request the slot of background checks when none is
// free. Those never wait for one: the next request schedules them again.
func (s *debridCache) acquireCheckSlot(ctx context.Context, gate *capacityGate, key, slot string, background bool) error {
	err := s.acquireCapacity(ctx, gate, key, false)
	if background || !errors.Is(err, model.ErrBusy) {
		return err
	}
	s.preemptBackgroundChecks(slot)
	return s.acquireCapacity(ctx, gate, key, true)
}

func (s *debridCache) checkPublicService(ctx context.Context, service, key, resource string, hashes []string, trigger string) ([]model.AIOAvailability, error) {
	return s.checkPublicServiceWithOptions(ctx, service, key, resource, hashes, time.Time{}, false, trigger)
}

func (s *debridCache) checkPublicServiceWithOptions(ctx context.Context, service, key, resource string, hashes []string, freshAfter time.Time, background bool, trigger string) ([]model.AIOAvailability, error) {
	if service != "alldebrid" {
		return s.runPublicCheck(ctx, service, key, resource, hashes, freshAfter, background, trigger)
	}
	recent, todo, err := s.visitorMisses(ctx, key, hashes)
	if err != nil {
		return nil, err
	}
	if emit := publicAvailabilityStream(ctx); emit != nil {
		for _, item := range recent {
			emit(item)
		}
	}
	if len(todo) == 0 {
		return recent, nil
	}
	observed, err := s.runPublicCheck(ctx, service, key, resource, todo, freshAfter, background, trigger)
	for _, item := range observed {
		if !item.Cached {
			s.rememberVisitorMiss(key, item)
		}
	}
	return append(recent, observed...), err
}

func (s *debridCache) runPublicCheck(ctx context.Context, service, key, resource string, hashes []string, freshAfter time.Time, background bool, trigger string) (observed []model.AIOAvailability, checkErr error) {
	if !model.IsDebridService(service) {
		return nil, model.ErrInvalid
	}
	s.mu.Lock()
	if s.publicProbes == nil {
		s.publicProbes = map[string]*capacityGate{}
	}
	gate := s.publicProbes[service]
	if gate == nil {
		gate = &capacityGate{}
		s.publicProbes[service] = gate
	}
	s.mu.Unlock()
	if err := s.acquireCheckSlot(ctx, gate, "public_checks", publicCheckSlot(service), background); err != nil {
		return nil, err
	}
	defer gate.release()
	lock := "public-cache:" + service + ":" + resource
	if service == "realdebrid" {
		lock += ":" + fingerprint(key)
	}
	release, err := s.waitLock(ctx, lock)
	if err != nil {
		return nil, err
	}
	defer release()
	c, err := s.DB.AIOConfig(ctx)
	if err != nil {
		return nil, err
	}
	after := freshAfter
	if after.IsZero() {
		after = time.Now().Add(-time.Duration(c.CacheMinutes) * time.Minute)
	}
	previous, err := s.DB.Availability.SharedAvailability(ctx, service, hashes, after)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, item := range previous {
		known[item.Hash] = true
	}
	todo := []string{}
	for _, hash := range hashes {
		if !known[hash] {
			todo = append(todo, hash)
		}
	}
	if len(todo) == 0 {
		return nil, nil
	}
	h, err := s.beginOperation(ctx, "cache", service, trigger, resource, lock)
	if err != nil {
		return nil, err
	}
	defer func() { h.finish(ctx, checkErr) }()
	ctx = debrid.WithRecorder(ctx, h)
	h.checkpoint(ctx, "availability")
	generation, err := s.DB.Availability.AIOCacheGeneration(ctx)
	if err != nil {
		return nil, err
	}
	streamEmit := publicAvailabilityStream(ctx)
	for start := 0; start < len(todo); start += 100 {
		handled := map[string]bool{}
		var streamErr error
		reset := false
		batchCtx := ctx
		if streamEmit != nil {
			batchCtx = debrid.WithAvailabilityObserver(ctx, func(item model.AIOAvailability) {
				if reset || streamErr != nil || handled[item.Hash] {
					return
				}
				save, cancel := context.WithCancel(ctx)
				if ctx.Err() != nil {
					cancel()
					save, cancel = context.WithTimeout(context.WithoutCancel(ctx), time.Second)
				}
				defer cancel()
				current, err := s.DB.Availability.AIOCacheGeneration(save)
				if err != nil {
					streamErr = err
					return
				}
				if current != generation {
					reset = true
					return
				}
				item.Generation = generation
				if item.Shareable {
					if err := s.DB.Availability.SaveSharedAvailability(save, service, item); err != nil {
						streamErr = err
						return
					}
				}
				handled[item.Hash] = true
				observed = append(observed, item)
				h.run.Processed++
				if item.Cached {
					h.run.Results["cached"]++
				} else {
					h.run.Results["uncached"]++
				}
				streamEmit(item)
			})
		}
		items, e := s.checkProviderAvailability(batchCtx, service, key, todo[start:min(len(todo), start+100)], true)
		if reset {
			return nil, e
		}
		if streamErr != nil {
			return observed, streamErr
		}
		// A provider can return verified items before a later file-list request
		// times out. Preserve that evidence without extending provider calls or
		// retaining any visitor account data. Cache resets still fence it out.
		remaining := items
		if len(handled) > 0 {
			remaining = make([]model.AIOAvailability, 0, len(items))
			for _, item := range items {
				if !handled[item.Hash] {
					remaining = append(remaining, item)
				}
			}
		}
		save, cancel := context.WithCancel(ctx)
		if ctx.Err() != nil {
			cancel()
			save, cancel = context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		}
		current, err := s.DB.Availability.AIOCacheGeneration(save)
		if err != nil {
			cancel()
			return observed, err
		}
		if current != generation {
			cancel()
			return nil, e
		}
		shareable := make([]model.AIOAvailability, 0, len(remaining))
		for i := range remaining {
			remaining[i].Generation = generation
			// Inventory observations are scoped to this request/account. No
			// visitor fingerprint, object ID or credential is written to cache.
			if remaining[i].Shareable {
				shareable = append(shareable, remaining[i])
			}
		}
		if len(shareable) > 0 {
			if err := s.DB.Availability.SaveSharedAvailabilityBatch(save, service, shareable); err != nil {
				cancel()
				return observed, err
			}
		}
		for _, item := range remaining {
			observed = append(observed, item)
			h.run.Processed++
			if item.Cached {
				h.run.Results["cached"]++
			} else {
				h.run.Results["uncached"]++
			}
			if streamEmit != nil {
				streamEmit(item)
			}
		}
		cancel()
		if e != nil {
			if ctx.Err() != nil && (len(observed) > 0 || errors.Is(ctx.Err(), context.Canceled)) {
				if len(observed) > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
					s.clearServiceNotice(service, key)
				}
				e = ctx.Err()
			}
			s.updateServiceNotice(service, key, e)
			h.run.Errors++
			return observed, e
		}
		h.checkpoint(ctx, "availability")
	}
	s.clearServiceNotice(service, key)
	return observed, nil
}
