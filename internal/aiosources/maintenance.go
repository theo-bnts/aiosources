package aiosources

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
)

// WakeCatalogSeed notifies the background catalog baseline/entity seeder that
// sharing policy changed and asynchronous backfill work may now be pending.
func (s *Service) WakeCatalogSeed() {
	if s == nil || s.catalogSeedWake == nil {
		return
	}
	select {
	case s.catalogSeedWake <- struct{}{}:
	default:
	}
}

func (s *Service) catalogSeeder() {
	failed := false
	drain := func() {
		for s.ctx.Err() == nil {
			release, ok := s.beginBackgroundTick()
			if !ok {
				return
			}
			more, err := s.DB.SeedCatalogTrackingBatch(s.ctx, 0)
			release()
			if err != nil && s.ctx.Err() == nil && !failed {
				slog.Warn("Catalog tracking could not be prepared")
			}
			failed = err != nil
			if err != nil || !more {
				return
			}
		}
	}
	drain()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.catalogSeedWake:
			drain()
		case <-ticker.C:
			drain()
		}
	}
}

func (s *Service) warmTrending() {
	initial := time.NewTimer(10 * time.Second)
	defer initial.Stop()
	select {
	case <-s.ctx.Done():
		return
	case <-initial.C:
	}
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	failed := false
	for {
		if release, ok := s.beginBackgroundTick(); ok {
			err := s.DB.RefreshStaleCatalogTrending(s.ctx)
			release()
			if err != nil && s.ctx.Err() == nil && !failed {
				slog.Warn("Trending titles could not be refreshed")
			}
			failed = err != nil
		}
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) maintenance() {
	timer := time.NewTicker(30 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-timer.C:
		}
		release, ok := s.beginBackgroundTick()
		if !ok {
			continue
		}
		c, err := s.DB.AIOConfig(s.ctx)
		if err != nil {
			release()
			continue
		}
		_ = s.DB.Operations.RecoverOperations(s.ctx)
		s.retryCleanup(s.ctx, c)
		release()
	}
}

// retryCleanup removes the temporary AllDebrid items that earlier checks could
// not delete.
func (s *Service) retryCleanup(ctx context.Context, c model.AIOConfig) {
	if c.AllDebridSecret == "" {
		return
	}
	if key, err := s.key(ctx, c.AllDebridSecret); err == nil {
		_ = s.Debrid.RecoverCleanup(ctx, key, false)
	}
}

func (s *serviceRuntime) observe(service string, err error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, debrid.ErrPending) || errors.Is(err, debrid.ErrNoMatchingFile) || errors.Is(err, model.ErrInvalid) || errors.Is(err, model.ErrConflict) {
		return
	}
	if debrid.IsItemError(err) {
		// These outcomes describe an individual transfer or cache entry.
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 5*time.Second)
	defer cancel()
	_ = s.DB.Availability.AIOIncident(ctx, service, err != nil)
}
