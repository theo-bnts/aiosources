package aiosource

import (
	"context"
	"errors"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store"
	"net/url"
	"slices"
	"strings"
	"time"
)

type Stream struct {
	Name     string   `json:"name"`
	Title    string   `json:"description"`
	InfoHash string   `json:"infoHash,omitempty"`
	URL      string   `json:"url,omitempty"`
	Sources  []string `json:"sources,omitempty"`
	Hints    Behavior `json:"behaviorHints"`
}
type Behavior struct {
	BingeGroup  string  `json:"bingeGroup,omitempty"`
	Size        int64   `json:"videoSize,omitempty"`
	Filename    string  `json:"filename,omitempty"`
	NotWebReady bool    `json:"notWebReady,omitempty"`
	FolderName  string  `json:"folderName,omitempty"`
	FolderSize  int64   `json:"folderSize,omitempty"`
	Indexer     string  `json:"indexer,omitempty"`
	Service     string  `json:"service,omitempty"`
	Cached      *bool   `json:"cached,omitempty"`
	PublishDate string  `json:"publishDate,omitempty"`
	Duration    float64 `json:"duration,omitempty"`
}

func (s *Service) magnet(ctx context.Context, rec model.AIORecord, c model.AIOConfig) (string, []string, error) {
	q := url.Values{"dn": {rec.Title}}
	sources := []string{}
	t := c.Trackers[rec.Provider]
	announce, err := s.trackerAnnounce(ctx, t)
	if err != nil {
		return "", nil, err
	}
	if announce != "" {
		q.Set("tr", announce)
		sources = append(sources, "tracker:"+announce)
	}
	// Retain v1's literal exact topic first, as in the provider's documented
	// magnet form. Escape display/announce values before the outer API form.
	query := strings.ReplaceAll(q.Encode(), "+", "%20")
	return "magnet:?xt=urn:btih:" + strings.ToLower(rec.Hash) + "&" + query, sources, nil
}
func quality(title string) string {
	upper := strings.ToUpper(title)
	out := []string{}
	for _, v := range []string{"2160P", "1080P", "720P", "480P", "WEB-DL", "WEBRIP", "BLURAY", "REMUX", "HEVC", "X265", "H264", "X264", "AV1", "HDR", "DOLBY VISION"} {
		if strings.Contains(upper, v) {
			out = append(out, v)
		}
	}
	return strings.Join(out, " ")
}
func rawBaseStream(rec model.AIORecord, r Resource, sourceName string) Stream {
	if strings.TrimSpace(sourceName) == "" {
		sourceName = rec.Provider
	}
	q := quality(rec.Title)
	languages := streamLanguages(rec)
	hints := releaseBehavior(rec, sourceName)
	hints.BingeGroup = streamBingeGroup(rec, r, q, languages)
	hints.NotWebReady = true
	return Stream{InfoHash: rec.Hash, Hints: hints}
}
func baseStream(rec model.AIORecord, r Resource, sourceName string) Stream {
	return formatStream(rawBaseStream(rec, r, sourceName), rec)
}
func (s *Service) Streams(ctx context.Context, base, token, mediaType, id string) (streams []Stream, streamErr error) {
	return s.streams(ctx, base, token, mediaType, id, nil)
}
func (s *Service) streams(ctx context.Context, base, token, mediaType, id string, visitor *PublicInstallation) (streams []Stream, streamErr error) {
	if mediaType == "book" || mediaType == "game" || mediaType == "software" || mediaType == "music" {
		return []Stream{}, model.ErrInvalid
	}
	history := newStremioHistory(mediaType, id)
	if visitor != nil && visitor.Trusted == nil {
		history.Origin = "public"
	}
	names := map[string]string{}
	var preferences model.StreamPreferences
	ranks := []resultRank{}
	serviceErrors := map[string]string{}
	errorStreams := []Stream{}
	defer func() {
		history.DurationMS = time.Since(history.CreatedAt).Milliseconds()
		if streamErr != nil {
			history.Outcome = "failed"
			history.Results = nil
			if errors.Is(streamErr, context.Canceled) {
				history.Outcome = "cancelled"
			}
		} else if history.Outcome != "invalid" {
			history.Outcome = "empty"
			if len(streams) > 0 {
				history.Outcome = "results"
			} else if len(errorStreams) > 0 {
				history.Outcome = "failed"
			}
		}
		if streamErr == nil {
			streams, history.Results = sortStreamResults(streams, history.Results, ranks, preferences)
			history.Returned = len(streams)
			if len(history.Results) > 1000 {
				history.Results = history.Results[:1000]
				history.Truncated = true
			}
			if len(errorStreams) > 0 {
				streams = append(errorStreams, streams...)
			}
		}
		s.saveStremioHistory(history)
	}()
	recordResult := func(rec model.AIORecord, baseRank resultRank, item Stream, service, cache string) {
		history.Results = append(history.Results, model.StremioResult{Name: item.Name, Provider: rec.Provider, ProviderName: names[rec.Provider], SourceID: rec.SourceID, Title: item.Title, Service: service, Cache: cache, Filename: item.Hints.Filename, Size: max(0, item.Hints.Size)})
		rank := baseRank
		rank.size = item.Hints.Size
		rank.identity += ":" + service
		if item.Hints.Cached != nil {
			rank.cached = 0
			if *item.Hints.Cached {
				rank.cached = 2
			}
		} else {
			rank.cached = 1
		}
		ranks = append(ranks, rank)
	}
	r, err := ParseID(id, mediaType)
	if err != nil {
		return []Stream{}, nil
	}
	rows, err := s.DB.AIOStreams(ctx, r.Kind, r.ID, mediaType)
	if err != nil {
		return nil, err
	}
	if visitor != nil {
		preferences = visitor.Preferences
	} else {
		preferences, err = s.PrivatePreferences(ctx, token)
		if err != nil {
			return nil, err
		}
	}
	if !AllowsInstallation(preferences, "", "", mediaType) {
		return []Stream{}, nil
	}
	history.Matched = len(rows)
	c, err := s.DB.AIOConfigCached(ctx)
	if err != nil {
		return nil, err
	}
	announces, err := s.visitorAnnounces(ctx, c, visitor)
	if err != nil {
		return nil, err
	}
	defer clear(announces)
	eligible := []model.AIORecord{}
	hashes := []string{}
	packs := make(map[string]bool, len(rows))
	for _, rec := range rows {
		if !AllowsInstallation(preferences, rec.Provider, "", mediaType) {
			continue
		}
		if !hashRE.MatchString(rec.Hash) {
			history.InvalidHash++
			continue
		}
		parsed := ParseRelease(rec.Title)
		if !MatchesEpisode(rec, parsed, r) {
			history.WrongEpisode++
			continue
		}
		if !AllowsLanguage(rec, preferences) {
			history.LanguageExcluded++
			continue
		}
		eligible = append(eligible, rec)
		hashes = append(hashes, rec.Hash)
		if parsed.Pack {
			packs[rec.Provider+":"+rec.SourceID] = true
		}
	}
	history.Eligible = len(eligible)
	if len(eligible) == 0 {
		return []Stream{}, nil
	}
	if preferences.ResponseSeconds > 0 {
		c.ResponseSeconds = preferences.ResponseSeconds
	}
	if preferences.MaxCached == 0 {
		defaultMaxCached, err := s.DB.RuntimeValue(ctx, "stremio", "max_cached")
		if err != nil {
			return nil, err
		}
		preferences.MaxCached = defaultMaxCached
	}
	var availability map[string]map[string]model.AIOAvailability
	// Filter before availability checks, so an unselected service is never
	// contacted. The stored configuration and visitor credential remain intact.
	c = c.RestrictDebrid(preferences.Services)
	filtered := visitor.withAllowedServices(preferences, mediaType)
	if filtered != nil {
		defer clear(filtered.Services)
	}
	// Resolve names once for the whole response, including remote catalogs.
	// Presentation must not prevent playback if a definition becomes unreadable.
	names = s.sourceNames()
	errorAudience := "admin"
	if visitor != nil {
		access, e := s.visitorAccess(ctx, visitor, "stremio")
		if e != nil {
			return nil, e
		}
		errorAudience = "personal"
		if access.UseInstanceDebrid {
			errorAudience = "instance"
		}
	}
	var plan *availabilityPlan
	if preferences.SkipCacheCheck || preferences.MaxResults > 0 || preferences.MaxCached > 0 || slices.ContainsFunc(preferences.Sorting, func(rule model.ResultSort) bool { return rule.Field == "cached" }) {
		plan, err = s.planAvailability(ctx, c, hashes, filtered)
		if err != nil {
			return nil, err
		}
		defer clear(plan.keys)
	}
	keys := make(map[string]resultRank, len(eligible))
	for _, rec := range eligible {
		name := names[rec.Provider]
		rank := recordRank(rec, name, sortingLanguage(preferences))
		if plan != nil {
			rank.cached = rankCache(rec.Hash, plan.states)
		}
		keys[rec.Provider+":"+rec.SourceID] = rank
	}
	slices.SortStableFunc(eligible, func(a, b model.AIORecord) int {
		return compareResults(keys[a.Provider+":"+a.SourceID], keys[b.Provider+":"+b.SourceID], preferences.Sorting)
	})
	// Bound the candidate set before contacting any provider. Cache ordering can
	// reuse all local evidence; unknown candidates follow the remaining rules.
	if !preferences.CachedOnly && preferences.MaxResults > 0 && len(eligible) > preferences.MaxResults {
		eligible = eligible[:preferences.MaxResults]
	}
	hashes = hashes[:0]
	for _, rec := range eligible {
		hashes = append(hashes, rec.Hash)
	}
	if preferences.SkipCacheCheck {
		// Listing results is strictly local. Unknown or expired observations stay
		// unknown; playback resolves the chosen file through its own service.
		availability = plan.states
		for service, key := range plan.keys {
			if code := s.serviceNotice(service, key); code != "" {
				serviceErrors[service] = code
			}
		}
	} else if preferences.MaxCached > 0 {
		allowNoFiles := map[string]bool{}
		for _, rec := range eligible {
			tracker, configured := c.Trackers[rec.Provider]
			// Public private-source results need the selected file, even when
			// the visitor could otherwise authorize an uncached download.
			if visitor == nil || (configured && !tracker.Private) {
				allowNoFiles[rec.Hash] = true
			}
		}
		availability, serviceErrors, err = s.limitedAvailabilityWithErrors(ctx, c, streamResourceKey(r, rows), hashes, plan, preferences.MaxCached, r, allowNoFiles)
	} else if filtered != nil {
		availability, serviceErrors, err = s.publicAvailabilityWithErrors(ctx, c, streamResourceKey(r, rows), hashes, filtered)
	} else {
		availability, serviceErrors, err = s.availabilityWithErrors(ctx, c, streamResourceKey(r, rows), hashes, "playback")
	}
	if err != nil {
		return nil, err
	}
	if !preferences.HideErrors && len(serviceErrors) > 0 {
		for _, service := range model.DebridServices() {
			if code := serviceErrors[service]; code != "" {
				errorStreams = append(errorStreams, stremioErrorStream(base, service, code, errorAudience))
			}
		}
	}
	out := []Stream{}
	for _, rec := range eligible {
		recKey := rec.Provider + ":" + rec.SourceID
		baseRank := keys[recKey]
		sourceName := names[rec.Provider]
		stream := rawBaseStream(rec, r, sourceName)
		if visitor == nil && len(availability) == 0 {
			if !AllowsInstallation(preferences, "", "direct", mediaType) || preferences.CachedOnly {
				continue
			}
			if tracker := c.Trackers[rec.Provider]; tracker.Private && tracker.AnnounceSecret == "" {
				history.PrivateUnavailable++
				continue
			}
			magnet, sources, err := s.magnet(ctx, rec, c)
			if err != nil {
				return nil, err
			}
			if len(sources) > 0 {
				stream.URL = magnet
				stream.Sources = sources
			}
			stream = formatStream(stream, rec)
			out = append(out, stream)
			recordResult(rec, baseRank, stream, "direct", "direct")
			continue
		}
		isPack := packs[recKey]
		for _, service := range model.DebridServices() {
			states, enabled := availability[service]
			if !enabled {
				continue
			}
			observed, known := states[rec.Hash]
			if preferences.CachedOnly && (!known || !observed.Cached) {
				continue
			}
			tracker, configured := c.Trackers[rec.Provider]
			if !configured {
				tracker.Private = true
			}
			canDownload := tracker.AnnounceSecret != ""
			if visitor != nil {
				canDownload = announces[rec.Provider] != ""
			}
			cachedOnly := tracker.Private && !canDownload
			if cachedOnly && (!known || !observed.Cached) {
				history.PrivateUnavailable++
				continue
			}
			selected, hasFile := SelectFile(observed.Files, r)
			if visitor != nil && cachedOnly && !hasFile {
				history.FileUnavailable++
				continue
			}
			if known && observed.Cached && len(observed.Files) > 0 && !hasFile {
				history.FileUnavailable++
				continue
			}
			if observed.Cached && !hasFile && (r.Episode != nil || (visitor != nil && tracker.Private)) {
				if cachedOnly {
					history.FileUnavailable++
					continue
				}
				// Global readiness cannot certify the requested video when listing files
				// failed. Retain playback but present the cache as unverified.
				known = false
			}
			if preferences.CachedOnly && !known {
				history.FileUnavailable++
				continue
			}
			segments := []string{"stremio", token, "play", service, rec.Provider, rec.SourceID, mediaType, id}
			if visitor != nil {
				locator, e := s.sealPublicSource(rec.Provider, rec.SourceID)
				if e != nil {
					return nil, e
				}
				segments = []string{"public", "stremio", token, "play", service, locator, mediaType, id}
				if visitor.Trusted != nil {
					segments[0] = "trusted"
				}
				if tracker.Private {
					stream.InfoHash = ""
				}
			}
			for i := range segments {
				segments[i] = url.PathEscape(segments[i])
			}
			var cached *bool
			if known {
				value := observed.Cached
				cached = &value
			}
			var file *model.AIOFile
			if hasFile {
				file = &selected
			}
			item := playbackStreamWithPack(stream, rec, isPack, service, cached, file, strings.TrimRight(base, "/")+"/"+strings.Join(segments, "/"))
			out = append(out, item)
			cache := "unknown"
			if known {
				cache = "download"
				if observed.Cached {
					cache = "cached"
				}
			}
			recordResult(rec, baseRank, item, service, cache)
		}
	}
	return out, nil
}
func (s *Service) Playback(ctx context.Context, service, provider, sourceID, mediaType, id string) (string, error) {
	return s.playback(ctx, service, provider, sourceID, mediaType, id, nil)
}
func (s *Service) PlaybackWithPreferences(ctx context.Context, service, provider, sourceID, mediaType, id string, p model.StreamPreferences) (string, error) {
	if !model.ValidPlaybackPreferences(p) || !AllowsInstallation(p, provider, service, mediaType) {
		return "", model.ErrInvalid
	}
	return s.playbackWithPolicy(ctx, service, provider, sourceID, mediaType, id, nil, playbackPolicy{CachedOnly: p.CachedOnly, Preferences: &p})
}
func (s *Service) PublicPlayback(ctx context.Context, service, provider, sourceID, mediaType, id string, visitor *PublicInstallation) (string, error) {
	if visitor == nil || !validPublicKeys(visitor.Services) || visitor.Services[service] == "" {
		return "", ErrAuth
	}
	if !AllowsInstallation(visitor.Preferences, provider, service, mediaType) {
		return "", model.ErrInvalid
	}
	return s.playbackWithPolicy(ctx, service, provider, sourceID, mediaType, id, visitor, playbackPolicy{CachedOnly: visitor.Preferences.CachedOnly, Preferences: &visitor.Preferences})
}
func (s *Service) playback(ctx context.Context, service, provider, sourceID, mediaType, id string, visitor *PublicInstallation) (string, error) {
	return s.playbackWithPolicy(ctx, service, provider, sourceID, mediaType, id, visitor, playbackPolicy{})
}

type preparedArchive struct {
	Entries   []model.CatalogArchiveEntry
	FileCount int
	TotalSize int64
	Native    bool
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
	Archive       *preparedArchive
}

func (s *Service) playbackWithPolicy(ctx context.Context, service, provider, sourceID, mediaType, id string, visitor *PublicInstallation, policy playbackPolicy) (string, error) {
	if !model.IsDebridService(service) {
		return "", model.ErrInvalid
	}
	r, err := ParseID(id, mediaType)
	if mediaType == "torrent" && policy.RawOccurrence == id && store.ValidOccurrenceID(id) {
		r, err = Resource{Type: "torrent", Kind: "torrent", ID: id}, nil
	}
	r.File = policy.SelectionFile
	r.AllFiles = policy.AllFiles
	if err != nil {
		return "", model.ErrInvalid
	}
	// Stremio handlers already set the connection deadline. The default here
	// bounds browser download preparation when the caller has no deadline.
	budget := time.Minute
	if deadline, ok := ctx.Deadline(); ok {
		budget = time.Until(deadline)
	}
	life, cancel := responseWorkContext(ctx, budget)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	rec, err := s.DB.AIOTorrent(life, provider, sourceID)
	if err != nil {
		return "", err
	}
	if policy.Fingerprint != "" && rec.Fingerprint != policy.Fingerprint {
		return "", model.ErrConflict
	}
	if !hashRE.MatchString(rec.Hash) || !MatchesEpisode(rec, ParseRelease(rec.Title), r) {
		return "", model.ErrInvalid
	}
	if policy.Preferences != nil && !AllowsLanguage(rec, *policy.Preferences) {
		return "", model.ErrInvalid
	}
	// Token holders can only play a torrent still published for this resource.
	allowed := false
	if directCatalogResource(r) {
		row, e := s.DB.CatalogTorrent(life, r.ID)
		if e != nil {
			return "", e
		}
		allowed = row.Provider == provider && row.SourceID == sourceID && row.Fingerprint == rec.Fingerprint
	} else {
		var e error
		allowed, e = s.DB.AIOTorrentMatchesResource(life, provider, sourceID, r.Kind, r.ID, mediaType)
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
			return "", ErrAuth
		}
		tracker, configured := c.Trackers[rec.Provider]
		private := !configured || tracker.Private
		announces, e := s.visitorAnnounces(life, c, visitor)
		if e != nil {
			return "", e
		}
		defer clear(announces)
		announce := ""
		if private {
			items, e := s.DB.SharedAvailability(life, service, []string{rec.Hash}, time.Now().Add(-time.Duration(c.CacheMinutes)*time.Minute))
			if e == nil && len(items) == 0 && (service == "realdebrid" || service == "deepbrid") {
				states, checkErr := s.publicServiceAvailability(life, c, "playback:"+rec.Hash, []string{rec.Hash}, service, key)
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
				_, cachedOnly = SelectFile(observed.Files, r)
				if isMultiFileResourceType(r.Type) && (r.File == "" || r.AllFiles) && len(resourceDownloadFiles(observed.Files, r)) > 1 {
					cachedOnly = true
				}
				if !cachedOnly && len(observed.Files) > 0 {
					return "", ErrPending
				}
			}
			if !cachedOnly {
				announce = announces[rec.Provider]
			}
			if !cachedOnly && announce == "" {
				return "", ErrPending
			}
		}
		magnet = publicMagnet(rec, announce)
		if policy.CachedOnly {
			cachedOnly = true
			magnet = publicMagnet(rec, "")
		}
	}
	var link string
	generation, err := s.DB.AIOCacheGeneration(life)
	if err != nil {
		return "", err
	}
	if service != "alldebrid" && service != "torbox" {
		link, err = s.prepareProvider(life, service, key, rec, magnet, r, cachedOnly, policy, generation, visitor != nil)
	} else if service == "torbox" {
		var prepared string
		var arch preparedArchive
		link, prepared, arch, err = s.Providers.tbPrepare(life, key, rec.Hash, magnet, r, cachedOnly, policy.PreparationID)
		if policy.PreparedID != nil {
			*policy.PreparedID = prepared
		}
		if err == nil && arch.Native && policy.Archive != nil {
			*policy.Archive = arch
		}
		if providerFailureCode(err) == "not_cached" {
			// This response describes provider-wide cache availability, unlike
			// ITEM_NOT_FOUND, which may only describe the caller's account.
			entry := model.AIOAvailability{
				Hash: rec.Hash, CheckedAt: time.Now(), Generation: generation, Shareable: true,
			}
			if visitor != nil {
				_ = s.DB.SaveSharedAvailability(life, service, entry)
			} else {
				_ = s.DB.SaveAIOAvailability(life, service, fingerprint(key), entry)
			}
		}
	} else {
		stage := "cleanup"
		err = s.withHash(life, fingerprint(key), rec.Hash, func() error {
			if visitor == nil {
				if err := s.cleanupHash(life, key, rec.Hash, false); err != nil {
					return err
				}
			}
			stage = "inventory"
			inventory, err := s.Providers.ADInventory(life, key)
			if err != nil {
				return err
			}
			existing := existingAD(inventory, rec.Hash)
			if policy.PreparationID != "" {
				existing = nil
				for i := range inventory {
					if itoa64(inventory[i].ID) == policy.PreparationID && strings.EqualFold(inventory[i].Hash, rec.Hash) {
						existing = &inventory[i]
						break
					}
				}
				if existing == nil {
					return newProviderError("not_found", "")
				}
			}
			var item adMagnet
			if existing != nil {
				if *existing.Status > adReadyStatus {
					if *existing.Status == 8 {
						return newProviderError("file_too_large", "")
					}
					return newProviderError("transfer_failed", "")
				}
				item = *existing
				ready := *item.Status == adReadyStatus
				item.Ready = &ready
			} else {
				stage = "add"
				item, err = s.Providers.ADAdd(life, key, rec.Hash, magnet)
				if err != nil {
					if cachedOnly {
						s.cleanupCachedOnlyMagnet(life, key, rec.Hash, item, inventory, visitor == nil)
					}
					return err
				}
			}
			if policy.PreparedID != nil {
				*policy.PreparedID = itoa64(item.ID)
			}
			if item.Ready == nil || !*item.Ready {
				if cachedOnly && existing == nil && item.ID > 0 {
					s.cleanupCachedOnlyMagnet(life, key, rec.Hash, item, inventory, visitor == nil)
					if !observed.CheckedAt.IsZero() {
						_ = s.DB.ForgetSharedAvailability(life, service, rec.Hash, observed.CheckedAt)
					}
				}
				return ErrPending
			}
			stage = "file_list"
			files, err := s.Providers.ADFiles(life, key, item.ID)
			if err != nil {
				return err
			}
			stage = "file_selection"
			if r.AllFiles && isMultiFileResourceType(r.Type) {
				entries, total, err := selectArchiveEntries(files, r, true)
				if err != nil {
					return err
				}
				if len(entries) > 1 {
					if policy.Archive != nil {
						*policy.Archive = preparedArchive{
							Entries:   entries,
							FileCount: len(entries),
							TotalSize: total,
						}
					}
					if existing == nil {
						_ = s.DB.SaveSharedAvailability(life, service, model.AIOAvailability{Hash: rec.Hash, Cached: true, CheckedAt: time.Now(), Files: files, Generation: generation})
					}
					return nil
				}
				if entries[0].Link == "" {
					return ErrInvalidResponse
				}
				stage = "unlock"
				link, err = s.Providers.ADUnlock(life, key, entries[0].Link)
				if err == nil && existing == nil {
					_ = s.DB.SaveSharedAvailability(life, service, model.AIOAvailability{Hash: rec.Hash, Cached: true, CheckedAt: time.Now(), Files: files, Generation: generation})
				}
				return err
			}
			file, ok := SelectFile(files, r)
			if !ok {
				return fileSelectionError(files, r)
			}
			stage = "unlock"
			link, err = s.Providers.ADUnlock(life, key, file.Link)
			if err == nil && existing == nil {
				_ = s.DB.SaveSharedAvailability(life, service, model.AIOAvailability{Hash: rec.Hash, Cached: true, CheckedAt: time.Now(), Files: files, Generation: generation})
			}
			return err
		})
		if err != nil {
			err = &playbackError{stage: stage, cause: err}
		}
	}
	if visitor != nil && service == "torbox" && err == nil {
		if items, e := s.Providers.TBCheck(life, key, []string{rec.Hash}); e == nil {
			for _, a := range items {
				a.Generation = generation
				_ = s.DB.SaveSharedAvailability(life, service, a)
			}
		}
	}
	s.recordPlaybackFailure(service, err)
	s.updateServiceNotice(service, key, err)
	if visitor == nil && !errors.Is(err, ErrPending) && !errors.Is(err, ErrArchiveTooManyFiles) && !errors.Is(err, context.Canceled) {
		s.observe(service, err)
	}
	return link, err
}

// AdminServiceKey resolves the administrator's current API key for a debrid
// service and verifies it still matches the account that prepared a download.
func (s *Service) AdminServiceKey(ctx context.Context, service, expectedAccount string) (string, error) {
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
func (s *Service) UnlockArchiveEntry(ctx context.Context, service, key, link string) (string, error) {
	if _, err := HTTPSLink(link); err != nil {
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
