package aiosources

import (
	"context"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
)

func createdADMagnet(hash string, item debrid.ADMagnet, inventory []debrid.ADMagnet) bool {
	if item.ID <= 0 || !strings.EqualFold(item.Hash, hash) {
		return false
	}
	for _, prior := range inventory {
		if prior.ID == item.ID {
			return false
		}
	}
	return true
}

func (s *debridCache) cleanupCachedOnlyMagnet(ctx context.Context, key, hash string, item debrid.ADMagnet, inventory []debrid.ADMagnet, administrator bool) error {
	if !createdADMagnet(hash, item, inventory) {
		return nil
	}
	// Even an incomplete readiness response can return a confirmed new ID.
	// The administrator's configured account can recover cleanup after restart.
	// Visitor jobs stay ephemeral because their credentials are never retained.
	cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	if administrator {
		if err := s.DB.Availability.AddAIOCleanup(cleanup, model.AIOCleanup{Account: fingerprint(key), Hash: hash, ID: item.ID}); err == nil {
			if err = s.cleanupHash(cleanup, key, hash, false); err != nil {
				s.recordPlaybackFailure("alldebrid", &debrid.PlaybackError{Stage: "cleanup", Cause: err})
			}
			return err
		}
		// If ownership could not be saved, still compensate directly while its
		// identity is confirmed, as for an ephemeral visitor request.
	}
	if err := s.Providers.ADDelete(cleanup, key, item.ID); err != nil {
		s.recordPlaybackFailure("alldebrid", &debrid.PlaybackError{Stage: "cleanup", Cause: err})
		return err
	}
	return nil
}
