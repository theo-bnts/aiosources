package aiosources

import (
	"context"
	"errors"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

// Some services expose string IDs or omit the hash on subsequent responses.
// Seal the binding instead of trusting caller-supplied provider object IDs.
// Tickets contain no API key, announce URL or download URL.
type providerPreparation struct {
	Service string `json:"service"`
	Account string `json:"account"`
	Hash    string `json:"hash"`
	ID      string `json:"id"`
	Expires int64  `json:"expires"`
}

type visitorPreparation struct {
	ID         string
	Expires    time.Time
	Files      []model.AIOFile
	Generation int64
}

// Bounded, short-lived deduplication has no keys or announce URLs. Nothing in
// this map is written to PostgreSQL or restored after a process restart.
func (s *debridCache) visitorPreparation(service, key, hash string) visitorPreparation {
	s.mu.Lock()
	defer s.mu.Unlock()
	identity := service + ":" + fingerprint(key) + ":" + hash
	item := s.visitorPreparations[identity]
	if time.Now().After(item.Expires) {
		delete(s.visitorPreparations, identity)
		return visitorPreparation{}
	}
	return item
}

// preparationID returns the account item that playback already prepared.
func (s *debridCache) preparationID(ctx context.Context, service, key, hash string, public bool) (string, error) {
	if public {
		return s.visitorPreparation(service, key, hash).ID, nil
	}
	return s.DB.Availability.AIOPreparation(ctx, service, fingerprint(key), hash)
}

// preparedFiles returns the files last listed for a Deepbrid item, the only
// service whose file names cost one request each.
func (s *debridCache) preparedFiles(ctx context.Context, key, hash string, public bool) ([]model.AIOFile, error) {
	if public {
		return s.visitorPreparation("deepbrid", key, hash).Files, nil
	}
	saved, err := s.DB.Availability.AIOAvailability(ctx, "deepbrid", fingerprint(key), []string{hash}, model.AvailabilityWindow{})
	if err != nil || len(saved) == 0 {
		return nil, err
	}
	return saved[0].Files, nil
}

func (s *debridCache) rememberVisitorPreparation(service, key, hash, id string, files []model.AIOFile, generation int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.visitorPreparations == nil {
		s.visitorPreparations = map[string]visitorPreparation{}
	}
	identity := service + ":" + fingerprint(key) + ":" + hash
	for saved, item := range s.visitorPreparations {
		if time.Now().After(item.Expires) {
			delete(s.visitorPreparations, saved)
		}
	}
	if _, exists := s.visitorPreparations[identity]; !exists && len(s.visitorPreparations) >= 512 {
		oldest := ""
		for saved, item := range s.visitorPreparations {
			if oldest == "" || item.Expires.Before(s.visitorPreparations[oldest].Expires) {
				oldest = saved
			}
		}
		delete(s.visitorPreparations, oldest)
	}
	safe := append([]model.AIOFile{}, files...)
	bytes := 0
	for _, file := range safe {
		bytes += len(file.Path) + 32
	}
	if len(safe) > 128 || bytes > 64<<10 {
		safe = nil
	}
	for i := range safe {
		safe[i].Link = ""
		safe[i].ID = 0
	}
	s.visitorPreparations[identity] = visitorPreparation{ID: id, Expires: time.Now().Add(30 * time.Minute), Files: safe, Generation: generation}
}

func (s *playbackService) sealPreparation(service, key, hash, id string) (string, error) {
	if !model.IsDebridService(service) || !debrid.ObjectID.MatchString(id) || !model.ValidInfoHash(hash) {
		return "", model.ErrInvalid
	}
	return s.sealVaultJSON("provider-preparation-v1", providerPreparation{service, fingerprint(key), hash, id, time.Now().Add(7 * 24 * time.Hour).Unix()})
}

func (s *playbackService) openPreparation(service, key, hash, token string) (string, error) {
	if len(token) < 32 || len(token) > 1024 {
		return "", model.ErrInvalid
	}
	var saved providerPreparation
	if err := s.openVaultJSON("provider-preparation-v1", token, &saved); err != nil {
		return "", model.ErrInvalid
	}
	if saved.Service != service || saved.Account != fingerprint(key) || saved.Hash != hash || !debrid.ObjectID.MatchString(saved.ID) || saved.Expires <= time.Now().Unix() {
		return "", model.ErrConflict
	}
	return saved.ID, nil
}

func (s *playbackService) prepareProvider(ctx context.Context, service, key string, rec model.AIORecord, magnet string, r release.Resource, cachedOnly bool, policy playbackPolicy, generation int64, public bool) (link string, prepareErr error) {
	err := s.cache.withHash(ctx, service+":"+fingerprint(key), rec.Hash, func() error {
		link, prepareErr = s.prepareProviderOwned(ctx, service, key, rec, magnet, r, cachedOnly, policy, generation, public)
		return prepareErr
	})
	return link, err
}

func (s *playbackService) prepareProviderOwned(ctx context.Context, service, key string, rec model.AIORecord, magnet string, r release.Resource, cachedOnly bool, policy playbackPolicy, generation int64, public bool) (string, error) {
	started := time.Now()
	var id string
	var err error
	if policy.PreparationID != "" {
		id, err = s.openPreparation(service, key, rec.Hash, policy.PreparationID)
	} else {
		id, err = s.cache.preparationID(ctx, service, key, rec.Hash, public)
	}
	if err != nil {
		return "", err
	}
	saveID := func(id string) error {
		if policy.PreparedID != nil {
			token, err := s.sealPreparation(service, key, rec.Hash, id)
			if err != nil {
				return err
			}
			*policy.PreparedID = token
		}
		if public {
			s.cache.rememberVisitorPreparation(service, key, rec.Hash, id, nil, 0)
			return nil
		}
		return s.DB.Availability.SaveAIOPreparation(ctx, service, fingerprint(key), rec.Hash, id)
	}
	var known []model.AIOFile
	if id != "" {
		if service == "deepbrid" {
			known, err = s.cache.preparedFiles(ctx, key, rec.Hash, public)
			if err != nil {
				return "", err
			}
		}
		if err := saveID(id); err != nil {
			return "", err
		}
	}
	result, err := s.Providers.Prepare(ctx, service, key, rec.Hash, magnet, r, cachedOnly, id, known, saveID)
	if errors.Is(err, debrid.ErrUnsupportedPreparation) {
		return "", model.ErrInvalid
	}
	if err == nil {
		if len(result.ArchiveEntries) > 0 && policy.Archive != nil {
			*policy.Archive = debrid.Archive{
				Entries:   result.ArchiveEntries,
				FileCount: len(result.ArchiveEntries),
				TotalSize: result.ArchiveSize,
			}
		}
		availability := model.AIOAvailability{Hash: rec.Hash, Cached: true, CheckedAt: time.Now(), Files: result.Files, Generation: generation, Shareable: service == "premiumize" || service == "debridlink"}
		if !public {
			_ = s.DB.Availability.SaveAIOAvailability(ctx, service, fingerprint(key), availability)
		} else {
			if availability.Shareable {
				_ = s.DB.Availability.SaveSharedAvailability(ctx, service, availability)
			}
			if item := s.cache.visitorPreparation(service, key, rec.Hash); item.ID != "" {
				s.cache.rememberVisitorPreparation(service, key, rec.Hash, item.ID, availability.Files, generation)
			}
		}
	} else if code := debrid.FailureCode(err); code == "not_found" || code == "not_cached" && (service == "realdebrid" || service == "deepbrid") {
		if public && id != "" {
			s.mu.Lock()
			identity := service + ":" + fingerprint(key) + ":" + rec.Hash
			if current := s.cache.visitorPreparations[identity]; current.ID == id {
				delete(s.cache.visitorPreparations, identity)
			}
			s.mu.Unlock()
		} else if !public {
			if id != "" {
				_ = s.DB.Availability.ForgetAIOPreparation(ctx, service, fingerprint(key), rec.Hash, id)
			}
			if service == "realdebrid" || service == "deepbrid" {
				// A deleted account item does not disprove provider-wide cache
				// availability. Only invalidate this account's older evidence.
				_ = s.DB.Availability.ForgetAIOAvailability(ctx, service, fingerprint(key), rec.Hash, started)
			}
		}
	}
	return result.URL, err
}
