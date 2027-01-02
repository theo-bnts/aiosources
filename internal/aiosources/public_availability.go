package aiosources

import (
	"context"
	"sort"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/stremio"
)

func (s *debridCache) publicAvailability(ctx context.Context, c model.AIOConfig, resource string, hashes []string, visitor *PublicInstallation) (map[string]map[string]model.AIOAvailability, error) {
	out, _, err := s.publicAvailabilityWithErrors(ctx, c, resource, hashes, visitor, 0)
	return out, err
}

func (s *debridCache) publicAvailabilityWithErrors(ctx context.Context, c model.AIOConfig, resource string, hashes []string, visitor *PublicInstallation, extra int) (map[string]map[string]model.AIOAvailability, map[string]string, error) {
	hashes = append([]string{}, hashes...)
	sort.Strings(hashes)
	hashes = uniqueStrings(hashes)
	out := map[string]map[string]model.AIOAvailability{}
	serviceErrors := map[string]string{}
	type checkResult struct {
		service  string
		states   map[string]model.AIOAvailability
		probeErr error
		err      error
	}
	results := make(chan checkResult, len(PublicProviders))
	checks := 0
	for _, provider := range PublicProviders {
		key, enabled := visitor.Services[provider.ID]
		if !enabled {
			continue
		}
		checks++
		go func(service, key string) {
			states, probeErr, err := s.publicServiceAvailabilityWithError(ctx, c, resource, hashes, service, key, extra, visitor.origin("playback"))
			results <- checkResult{service, states, probeErr, err}
		}(provider.ID, key)
	}
	// Join request-scoped checks before the caller clears the visitor keys. A slow
	// or unavailable provider never consumes the other provider's response budget.
	var checkErr error
	for range checks {
		result := <-results
		out[result.service] = result.states
		if result.err != nil {
			checkErr = result.err
			continue
		}
		if code := stremio.ServiceErrorCode(result.probeErr); code != "" {
			serviceErrors[result.service] = code
		} else if key := visitor.Services[result.service]; key != "" {
			if code := s.serviceNotice(result.service, key); code != "" {
				serviceErrors[result.service] = code
			}
		}
	}
	return out, serviceErrors, checkErr
}

func (s *debridCache) publicServiceAvailability(ctx context.Context, c model.AIOConfig, resource string, hashes []string, service, key, trigger string) (map[string]model.AIOAvailability, error) {
	states, _, err := s.publicServiceAvailabilityWithError(ctx, c, resource, hashes, service, key, 0, trigger)
	return states, err
}

func (s *debridCache) publicServiceAvailabilityWithError(ctx context.Context, c model.AIOConfig, resource string, hashes []string, service, key string, extra int, trigger string) (map[string]model.AIOAvailability, error, error) {
	states := map[string]model.AIOAvailability{}
	items, err := s.DB.Availability.SharedAvailability(ctx, service, hashes, time.Now().Add(-time.Duration(c.CacheMinutes)*time.Minute))
	if err != nil {
		return nil, nil, err
	}
	for _, a := range items {
		states[a.Hash] = a
	}
	missing := []string{}
	for _, hash := range hashes {
		if _, ok := states[hash]; !ok {
			missing = append(missing, hash)
		}
	}
	if len(missing) == 0 {
		s.scheduleBackgroundChecks(ctx, service, key, resource, hashes, states, c, true, 0, 0, trigger)
		return states, nil, nil
	}
	var probeErr error
	if service == "deepbrid" {
		generation, e := s.DB.Availability.AIOCacheGeneration(ctx)
		if e != nil {
			return nil, nil, e
		}
		pending := []string{}
		for _, hash := range missing {
			item := s.visitorPreparation(service, key, hash)
			if len(item.Files) > 0 && item.Generation == generation {
				states[hash] = model.AIOAvailability{Hash: hash, Cached: true, CheckedAt: time.Now(), Files: item.Files}
			} else if item.ID != "" {
				pending = append(pending, hash)
			}
		}
		if len(pending) > 0 {
			check, cancel := responseWorkContext(ctx, time.Duration(c.ResponseSeconds)*time.Second)
			var observed []model.AIOAvailability
			observed, probeErr = s.checkPublicService(check, service, key, resource, pending, trigger)
			cancel()
			for _, item := range observed {
				states[item.Hash] = item
			}
		}

	} else {
		check, cancel := responseWorkContext(ctx, time.Duration(c.ResponseSeconds)*time.Second)
		var observed []model.AIOAvailability
		observed, probeErr = s.checkPublicService(check, service, key, resource, missing, trigger)
		cancel()
		for _, item := range observed {
			states[item.Hash] = item
		}
	}
	items, err = s.DB.Availability.SharedAvailability(ctx, service, hashes, time.Now().Add(-time.Duration(c.CacheMinutes)*time.Minute))
	if err != nil {
		return nil, nil, err
	}
	for _, a := range items {
		states[a.Hash] = a
	}
	// Running out of time after some answers is not reported as an error.
	if stremio.ServiceErrorCode(probeErr) != "" {
		extra = 0
	}
	s.scheduleBackgroundChecks(ctx, service, key, resource, hashes, states, c, true, 0, extra, trigger)
	return states, probeErr, nil
}
