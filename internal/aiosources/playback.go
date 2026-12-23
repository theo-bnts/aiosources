package aiosources

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/release"
	"github.com/theo-bnts/aiosources/internal/store"
)

type playbackService struct {
	*serviceRuntime
	cache  *debridCache
	access *installations
}

func (s *playbackService) Playback(ctx context.Context, service, provider, sourceID, mediaType, id string) (string, error) {
	return s.playback(ctx, service, provider, sourceID, mediaType, id, nil)
}

func (s *playbackService) PlaybackWithPreferences(ctx context.Context, service, provider, sourceID, mediaType, id string, p model.StreamPreferences) (string, error) {
	if !model.ValidPlaybackPreferences(p) || !AllowsInstallation(p, provider, service, mediaType) {
		return "", model.ErrInvalid
	}
	return s.playbackWithPolicy(ctx, service, provider, sourceID, mediaType, id, nil, playbackPolicy{CachedOnly: p.CachedOnly, Preferences: &p})
}

func (s *playbackService) PublicPlayback(ctx context.Context, service, provider, sourceID, mediaType, id string, visitor *PublicInstallation) (string, error) {
	if visitor == nil || !validPublicKeys(visitor.Services) || visitor.Services[service] == "" {
		return "", outbound.ErrAuth
	}
	if !AllowsInstallation(visitor.Preferences, provider, service, mediaType) {
		return "", model.ErrInvalid
	}
	return s.playbackWithPolicy(ctx, service, provider, sourceID, mediaType, id, visitor, playbackPolicy{CachedOnly: visitor.Preferences.CachedOnly, Preferences: &visitor.Preferences})
}

func (s *playbackService) playback(ctx context.Context, service, provider, sourceID, mediaType, id string, visitor *PublicInstallation) (string, error) {
	return s.playbackWithPolicy(ctx, service, provider, sourceID, mediaType, id, visitor, playbackPolicy{})
}

type playbackPolicy struct {
	RawOccurrence string
	SelectionFile string
	AllFiles      bool
	Account       string
	CachedOnly    bool
	Preferences   *model.StreamPreferences
	Fingerprint   string
	PreparationID string
	PreparedID    *string
	Archive       *debrid.Archive
}

func (s *playbackService) playbackWithPolicy(ctx context.Context, service, provider, sourceID, mediaType, id string, visitor *PublicInstallation, policy playbackPolicy) (string, error) {
	if !model.IsDebridService(service) {
		return "", model.ErrInvalid
	}
	r, err := release.ParseID(id, mediaType)
	if mediaType == "torrent" && policy.RawOccurrence == id && store.ValidOccurrenceID(id) {
		r, err = release.Resource{Type: "torrent", Kind: "torrent", ID: id}, nil
	}
	r.File = policy.SelectionFile
	r.AllFiles = policy.AllFiles
	if err != nil {
		return "", model.ErrInvalid
	}
	lifetime, running := s.runningContext()
	if !running {
		return "", model.ErrConflict
	}
	// Stremio handlers already set the connection deadline. The default here
	// bounds browser download preparation when the caller has no deadline.
	budget := time.Minute
	if deadline, ok := ctx.Deadline(); ok {
		budget = time.Until(deadline)
	}
	life, cancel := responseWorkContext(ctx, budget)
	defer cancel()
	stop := context.AfterFunc(lifetime, cancel)
	defer stop()
	rec, err := s.DB.Catalog.AIOTorrent(life, provider, sourceID)
	if err != nil {
		return "", err
	}
	if policy.Fingerprint != "" && rec.Fingerprint != policy.Fingerprint {
		return "", model.ErrConflict
	}
	if !model.ValidInfoHash(rec.Hash) || !release.MatchesEpisode(rec, release.Parse(rec.Title), r) {
		return "", model.ErrInvalid
	}
	if policy.Preferences != nil && !AllowsLanguage(rec, *policy.Preferences) {
		return "", model.ErrInvalid
	}
	// Token holders can only play a torrent still published for this resource.
	allowed := false
	if directCatalogResource(r) {
		row, e := s.DB.Catalog.CatalogTorrent(life, r.ID)
		if e != nil {
			return "", e
		}
		allowed = row.Provider == provider && row.SourceID == sourceID && row.Fingerprint == rec.Fingerprint
	} else {
		var e error
		allowed, e = s.DB.Catalog.AIOTorrentMatchesResource(life, provider, sourceID, r.Kind, r.ID, mediaType)
		if e != nil {
			return "", e
		}
	}
	if !allowed {
		return "", model.ErrNotFound
	}
	c, err := s.DB.AIOConfigCached(life)
	if err != nil {
		return "", err
	}
	cachedOnly := false
	var key, magnet string
	var observed model.AIOAvailability
	if visitor == nil {
		name := c.DebridSecret(service)
		if name == "" {
			return "", model.ErrInvalid
		}
		key, err = s.key(life, name)
		if err != nil {
			return "", err
		}
		if policy.Account != "" && fingerprint(key) != policy.Account {
			return "", model.ErrConflict
		}
		tracker, configured := c.Trackers[rec.Provider]
		cachedOnly = policy.CachedOnly || ((!configured || tracker.Private) && tracker.AnnounceSecret == "")
		magnetConfig := c
		if cachedOnly {
			magnetConfig.Trackers = nil
		}
		magnet, _, err = s.magnet(life, rec, magnetConfig)
		if err != nil {
			return "", err
		}
	} else {
		key = visitor.Services[service]
		if key == "" {
			return "", outbound.ErrAuth
		}
		tracker, configured := c.Trackers[rec.Provider]
		private := !configured || tracker.Private
		announces, e := s.access.visitorAnnounces(life, c, visitor)
		if e != nil {
			return "", e
		}
		defer clear(announces)
		announce := ""
		if private {
			items, e := s.DB.Availability.SharedAvailability(life, service, []string{rec.Hash}, time.Now().Add(-time.Duration(c.CacheMinutes)*time.Minute))
			if e == nil && len(items) == 0 && (service == "realdebrid" || service == "deepbrid") {
				states, checkErr := s.cache.publicServiceAvailability(life, c, "playback:"+rec.Hash, []string{rec.Hash}, service, key, visitor.origin("playback"))
				e = checkErr
				if state, known := states[rec.Hash]; known {
					items = append(items, state)
				}
			}
			if e != nil {
				return "", e
			}
			if len(items) == 1 && items[0].Cached {
				observed = items[0]
				_, cachedOnly = release.SelectFile(observed.Files, r)
				if debrid.IsMultiFileResource(r.Type) && (r.File == "" || r.AllFiles) && len(release.DownloadFiles(observed.Files, r)) > 1 {
					cachedOnly = true
				}
				if !cachedOnly && len(observed.Files) > 0 {
					return "", debrid.FileSelectionError(observed.Files, r)
				}
			}
			if !cachedOnly {
				announce = announces[rec.Provider]
			}
			if !cachedOnly && announce == "" {
				return "", debrid.NewError("not_cached", "")
			}
		}
		magnet = publicMagnet(rec, announce)
		if policy.CachedOnly {
			cachedOnly = true
			magnet = publicMagnet(rec, "")
		}
	}
	var link string
	generation, err := s.DB.Availability.AIOCacheGeneration(life)
	if err != nil {
		return "", err
	}
	if service != "alldebrid" && service != "torbox" {
		link, err = s.prepareProvider(life, service, key, rec, magnet, r, cachedOnly, policy, generation, visitor != nil)
	} else if service == "torbox" {
		var prepared string
		var arch debrid.Archive
		link, prepared, arch, err = s.Providers.TBPrepare(life, key, rec.Hash, magnet, r, cachedOnly, policy.PreparationID)
		if policy.PreparedID != nil {
			*policy.PreparedID = prepared
		}
		if err == nil && arch.Native && policy.Archive != nil {
			*policy.Archive = arch
		}
		if debrid.FailureCode(err) == "not_cached" {
			// This response describes provider-wide cache availability, unlike
			// ITEM_NOT_FOUND, which may only describe the caller's account.
			entry := model.AIOAvailability{
				Hash: rec.Hash, CheckedAt: time.Now(), Generation: generation, Shareable: true,
			}
			if visitor != nil {
				_ = s.DB.Availability.SaveSharedAvailability(life, service, entry)
			} else {
				_ = s.DB.Availability.SaveAIOAvailability(life, service, fingerprint(key), entry)
			}
		}
	} else {
		stage := "cleanup"
		err = s.cache.withHash(life, fingerprint(key), rec.Hash, func() error {
			if visitor == nil {
				if err := s.cache.cleanupHash(life, key, rec.Hash, false); err != nil {
					return err
				}
			}
			stage = "inventory"
			inventory, err := s.Providers.ADInventory(life, key)
			if err != nil {
				return err
			}
			existing := debrid.ExistingAD(inventory, rec.Hash)
			if policy.PreparationID != "" {
				existing = nil
				for i := range inventory {
					if itoa64(inventory[i].ID) == policy.PreparationID && strings.EqualFold(inventory[i].Hash, rec.Hash) {
						existing = &inventory[i]
						break
					}
				}
				if existing == nil {
					return debrid.NewError("not_found", "")
				}
			}
			var item debrid.ADMagnet
			if existing != nil {
				if *existing.Status > debrid.ADReadyStatus {
					if *existing.Status == 8 {
						return debrid.NewError("file_too_large", "")
					}
					return debrid.NewError("transfer_failed", "")
				}
				item = *existing
				ready := *item.Status == debrid.ADReadyStatus
				item.Ready = &ready
			} else {
				stage = "add"
				if cachedOnly {
					item, err = s.cache.addTemporaryMagnet(life, key, rec.Hash, magnet)
				} else {
					item, err = s.Providers.ADAdd(life, key, rec.Hash, magnet)
				}
				if err != nil {
					if cachedOnly {
						s.cache.cleanupCachedOnlyMagnet(life, key, rec.Hash, item, inventory, visitor == nil)
					}
					return err
				}
			}
			ready := item.Ready != nil && *item.Ready
			if !ready && cachedOnly && existing == nil {
				s.cache.cleanupCachedOnlyMagnet(life, key, rec.Hash, item, inventory, visitor == nil)
				missing := model.AIOAvailability{Hash: rec.Hash, CheckedAt: time.Now(), Generation: generation}
				_ = s.DB.Availability.ForgetSharedAvailability(life, service, rec.Hash, missing.CheckedAt)
				if visitor != nil {
					s.cache.rememberVisitorMiss(key, missing)
				} else {
					_ = s.DB.Availability.SaveAIOAvailability(life, service, fingerprint(key), missing)
				}
				return debrid.NewError("not_cached", "")
			}
			if policy.PreparedID != nil {
				*policy.PreparedID = itoa64(item.ID)
			}
			if !ready {
				return debrid.ErrPending
			}
			stage = "file_list"
			files, err := s.Providers.ADFiles(life, key, item.ID)
			if err != nil {
				return err
			}
			stage = "file_selection"
			if r.AllFiles && debrid.IsMultiFileResource(r.Type) {
				entries, total, err := debrid.SelectArchiveEntries(files, r, true)
				if err != nil {
					return err
				}
				if len(entries) > 1 {
					if policy.Archive != nil {
						*policy.Archive = debrid.Archive{
							Entries:   entries,
							FileCount: len(entries),
							TotalSize: total,
						}
					}
					if existing == nil {
						_ = s.DB.Availability.SaveSharedAvailability(life, service, model.AIOAvailability{Hash: rec.Hash, Cached: true, CheckedAt: time.Now(), Files: files, Generation: generation})
					}
					return nil
				}
				if entries[0].Link == "" {
					return outbound.ErrInvalidResponse
				}
				stage = "unlock"
				link, err = s.Providers.ADUnlock(life, key, entries[0].Link)
				if err == nil && existing == nil {
					_ = s.DB.Availability.SaveSharedAvailability(life, service, model.AIOAvailability{Hash: rec.Hash, Cached: true, CheckedAt: time.Now(), Files: files, Generation: generation})
				}
				return err
			}
			file, ok := release.SelectFile(files, r)
			if !ok {
				return debrid.FileSelectionError(files, r)
			}
			stage = "unlock"
			link, err = s.Providers.ADUnlock(life, key, file.Link)
			if err == nil && existing == nil {
				_ = s.DB.Availability.SaveSharedAvailability(life, service, model.AIOAvailability{Hash: rec.Hash, Cached: true, CheckedAt: time.Now(), Files: files, Generation: generation})
			}
			return err
		})
		if err != nil {
			err = &debrid.PlaybackError{Stage: stage, Cause: err}
		}
	}
	if visitor != nil && service == "torbox" && err == nil {
		// Recent evidence is renewed in the background, without delaying playback.
		saved, e := s.DB.Availability.SharedAvailability(life, service, []string{rec.Hash}, time.Now().Add(-time.Duration(c.CacheMinutes)*time.Minute))
		if e == nil && (len(saved) == 0 || !saved[0].Cached) {
			if items, e := s.Providers.TBCheck(life, key, []string{rec.Hash}); e == nil {
				for _, a := range items {
					a.Generation = generation
					_ = s.DB.Availability.SaveSharedAvailability(life, service, a)
				}
			}
		}
	}
	s.recordPlaybackFailure(service, err)
	s.cache.updateServiceNotice(service, key, err)
	if visitor == nil && !errors.Is(err, debrid.ErrPending) && !errors.Is(err, debrid.ErrArchiveTooManyFiles) && !errors.Is(err, context.Canceled) {
		s.observe(service, err)
	}
	return link, err
}

// AdminServiceKey resolves the administrator's current API key for a debrid
// service and verifies it still matches the account that prepared a download.
func (s *playbackService) AdminServiceKey(ctx context.Context, service, expectedAccount string) (string, error) {
	if !model.IsDebridService(service) {
		return "", model.ErrInvalid
	}
	config, err := s.DB.AIOConfigCached(ctx)
	if err != nil {
		return "", err
	}
	secret := config.DebridSecret(service)
	if secret == "" {
		return "", model.ErrConflict
	}
	key, err := s.key(ctx, secret)
	if err != nil {
		return "", err
	}
	if key == "" || (expectedAccount != "" && fingerprint(key) != expectedAccount) {
		return "", model.ErrConflict
	}
	return key, nil
}

// UnlockArchiveEntry lazily unlocks a single provider file link while streaming
// a multi-file archive so links stay fresh and preparation stays bounded.
func (s *playbackService) UnlockArchiveEntry(ctx context.Context, service, key, link string) (string, error) {
	if _, err := debrid.HTTPSLink(link); err != nil {
		return "", err
	}
	unlockCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if s.ctx != nil {
		stop := context.AfterFunc(s.ctx, cancel)
		defer stop()
	}
	switch service {
	case "alldebrid":
		return s.Providers.ADUnlock(unlockCtx, key, link)
	case "realdebrid":
		return s.Providers.RDUnlock(unlockCtx, key, link)
	default:
		return "", model.ErrInvalid
	}
}
