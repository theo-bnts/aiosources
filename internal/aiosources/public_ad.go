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
		var item model.AIOAvailability
		err := s.withHash(ctx, fingerprint(key), hash, func() error {
			var err error
			item, err = s.publicADObservation(ctx, key, hash)
			return err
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
		item, err = s.Providers.ADAdd(ctx, key, hash, hash)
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
