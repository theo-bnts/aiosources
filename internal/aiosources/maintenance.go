package aiosources

import (
	"context"
	"errors"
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
	drain := func() {
		for s.ctx.Err() == nil {
			release, ok := s.beginBackgroundTick()
			if !ok {
				return
			}
			more, err := s.DB.SeedCatalogTrackingBatch(s.ctx, 0)
			release()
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
	if release, ok := s.beginBackgroundTick(); ok {
		_ = s.DB.RefreshStaleCatalogTrending(s.ctx)
		release()
	}
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		}
		if release, ok := s.beginBackgroundTick(); ok {
			_ = s.DB.RefreshStaleCatalogTrending(s.ctx)
			release()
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
		s.maintainDebrid(s.ctx, c)
		release()
	}
}

func (s *Service) maintainDebrid(ctx context.Context, c model.AIOConfig) {
	if c.AllDebridSecret != "" {
		key, e := s.key(ctx, c.AllDebridSecret)
		if e == nil {
			_ = s.Debrid.RecoverCleanup(ctx, key, false)
		}
	}
	if !c.AutoCache {
		return
	}
	for service, name := range c.DebridSecrets() {
		if name == "" || service == "deepbrid" {
			continue
		}
		key, e := s.key(ctx, name)
		if e != nil {
			continue
		}
		resources, e := s.DB.AIOResources(ctx, service, fingerprint(key), time.Now().Add(-time.Duration(c.CacheMinutes)*time.Minute))
		if e != nil {
			continue
		}
		for _, r := range resources {
			warm := freshResource(r, r.Hashes, time.Now(), time.Duration(c.CacheMinutes)*time.Minute)
			_, _ = s.Debrid.cacheFlightTriggered(service, key, r.Key, r.Hashes, c, "automatic", warm)
		}
	}
}

func (s *serviceRuntime) observe(service string, err error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, debrid.ErrNoMatchingFile) || errors.Is(err, model.ErrInvalid) || errors.Is(err, model.ErrConflict) {
		return
	}
	switch debrid.FailureCode(err) {
	case "not_found", "not_cached", "invalid_torrent", "file_too_large", "transfer_failed":
		// These outcomes describe an individual transfer or cache entry.
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 5*time.Second)
	defer cancel()
	_ = s.DB.Availability.AIOIncident(ctx, service, err != nil)
}
