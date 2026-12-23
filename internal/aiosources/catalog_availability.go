package aiosources

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/stremio"
)

// catalogAvailabilityResource names a list of releases in the retry clock and
// the operation history, so it never contains the text of a direct search.
func catalogAvailabilityResource(r release.Resource, records []model.AIORecord, hashes []string) string {
	list := fingerprint(strings.Join(slices.Sorted(slices.Values(hashes)), ","))
	if directCatalogResource(r) {
		return "catalog:torrent:" + list
	}
	return "catalog:" + stremio.ResourceKey(r, records) + ":" + list
}

func allCatalogRowsAllowUncached(rows []store.CatalogRecord, c model.AIOConfig, announces map[string]string) bool {
	for _, row := range rows {
		tracker, configured := c.Trackers[row.Provider]
		if !((configured && !tracker.Private) || announces[row.Provider] != "") {
			return false
		}
	}
	return true
}

func evaluateCatalogAvailability(
	r release.Resource,
	row store.CatalogRecord,
	service string,
	observed model.AIOAvailability,
	known bool,
	checking bool,
	c model.AIOConfig,
	visitor *PublicInstallation,
	announces map[string]string,
) (model.CatalogAvailability, bool) {
	tracker, configured := c.Trackers[row.Provider]
	canAdd := configured && (!tracker.Private || tracker.AnnounceSecret != "")
	if visitor != nil {
		canAdd = !visitor.Preferences.CachedOnly && ((configured && !tracker.Private) || announces[row.Provider] != "")
	}
	state := model.CatalogAvailability{Service: service, State: "unknown", CanAdd: canAdd}
	if !model.ValidInfoHash(row.Hash) {
		state.State = "invalid"
		state.CanAdd = false
	} else if known {
		state.State = "uncached"
		if observed.Cached {
			file, found := release.SelectFile(observed.Files, r)
			state.State = "cached"
			if r.Type == "book" || r.Type == "torrent" || r.Type == "game" || r.Type == "software" || r.Type == "music" {
				state.FileCount = len(release.DownloadFiles(observed.Files, r))
			}
			if found {
				state.Filename = file.Path
				state.Size = file.Size
			} else if (r.Type == "book" || r.Type == "torrent" || r.Type == "game" || r.Type == "software" || r.Type == "music") && state.FileCount > 1 {
				// The recipient chooses a format or audio track before downloading.
			} else if len(observed.Files) > 0 {
				if r.Type == "torrent" && canAdd {
					state.State = "unknown"
				} else {
					state.State = "unavailable"
					state.CanAdd = false
				}
			} else if r.Episode != nil || (visitor != nil && (!configured || tracker.Private)) {
				state.State = "unknown"
			}
		}
	} else if checking {
		state.State = "checking"
	}
	if visitor != nil && (state.State == "invalid" || state.State == "unavailable" || (state.State != "cached" && (!canAdd || visitor.Preferences.CachedOnly))) {
		return state, false
	}
	return state, true
}

func (s *catalogService) savedCatalogAvailability(
	ctx context.Context,
	c model.AIOConfig,
	r release.Resource,
	page []store.CatalogRecord,
	visitor *PublicInstallation,
) (map[string]map[string]model.AIOAvailability, map[string]map[string]bool, error) {
	hashes := make([]string, 0, len(page))
	records := make([]model.AIORecord, 0, len(page))
	for _, row := range page {
		if model.ValidInfoHash(row.Hash) {
			hashes = append(hashes, row.Hash)
		}
		records = append(records, row.AIORecord)
	}
	sort.Strings(hashes)
	hashes = uniqueStrings(hashes)

	out := map[string]map[string]model.AIOAvailability{}
	checking := map[string]map[string]bool{}
	now := time.Now()
	ttl := time.Duration(c.CacheMinutes) * time.Minute
	after := now.Add(-ttl)

	if visitor == nil {
		policy, err := s.DB.Runtime.RuntimeValues(ctx, "debrid_retries")
		if err != nil {
			return nil, nil, err
		}
		delay := time.Duration(policy["delay_minutes"]) * time.Minute
		maxDelay := time.Duration(policy["maximum_hours"]) * time.Hour
		negativeRetryBefore := now.Add(-delay)
		secrets := c.DebridSecrets()
		for _, service := range model.DebridServices() {
			name := secrets[service]
			if name == "" {
				continue
			}
			key, err := s.key(ctx, name)
			if err != nil {
				return nil, nil, err
			}
			account := fingerprint(key)
			key = ""
			states := map[string]model.AIOAvailability{}
			out[service] = states
			if len(hashes) == 0 {
				continue
			}
			shared, err := s.DB.Availability.SharedAvailability(ctx, service, hashes, after)
			if err != nil {
				return nil, nil, err
			}
			sharedSet := make(map[string]bool, len(shared))
			for _, item := range shared {
				states[item.Hash] = item
				sharedSet[item.Hash] = true
			}
			accountItems, err := s.DB.Availability.AIOAvailability(ctx, service, account, hashes, after)
			if err != nil {
				return nil, nil, err
			}
			mergeAccountAvailability(states, service, accountItems)

			missing := make([]string, 0, len(hashes))
			for _, hash := range hashes {
				if sharedSet[hash] {
					continue
				}
				observed, ok := states[hash]
				if ok && (observed.Cached || observed.CheckedAt.After(negativeRetryBefore)) {
					continue
				}
				missing = append(missing, hash)
			}
			if len(missing) == 0 {
				continue
			}
			if service == "deepbrid" {
				prepared, err := s.DB.Availability.AIOPreparations(ctx, service, account, missing)
				if err != nil {
					return nil, nil, err
				}
				filtered := missing[:0]
				for _, hash := range missing {
					if prepared[hash] != "" {
						filtered = append(filtered, hash)
					}
				}
				missing = filtered
				if len(missing) == 0 {
					continue
				}
			}
			resource := catalogAvailabilityResource(r, records, missing)
			if !s.cache.hasActiveFlight(service, account, resource, missing) {
				v, found, err := s.DB.Availability.AIOResource(ctx, service, account, resource)
				if err != nil {
					return nil, nil, err
				}
				full := !found || !freshResource(v, missing, now, ttl)
				finalAt := v.CheckedAt.Add(ttl - 2*time.Minute)
				finalDue := !now.Before(finalAt) && v.LastAttempt.Before(finalAt)
				retryDelay := model.RetryBackoff(v.Retry-1, delay, maxDelay)
				if !full && now.Sub(v.LastAttempt) < retryDelay && !finalDue {
					continue
				}
			}
			serviceChecking := make(map[string]bool, len(missing))
			for _, hash := range missing {
				serviceChecking[hash] = true
			}
			checking[service] = serviceChecking
		}
		return out, checking, nil
	}

	filtered := visitor.withAllowedServices(visitor.Preferences, r.Type)
	defer clear(filtered.Services)
	for _, provider := range PublicProviders {
		key, enabled := filtered.Services[provider.ID]
		if !enabled {
			continue
		}
		states := map[string]model.AIOAvailability{}
		out[provider.ID] = states
		if len(hashes) == 0 {
			continue
		}
		shared, err := s.DB.Availability.SharedAvailability(ctx, provider.ID, hashes, after)
		if err != nil {
			return nil, nil, err
		}
		for _, item := range shared {
			states[item.Hash] = item
		}
		missing := make([]string, 0, len(hashes))
		for _, hash := range hashes {
			if _, ok := states[hash]; !ok {
				missing = append(missing, hash)
			}
		}
		if len(missing) == 0 {
			continue
		}
		if provider.ID == "deepbrid" {
			generation, err := s.DB.Availability.AIOCacheGeneration(ctx)
			if err != nil {
				return nil, nil, err
			}
			pending := make([]string, 0, len(missing))
			for _, hash := range missing {
				item := s.cache.visitorPreparation(provider.ID, key, hash)
				if len(item.Files) > 0 && item.Generation == generation {
					states[hash] = model.AIOAvailability{Hash: hash, Cached: true, CheckedAt: now, Files: item.Files}
				} else if item.ID != "" {
					pending = append(pending, hash)
				}
			}
			missing = pending
			if len(missing) == 0 {
				continue
			}
		}
		serviceChecking := make(map[string]bool, len(missing))
		for _, hash := range missing {
			serviceChecking[hash] = true
		}
		checking[provider.ID] = serviceChecking
	}
	return out, checking, nil
}

type CatalogAvailabilityStream struct {
	service          *catalogService
	resource         release.Resource
	rows             []store.CatalogRecord
	skipAvailability map[string]bool
	config           model.AIOConfig
	responseSeconds  int
	visitor          *PublicInstallation
	services         map[string]string
	announces        map[string]string
	seederAccess     *seederAccess
}

func (st *CatalogAvailabilityStream) Close() {
	if st == nil {
		return
	}
	clear(st.services)
	clear(st.announces)
	st.seederAccess.close()
}

func (s *catalogService) PrepareCatalogAvailability(
	ctx context.Context,
	workID int64,
	input model.CatalogAvailabilityInput,
	visitor *PublicInstallation,
) (*CatalogAvailabilityStream, error) {
	if len(input.Items) == 0 || len(input.Items) > 200 || input.ResponseSeconds < 0 || input.ResponseSeconds > 60 || input.File != "" || input.AllFiles {
		return nil, model.ErrInvalid
	}
	feature := "browse"
	if workID == 0 {
		feature = "search"
	}
	// The stream can only perform automatic checks. Explicit sorts are
	// resolved by the release request itself.
	filters := model.CatalogReleaseFilters{SkipSeeders: input.SkipSeeders}
	config, err := s.catalogSearchConfig(ctx, visitor, feature, &filters)
	if err != nil {
		return nil, err
	}

	var r release.Resource
	rows := make([]store.CatalogRecord, 0, len(input.Items))
	skipAvailability := map[string]bool{}
	seen := make(map[string]bool, len(input.Items))
	if workID == 0 {
		if input.Season != nil || input.Episode != nil {
			return nil, model.ErrInvalid
		}
		r = release.Resource{Type: "torrent", Kind: "torrent", ID: "direct"}
		if visitor != nil && !AllowsInstallation(visitor.Preferences, "", "", r.Type) {
			return &CatalogAvailabilityStream{service: s, resource: r, config: config, responseSeconds: input.ResponseSeconds, visitor: visitor}, nil
		}
		for _, item := range input.Items {
			if !store.ValidOccurrenceID(item.OccurrenceID) {
				return nil, model.ErrInvalid
			}
			if seen[item.OccurrenceID] {
				continue
			}
			seen[item.OccurrenceID] = true
			if item.SkipAvailability {
				skipAvailability[item.OccurrenceID] = true
			}
			if visitor == nil {
				if item.DownloadToken != "" {
					return nil, model.ErrInvalid
				}
				row, err := s.DB.Catalog.CatalogTorrent(ctx, item.OccurrenceID)
				if errors.Is(err, model.ErrNotFound) {
					continue
				}
				if err != nil {
					return nil, err
				}
				rows = append(rows, row)
			} else {
				var source publicCatalogSource
				if err := s.openPublicCatalogValue("public-catalog-source-v1", item.DownloadToken, &source); err != nil {
					return nil, err
				}
				if source.WorkID != 0 || source.Provider == "" || source.SourceID == "" || source.Fingerprint == "" {
					return nil, model.ErrNotFound
				}
				row, err := s.DB.Catalog.CatalogSourceTorrent(ctx, source.Provider, source.SourceID)
				if errors.Is(err, model.ErrNotFound) {
					continue
				}
				if err != nil {
					return nil, err
				}
				if row.OccurrenceID != item.OccurrenceID || row.Fingerprint != source.Fingerprint {
					continue
				}
				if !model.ValidInfoHash(row.Hash) || !AllowsInstallation(visitor.Preferences, row.Provider, "", r.Type) {
					continue
				}
				rows = append(rows, row)
			}
		}
	} else {
		title, err := s.DB.Catalog.CatalogTitle(ctx, workID)
		if err != nil {
			return nil, err
		}
		r, _, err = catalogResource(title, input.CatalogSelection)
		if err != nil {
			return nil, err
		}
		if visitor != nil && !AllowsInstallation(visitor.Preferences, "", "", r.Type) {
			return &CatalogAvailabilityStream{service: s, resource: r, config: config, responseSeconds: input.ResponseSeconds, visitor: visitor}, nil
		}
		allRows, err := s.DB.Catalog.CatalogRecords(ctx, workID)
		if err != nil {
			return nil, err
		}
		byOccurrence := make(map[string]store.CatalogRecord, len(allRows))
		bySource := make(map[string]store.CatalogRecord, len(allRows))
		for _, row := range allRows {
			if !release.MatchesEpisode(row.AIORecord, release.Parse(row.Title), r) {
				continue
			}
			byOccurrence[row.OccurrenceID] = row
			bySource[row.Provider+"\x00"+row.SourceID] = row
		}
		for _, item := range input.Items {
			if !store.ValidOccurrenceID(item.OccurrenceID) {
				return nil, model.ErrInvalid
			}
			if seen[item.OccurrenceID] {
				continue
			}
			seen[item.OccurrenceID] = true
			if item.SkipAvailability {
				skipAvailability[item.OccurrenceID] = true
			}
			if visitor == nil {
				if item.DownloadToken != "" {
					return nil, model.ErrInvalid
				}
				row, ok := byOccurrence[item.OccurrenceID]
				if !ok {
					continue
				}
				rows = append(rows, row)
			} else {
				var source publicCatalogSource
				if err := s.openPublicCatalogValue("public-catalog-source-v1", item.DownloadToken, &source); err != nil {
					return nil, err
				}
				if source.WorkID != workID || source.Provider == "" || source.SourceID == "" || source.Fingerprint == "" {
					return nil, model.ErrNotFound
				}
				row, ok := bySource[source.Provider+"\x00"+source.SourceID]
				if !ok || row.OccurrenceID != item.OccurrenceID || row.Fingerprint != source.Fingerprint {
					continue
				}
				if !model.ValidInfoHash(row.Hash) || !AllowsInstallation(visitor.Preferences, row.Provider, "", r.Type) {
					continue
				}
				rows = append(rows, row)
			}
		}
	}

	var services map[string]string
	var announces map[string]string
	if visitor != nil {
		filtered := visitor.withAllowedServices(visitor.Preferences, r.Type)
		services = filtered.Services
		announces, err = s.access.visitorAnnounces(ctx, config, visitor)
		if err != nil {
			clear(services)
			return nil, err
		}
	}
	seederAcc, err := s.trackers.catalogSeederAccess(ctx, config, visitor, rows, filters.SkipSeeders)
	if err != nil {
		clear(services)
		clear(announces)
		return nil, err
	}
	return &CatalogAvailabilityStream{
		service:          s,
		resource:         r,
		rows:             rows,
		skipAvailability: skipAvailability,
		config:           config,
		responseSeconds:  input.ResponseSeconds,
		visitor:          visitor,
		services:         services,
		announces:        announces,
		seederAccess:     seederAcc,
	}, nil
}

func (st *CatalogAvailabilityStream) Run(ctx context.Context, send func(model.CatalogAvailabilityUpdate) error) error {
	if len(st.rows) == 0 {
		return send(model.CatalogAvailabilityUpdate{Done: true})
	}
	s := st.service
	c := st.config
	r := st.resource
	byHash := map[string][]store.CatalogRecord{}
	hashes := make([]string, 0, len(st.rows))
	records := make([]model.AIORecord, 0, len(st.rows))
	for _, row := range st.rows {
		if st.skipAvailability[row.OccurrenceID] {
			continue
		}
		records = append(records, row.AIORecord)
		if model.ValidInfoHash(row.Hash) {
			byHash[row.Hash] = append(byHash[row.Hash], row)
			hashes = append(hashes, row.Hash)
		}
	}
	sort.Strings(hashes)
	hashes = uniqueStrings(hashes)

	budget := time.Duration(c.ResponseSeconds) * time.Second
	if st.responseSeconds > 0 {
		budget = time.Duration(st.responseSeconds) * time.Second
	} else if st.visitor == nil {
		budget = max(budget, 60*time.Second)
	} else if st.visitor.Trusted != nil {
		budget = max(budget, 30*time.Second)
	} else {
		budget = max(budget, 18*time.Second)
	}
	workCtx, cancelWork := responseWorkContext(ctx, budget)
	defer cancelWork()

	var sendMu sync.Mutex
	var sendErr error
	emit := func(updates []model.CatalogReleaseAvailability) {
		if len(updates) == 0 {
			return
		}
		sendMu.Lock()
		defer sendMu.Unlock()
		if sendErr != nil {
			return
		}
		if err := send(model.CatalogAvailabilityUpdate{Updates: updates}); err != nil {
			sendErr = err
			cancelWork()
		}
	}
	emitSeeders := func(updates []model.CatalogReleaseSeeders) {
		if len(updates) == 0 {
			return
		}
		sendMu.Lock()
		defer sendMu.Unlock()
		if sendErr != nil {
			return
		}
		if err := send(model.CatalogAvailabilityUpdate{SeederUpdates: updates}); err != nil {
			sendErr = err
			cancelWork()
		}
	}

	buildUpdates := func(service string, hash string, observed model.AIOAvailability, known bool) []model.CatalogReleaseAvailability {
		rows := byHash[hash]
		if len(rows) == 0 {
			return nil
		}
		updates := make([]model.CatalogReleaseAvailability, 0, len(rows))
		for _, row := range rows {
			state, keep := evaluateCatalogAvailability(r, row, service, observed, known, false, c, st.visitor, st.announces)
			if !keep {
				if st.visitor == nil {
					continue
				}
				// A deferred visitor item was already rendered as checking;
				// settle unavailable/invalid states cleanly instead of spinning.
				if state.State != "unavailable" && state.State != "invalid" {
					state.State = "unknown"
					state.CanAdd = false
				}
			}
			updates = append(updates, model.CatalogReleaseAvailability{
				OccurrenceID: row.OccurrenceID,
				Service:      state,
			})
		}
		return updates
	}

	serviceErrors := map[string]string{}
	explain := func(service, key string, err error, progressed bool) {
		code := stremio.ServiceErrorCode(err)
		if code == "" {
			code = s.cache.serviceNotice(service, key)
		}
		if code == "" || code == "timeout" && progressed {
			return
		}
		sendMu.Lock()
		serviceErrors[service] = code
		sendMu.Unlock()
	}

	now := time.Now()
	ttl := time.Duration(c.CacheMinutes) * time.Minute
	after := now.Add(-ttl)

	var wg sync.WaitGroup
	defer func() {
		cancelWork()
		wg.Wait()
	}()
	if st.seederAccess != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = s.trackers.resolveCatalogSeeders(workCtx, c, st.rows, st.seederAccess, 0, emitSeeders)
		}()
	}

	if len(hashes) > 0 && st.visitor == nil {
		policy, err := s.DB.Runtime.RuntimeValues(ctx, "debrid_retries")
		if err != nil {
			return err
		}
		delay := time.Duration(policy["delay_minutes"]) * time.Minute
		negativeRetryBefore := now.Add(-delay)
		secrets := c.DebridSecrets()
		for _, service := range model.DebridServices() {
			name := secrets[service]
			if name == "" {
				continue
			}
			key, err := s.key(ctx, name)
			if err != nil {
				return err
			}
			wg.Add(1)
			go func(service, key string) {
				defer wg.Done()
				defer func() { key = "" }()
				account := fingerprint(key)
				resolved := make(map[string]bool, len(hashes))
				states := map[string]model.AIOAvailability{}
				shared, err := s.DB.Availability.SharedAvailability(ctx, service, hashes, after)
				if err != nil {
					return
				}
				sharedSet := make(map[string]bool, len(shared))
				for _, item := range shared {
					states[item.Hash] = item
					sharedSet[item.Hash] = true
				}
				accountItems, err := s.DB.Availability.AIOAvailability(ctx, service, account, hashes, after)
				if err != nil {
					return
				}
				mergeAccountAvailability(states, service, accountItems)

				initial := make([]model.CatalogReleaseAvailability, 0)
				missing := make([]string, 0, len(hashes))
				for _, hash := range hashes {
					observed, ok := states[hash]
					if sharedSet[hash] || (ok && (observed.Cached || observed.CheckedAt.After(negativeRetryBefore))) {
						resolved[hash] = true
						initial = append(initial, buildUpdates(service, hash, observed, true)...)
						continue
					}
					missing = append(missing, hash)
				}
				emit(initial)
				s.cache.scheduleServiceAgingRefresh(ctx, service, key, catalogAvailabilityResource(r, records, hashes), hashes, states, c, false, 0, "manual")
				if len(missing) == 0 {
					return
				}
				if service == "deepbrid" {
					prepared, err := s.DB.Availability.AIOPreparations(ctx, service, account, missing)
					if err != nil {
						return
					}
					filtered := make([]string, 0, len(missing))
					skipped := make([]model.CatalogReleaseAvailability, 0)
					for _, hash := range missing {
						if prepared[hash] != "" {
							filtered = append(filtered, hash)
						} else {
							resolved[hash] = true
							skipped = append(skipped, buildUpdates(service, hash, model.AIOAvailability{}, false)...)
						}
					}
					emit(skipped)
					missing = filtered
					if len(missing) == 0 {
						return
					}
				}
				missingSet := make(map[string]bool, len(missing))
				for _, hash := range missing {
					missingSet[hash] = true
				}
				resource := catalogAvailabilityResource(r, records, missing)
				var checkErr error
				resourceState, found, err := s.DB.Availability.AIOResource(ctx, service, account, resource)
				if err == nil {
					warm := found && freshResource(resourceState, missing, time.Now(), ttl)
					f, flightErr := s.cache.cacheFlightTriggered(service, key, resource, missing, c, "manual", warm)
					if flightErr == nil {
						ch, unsubscribe := f.subscribe()
						defer unsubscribe()
						for loop := true; loop; {
							select {
							case item, ok := <-ch:
								if !ok {
									<-f.done
									checkErr, loop = f.err, false
									break
								}
								if missingSet[item.Hash] {
									resolved[item.Hash] = true
									emit(buildUpdates(service, item.Hash, item, true))
								}
							case <-workCtx.Done():
								checkErr, loop = callerError(workCtx), false
							}
						}
					}
				}
				if ctx.Err() != nil {
					return
				}
				remaining := make([]string, 0, len(missing))
				for _, hash := range missing {
					if !resolved[hash] {
						remaining = append(remaining, hash)
					}
				}
				if len(remaining) == 0 {
					return
				}
				explain(service, key, checkErr, len(remaining) < len(missing))
				finalStates := map[string]model.AIOAvailability{}
				finalAfter := time.Now().Add(-ttl)
				if shared, err := s.DB.Availability.SharedAvailability(ctx, service, remaining, finalAfter); err == nil {
					for _, item := range shared {
						finalStates[item.Hash] = item
					}
				}
				if accountItems, err := s.DB.Availability.AIOAvailability(ctx, service, account, remaining, finalAfter); err == nil {
					mergeAccountAvailability(finalStates, service, accountItems)
				}
				finalUpdates := make([]model.CatalogReleaseAvailability, 0, len(remaining))
				for _, hash := range remaining {
					observed, ok := finalStates[hash]
					finalUpdates = append(finalUpdates, buildUpdates(service, hash, observed, ok)...)
				}
				emit(finalUpdates)
			}(service, key)
		}
	} else if len(hashes) > 0 {
		for _, provider := range PublicProviders {
			key, enabled := st.services[provider.ID]
			if !enabled {
				continue
			}
			wg.Add(1)
			go func(service, key string) {
				defer wg.Done()
				resolved := make(map[string]bool, len(hashes))
				states := map[string]model.AIOAvailability{}
				shared, err := s.DB.Availability.SharedAvailability(ctx, service, hashes, after)
				if err != nil {
					return
				}
				for _, item := range shared {
					states[item.Hash] = item
				}
				initial := make([]model.CatalogReleaseAvailability, 0)
				missing := make([]string, 0, len(hashes))
				for _, hash := range hashes {
					if observed, ok := states[hash]; ok {
						resolved[hash] = true
						initial = append(initial, buildUpdates(service, hash, observed, true)...)
					} else {
						missing = append(missing, hash)
					}
				}
				emit(initial)
				s.cache.scheduleServiceAgingRefresh(ctx, service, key, catalogAvailabilityResource(r, records, hashes), hashes, states, c, true, 0, st.visitor.origin("manual"))
				if len(missing) == 0 {
					return
				}
				if service == "deepbrid" {
					generation, err := s.DB.Availability.AIOCacheGeneration(ctx)
					if err != nil {
						return
					}
					pending := make([]string, 0, len(missing))
					immediate := make([]model.CatalogReleaseAvailability, 0)
					for _, hash := range missing {
						item := s.cache.visitorPreparation(service, key, hash)
						if len(item.Files) > 0 && item.Generation == generation {
							resolved[hash] = true
							obs := model.AIOAvailability{Hash: hash, Cached: true, CheckedAt: time.Now(), Files: item.Files}
							immediate = append(immediate, buildUpdates(service, hash, obs, true)...)
						} else if item.ID != "" {
							pending = append(pending, hash)
						} else {
							resolved[hash] = true
							immediate = append(immediate, buildUpdates(service, hash, model.AIOAvailability{}, false)...)
						}
					}
					emit(immediate)
					missing = pending
					if len(missing) == 0 {
						return
					}
				}
				resource := catalogAvailabilityResource(r, records, missing)
				streamCtx := withPublicAvailabilityStream(workCtx, func(item model.AIOAvailability) {
					resolved[item.Hash] = true
					emit(buildUpdates(service, item.Hash, item, true))
				})
				observed, checkErr := s.cache.checkPublicService(streamCtx, service, key, resource, missing, st.visitor.origin("manual"))
				if ctx.Err() != nil {
					return
				}
				observedMap := make(map[string]model.AIOAvailability, len(observed))
				for _, item := range observed {
					observedMap[item.Hash] = item
				}
				remaining := make([]string, 0, len(missing))
				for _, hash := range missing {
					if !resolved[hash] {
						remaining = append(remaining, hash)
					}
				}
				if len(remaining) == 0 {
					return
				}
				explain(service, key, checkErr, len(remaining) < len(missing))
				finalAfter := time.Now().Add(-ttl)
				if shared, err := s.DB.Availability.SharedAvailability(ctx, service, remaining, finalAfter); err == nil {
					for _, item := range shared {
						if _, ok := observedMap[item.Hash]; !ok {
							observedMap[item.Hash] = item
						}
					}
				}
				finalUpdates := make([]model.CatalogReleaseAvailability, 0, len(remaining))
				for _, hash := range remaining {
					obs, ok := observedMap[hash]
					finalUpdates = append(finalUpdates, buildUpdates(service, hash, obs, ok)...)
				}
				emit(finalUpdates)
			}(provider.ID, key)
		}
	}

	wg.Wait()
	sendMu.Lock()
	err := sendErr
	sendMu.Unlock()
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return send(model.CatalogAvailabilityUpdate{Done: true, ServiceErrors: serviceErrors})
}
