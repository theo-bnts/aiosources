package aiosource

import (
	"context"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

type availabilityObserverKey struct{}

type publicAvailabilityStreamKey struct{}

func withAvailabilityObserver(ctx context.Context, observer func(model.AIOAvailability)) context.Context {
	if observer == nil {
		return ctx
	}
	return context.WithValue(ctx, availabilityObserverKey{}, observer)
}

func emitObservedAvailability(ctx context.Context, item model.AIOAvailability) {
	if observer, ok := ctx.Value(availabilityObserverKey{}).(func(model.AIOAvailability)); ok && observer != nil {
		observer(item)
	}
}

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

func validProviderFiles(files []model.AIOFile) bool {
	if len(files) > 10000 {
		return false
	}
	paths := make(map[string]bool, len(files))
	for _, file := range files {
		if file.Path == "" || len(file.Path) > 4096 || strings.ContainsAny(file.Path, "\x00\r\n") || file.Size < 0 || paths[file.Path] {
			return false
		}
		paths[file.Path] = true
	}
	return true
}

func (s *Service) checkProviderAvailability(ctx context.Context, service, key string, hashes []string, public bool) ([]model.AIOAvailability, error) {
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
			ids, err = s.DB.AIOPreparations(ctx, service, fingerprint(key), hashes)
			if err != nil {
				return nil, err
			}
		}
		items := []model.AIOAvailability{}
		for _, hash := range hashes {
			id := ids[hash]
			if id == "" {
				continue
			}
			files, err := s.Providers.dbFiles(ctx, key, id)
			if err != nil {
				if stopProviderChecks(err) {
					return items, err
				}
				continue
			}
			item := model.AIOAvailability{Hash: hash, Cached: true, CheckedAt: time.Now(), Files: files}
			emitObservedAvailability(ctx, item)
			items = append(items, item)
		}
		return items, nil
	}
	if service == "debridlink" {
		items := []model.AIOAvailability{}
		for _, hash := range hashes {
			err := s.withHash(ctx, service+":"+fingerprint(key), hash, func() error {
				var observed []model.AIOAvailability
				var err error
				if public {
					observed, err = s.Providers.dlPublicCheck(ctx, key, hash)
				} else {
					observed, err = s.Providers.DLCheck(ctx, key, []string{hash})
				}
				for _, item := range observed {
					emitObservedAvailability(ctx, item)
				}
				items = append(items, observed...)
				return err
			})
			if err != nil {
				return items, err
			}
		}
		return items, nil
	}
	return s.Providers.Check(ctx, service, key, hashes)
}

func (p *ProviderHTTP) Check(ctx context.Context, service, key string, hashes []string) ([]model.AIOAvailability, error) {
	switch service {
	case "torbox":
		return p.TBCheck(ctx, key, hashes)
	case "premiumize":
		return p.PMCheck(ctx, key, hashes)
	case "realdebrid":
		return p.RDCheck(ctx, key, hashes)
	case "debridlink":
		return p.DLCheck(ctx, key, hashes)
	case "deepbrid":
		return []model.AIOAvailability{}, nil
	default:
		return nil, model.ErrInvalid
	}
}

func (s *Service) checkPublicService(ctx context.Context, service, key, resource string, hashes []string) (observed []model.AIOAvailability, checkErr error) {
	return s.checkPublicServiceSince(ctx, service, key, resource, hashes, time.Time{})
}

func (s *Service) checkPublicServiceSince(ctx context.Context, service, key, resource string, hashes []string, freshAfter time.Time) (observed []model.AIOAvailability, checkErr error) {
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
	if err := s.acquireCapacity(ctx, gate, "public_checks", true); err != nil {
		return nil, err
	}
	defer gate.release()
	lock := "public-cache:" + service + ":" + resource
	if service == "realdebrid" {
		lock += ":" + fingerprint(key)
	}
	var release func()
	for {
		var locked bool
		var err error
		release, locked, err = s.DB.AIOLock(ctx, lock)
		if err != nil {
			return nil, err
		}
		if locked {
			break
		}
		if err := sleepContext(ctx, 50*time.Millisecond); err != nil {
			return nil, err
		}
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
	previous, err := s.DB.SharedAvailability(ctx, service, hashes, after)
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
	h, err := s.beginOperation(ctx, "cache", service, "playback", resource, lock)
	if err != nil {
		return nil, err
	}
	defer func() { h.finish(ctx, checkErr) }()
	ctx = withProviderHistory(ctx, h)
	h.checkpoint(ctx, "availability")
	generation, err := s.DB.AIOCacheGeneration(ctx)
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
			batchCtx = withAvailabilityObserver(ctx, func(item model.AIOAvailability) {
				if reset || streamErr != nil || handled[item.Hash] {
					return
				}
				save, cancel := context.WithCancel(ctx)
				if ctx.Err() != nil {
					cancel()
					save, cancel = context.WithTimeout(context.WithoutCancel(ctx), time.Second)
				}
				defer cancel()
				current, err := s.DB.AIOCacheGeneration(save)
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
					if err := s.DB.SaveSharedAvailability(save, service, item); err != nil {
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
		current, err := s.DB.AIOCacheGeneration(save)
		if err != nil {
			cancel()
			return observed, err
		}
		if current != generation {
			cancel()
			return nil, e
		}
		for _, item := range remaining {
			item.Generation = generation
			// Inventory observations are scoped to this request/account. No
			// visitor fingerprint, object ID or credential is written to cache.
			if item.Shareable {
				if err := s.DB.SaveSharedAvailability(save, service, item); err != nil {
					cancel()
					return observed, err
				}
			}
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
			s.updateServiceNotice(service, key, e)
			h.run.Errors++
			return observed, e
		}
		h.checkpoint(ctx, "availability")
	}
	s.clearServiceNotice(service, key)
	return observed, nil
}
