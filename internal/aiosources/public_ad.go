package aiosources

import (
	"context"
	"errors"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
)

// Public checks belong to the visitor's request. Only provider-wide evidence
// may be saved; credentials, account inventory and cleanup jobs stay ephemeral.
func (s *debridCache) checkPublicAD(ctx context.Context, key string, hashes []string) ([]model.AIOAvailability, error) {
	if err := debrid.ValidCheckHashes(hashes); err != nil {
		return nil, err
	}
	items := []model.AIOAvailability{}
	var lastErr error
	for _, hash := range hashes {
		item, err := detachedProbe(ctx, s, fingerprint(key), hash, func(ctx context.Context) (model.AIOAvailability, error) {
			return s.publicADObservation(ctx, key, hash)
		})
		if !item.CheckedAt.IsZero() {
			debrid.EmitAvailability(ctx, item)
			items = append(items, item)
		}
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

func (s *debridCache) publicADObservation(ctx context.Context, key, hash string) (result model.AIOAvailability, checkErr error) {
	inventory, err := s.Providers.ADInventory(ctx, key)
	if err != nil {
		return result, err
	}
	result.Hash = hash
	var item debrid.ADMagnet
	if existing := debrid.ExistingAD(inventory, hash); existing != nil {
		item = *existing
		ready := *item.Status == debrid.ADReadyStatus
		item.Ready = &ready
	} else {
		// A bare hash never borrows a source's announce or download URL.
		item, err = s.addTemporaryMagnet(ctx, key, hash, hash)
		defer func() {
			if cleanupErr := s.cleanupCachedOnlyMagnet(ctx, key, hash, item, inventory, false); cleanupErr != nil && checkErr == nil {
				checkErr = &debrid.CleanupError{Cause: cleanupErr}
			}
		}()
		if err != nil {
			return result, err
		}
	}
	result.Cached = *item.Ready
	if result.Cached {
		result.Files, err = s.Providers.ADFiles(ctx, key, item.ID)
		if err != nil {
			return model.AIOAvailability{}, err
		}
		result.Shareable = createdADMagnet(hash, item, inventory) && len(result.Files) > 0
	}
	result.CheckedAt = time.Now()
	return result, nil
}

// An AllDebrid "not cached" answer only describes one account, so it is never
// shared nor saved. Remembering it spares the visitor's account a temporary
// magnet for every display of the same releases.
func (s *debridCache) rememberVisitorMiss(key string, item model.AIOAvailability) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recentVisitorMisses == nil {
		s.recentVisitorMisses = map[string]model.AIOAvailability{}
	}
	identity := fingerprint(key) + ":" + item.Hash
	if _, exists := s.recentVisitorMisses[identity]; !exists && len(s.recentVisitorMisses) >= 4096 {
		oldest := ""
		for saved, item := range s.recentVisitorMisses {
			if oldest == "" || item.CheckedAt.Before(s.recentVisitorMisses[oldest].CheckedAt) {
				oldest = saved
			}
		}
		delete(s.recentVisitorMisses, oldest)
	}
	s.recentVisitorMisses[identity] = item
}

func (s *debridCache) visitorMisses(ctx context.Context, key string, hashes []string) (recent []model.AIOAvailability, todo []string, err error) {
	c, err := s.DB.AIOConfig(ctx)
	if err != nil {
		return nil, nil, err
	}
	generation, err := s.DB.Availability.AIOCacheGeneration(ctx)
	if err != nil {
		return nil, nil, err
	}
	account := fingerprint(key)
	remembered := []model.AIOAvailability{}
	s.mu.Lock()
	for _, hash := range hashes {
		if item, known := s.recentVisitorMisses[account+":"+hash]; known && item.Generation == generation {
			remembered = append(remembered, item)
		}
	}
	s.mu.Unlock()
	usable, err := s.DB.Availability.UsableMisses(ctx, "alldebrid", remembered, c.AvailabilityWindow(time.Now()))
	if err != nil {
		return nil, nil, err
	}
	for _, item := range remembered {
		if usable[item.Hash] {
			recent = append(recent, item)
		}
	}
	for _, hash := range hashes {
		if !usable[hash] {
			todo = append(todo, hash)
		}
	}
	return recent, todo, nil
}
