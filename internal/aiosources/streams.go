package aiosources

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
	"github.com/theo-bnts/aiosources/internal/stremio"
)

func (s *playbackService) magnet(ctx context.Context, rec model.AIORecord, c model.AIOConfig) (string, []string, error) {
	q := url.Values{"dn": {rec.Title}}
	sources := []string{}
	t := c.Trackers[rec.Provider]
	announce, err := s.access.trackerAnnounce(ctx, t)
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

func (s *playbackService) Streams(ctx context.Context, base, token, mediaType, id string) (streams []stremio.Stream, streamErr error) {
	return s.streams(ctx, base, token, mediaType, id, nil)
}

func (s *playbackService) streams(ctx context.Context, base, token, mediaType, id string, visitor *PublicInstallation) (streams []stremio.Stream, streamErr error) {
	if mediaType == "book" || mediaType == "game" || mediaType == "software" || mediaType == "music" {
		return []stremio.Stream{}, model.ErrInvalid
	}
	history := newStremioHistory(mediaType, id)
	history.Origin = visitor.origin("private")
	names := map[string]string{}
	var preferences model.StreamPreferences
	ranks := []resultRank{}
	serviceErrors := map[string]string{}
	errorStreams := []stremio.Stream{}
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
	recordResult := func(rec model.AIORecord, baseRank resultRank, item stremio.Stream, service, cache string) {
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
	r, err := release.ParseID(id, mediaType)
	if err != nil {
		return []stremio.Stream{}, nil
	}
	rows, err := s.DB.Catalog.AIOStreams(ctx, r.Kind, r.ID, mediaType)
	if err != nil {
		return nil, err
	}
	if visitor != nil {
		preferences = visitor.Preferences
	} else {
		preferences, err = s.access.PrivatePreferences(ctx, token)
		if err != nil {
			return nil, err
		}
	}
	if !AllowsInstallation(preferences, "", "", mediaType) {
		return []stremio.Stream{}, nil
	}
	history.Matched = len(rows)
	c, err := s.DB.AIOConfigCached(ctx)
	if err != nil {
		return nil, err
	}
	announces, err := s.access.visitorAnnounces(ctx, c, visitor)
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
		if !model.ValidInfoHash(rec.Hash) {
			history.InvalidHash++
			continue
		}
		parsed := release.Parse(rec.Title)
		if !release.MatchesEpisode(rec, parsed, r) {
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
		return []stremio.Stream{}, nil
	}
	if preferences.ResponseSeconds > 0 {
		c.ResponseSeconds = preferences.ResponseSeconds
	}
	// The instance target only ends the checks. Cached results only shows every
	// known one, unless the connection sets its own limit.
	target := preferences.MaxCached
	if target == 0 {
		target, err = s.DB.Runtime.RuntimeValue(ctx, "stremio", "max_cached")
		if err != nil {
			return nil, err
		}
	}
	if preferences.ExtraChecks == nil {
		instance, err := s.DB.Runtime.RuntimeValue(ctx, "stremio", "extra_checks")
		if err != nil {
			return nil, err
		}
		preferences.ExtraChecks = &instance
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
		access, e := s.access.visitorAccess(ctx, visitor, "stremio")
		if e != nil {
			return nil, e
		}
		errorAudience = "personal"
		if access.UseInstanceDebrid {
			errorAudience = "instance"
		}
	}
	var plan *availabilityPlan
	choices := fileChoices{}
	if preferences.SkipCacheCheck || preferences.MaxResults > 0 || target > 0 || slices.ContainsFunc(preferences.Sorting, func(rule model.ResultSort) bool { return rule.Field == "cached" }) {
		plan, err = s.cache.planAvailability(ctx, c, hashes, filtered)
		if err != nil {
			return nil, err
		}
		defer clear(plan.keys)
		choices = plan.choices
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
			if code := s.cache.serviceNotice(service, key); code != "" {
				serviceErrors[service] = code
			}
		}
	} else if target > 0 {
		plan.extraChecks = *preferences.ExtraChecks
		allowNoFiles := map[string]bool{}
		for _, rec := range eligible {
			tracker, configured := c.Trackers[rec.Provider]
			// Public private-source results need the selected file, even when
			// the visitor could otherwise authorize an uncached download.
			if visitor == nil || (configured && !tracker.Private) {
				allowNoFiles[rec.Hash] = true
			}
		}
		availability, serviceErrors, err = s.cache.limitedAvailabilityWithErrors(ctx, c, stremio.ResourceKey(r, rows), hashes, plan, target, r, allowNoFiles)
	} else if filtered != nil {
		availability, serviceErrors, err = s.cache.publicAvailabilityWithErrors(ctx, c, stremio.ResourceKey(r, rows), hashes, filtered, *preferences.ExtraChecks)
	} else {
		availability, serviceErrors, err = s.cache.availabilityWithErrors(ctx, c, stremio.ResourceKey(r, rows), hashes, "playback")
	}
	if err != nil {
		return nil, err
	}
	out := []stremio.Stream{}
	hasCachedStream := map[string]bool{}
	for _, rec := range eligible {
		recKey := rec.Provider + ":" + rec.SourceID
		baseRank := keys[recKey]
		sourceName := names[rec.Provider]
		stream := stremio.RawStream(rec, r, sourceName)
		if visitor == nil && len(availability) == 0 {
			if !AllowsInstallation(preferences, "", "direct", mediaType) || preferences.CachedOnly {
				continue
			}
			if tracker, configured := c.Trackers[rec.Provider]; (!configured || tracker.Private) && tracker.AnnounceSecret == "" {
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
			stream = stremio.FormatStream(stream, rec)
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
			selected, hasFile := choices.selectFile(observed.Files, r)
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
			item := stremio.PlaybackStreamWithPack(stream, rec, isPack, service, cached, file, strings.TrimRight(base, "/")+"/"+strings.Join(segments, "/"))
			out = append(out, item)
			cache := "unknown"
			if known {
				cache = "download"
				if observed.Cached {
					cache = "cached"
					hasCachedStream[service] = true
				}
			}
			recordResult(rec, baseRank, item, service, cache)
		}
	}
	if !preferences.HideErrors && len(serviceErrors) > 0 {
		for _, service := range model.DebridServices() {
			code := serviceErrors[service]
			if code == "" {
				continue
			}
			if hasCachedStream[service] && !stremio.IsAccountServiceError(code) {
				continue
			}
			errorStreams = append(errorStreams, stremio.ErrorStream(base, service, code, errorAudience))
		}
	}
	return out, nil
}
