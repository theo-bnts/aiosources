package aiosource

import (
	"context"
	"errors"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store"
)

func (s *Service) CatalogSearch(ctx context.Context, opts model.ListOptions, filters model.CatalogSearchFilters) (model.List[model.CatalogTitle], error) {
	return s.DB.CatalogTitles(ctx, opts, Normalize(opts.Query), filters)
}

func (s *Service) CatalogTrending(ctx context.Context, opts model.CatalogTrendingOptions) (model.CatalogTrending, error) {
	return s.DB.CatalogTrending(ctx, opts)
}

// Start a series at an episode actually represented by its local releases.
// No remote metadata request or download is needed to choose the controls.
func (s *Service) CatalogTitle(ctx context.Context, workID int64, locales ...string) (model.CatalogTitle, error) {
	title, err := s.DB.CatalogTitle(ctx, workID, locales...)
	if err != nil || title.Type != "tv" {
		return title, err
	}
	rows, err := s.DB.CatalogRecords(ctx, workID)
	if err != nil {
		return title, err
	}
	bySeason := map[int]int{}
	for _, row := range rows {
		parsed := ParseRelease(row.Title)
		if parsed.InvalidNumbering && !row.ReviewedEpisode {
			continue
		}
		seasons := parsed.Seasons
		if row.Season != nil && (row.ReviewedEpisode || !parsed.Pack || len(parsed.Seasons) < 2 || !contains(parsed.Seasons, *row.Season)) {
			seasons = []int{*row.Season}
		}
		episode := 1
		if len(parsed.Episodes) > 0 {
			episode = slices.Min(parsed.Episodes)
		}
		if row.Episode != nil {
			episode = *row.Episode
		}
		for _, season := range seasons {
			if season < 0 || season > 999 || episode < 1 || episode > 9999 {
				continue
			}
			if !MatchesEpisode(row.AIORecord, parsed, Resource{Type: "series", Season: &season, Episode: &episode}) {
				continue
			}
			if previous, ok := bySeason[season]; !ok || episode < previous {
				bySeason[season] = episode
			}
		}
	}
	for season := range bySeason {
		title.Seasons = append(title.Seasons, season)
	}
	slices.Sort(title.Seasons)
	season, episode := 1, 1
	if len(title.Seasons) > 0 {
		season = title.Seasons[0]
		if season == 0 && len(title.Seasons) > 1 {
			season = title.Seasons[1]
		}
		episode = bySeason[season]
	}
	title.Selection = model.CatalogSelection{Season: &season, Episode: &episode}
	return title, nil
}

func catalogResource(title model.CatalogTitle, selection model.CatalogSelection) (Resource, string, error) {
	if selection.AllFiles && selection.File != "" {
		return Resource{}, "", model.ErrInvalid
	}
	if title.Type == "game" {
		if selection.Season != nil || selection.Episode != nil || len(selection.File) > 4096 {
			return Resource{}, "", model.ErrInvalid
		}
		id := "igdb:" + title.IGDB
		r, err := ParseID(id, "game")
		r.File = selection.File
		r.AllFiles = selection.AllFiles
		return r, id, err
	}
	if title.Type == "software" {
		if selection.Season != nil || selection.Episode != nil || len(selection.File) > 4096 {
			return Resource{}, "", model.ErrInvalid
		}
		id := "software:" + title.SoftwareKey
		r, err := ParseID(id, "software")
		r.File = selection.File
		r.AllFiles = selection.AllFiles
		return r, id, err
	}
	if title.Type == "book" {
		if selection.Season != nil || selection.Episode != nil || len(selection.File) > 4096 {
			return Resource{}, "", model.ErrInvalid
		}
		id := "openlibrary:" + title.OpenLibrary
		r, err := ParseID(id, "book")
		r.File = selection.File
		r.AllFiles = selection.AllFiles
		return r, id, err
	}
	if title.Type == "music" {
		if selection.Season != nil || selection.Episode != nil || len(selection.File) > 4096 {
			return Resource{}, "", model.ErrInvalid
		}
		id := "musicbrainz:" + title.MusicBrainz
		r, err := ParseID(id, "music")
		r.File = selection.File
		r.AllFiles = selection.AllFiles
		return r, id, err
	}
	if selection.File != "" || selection.AllFiles {
		return Resource{}, "", model.ErrInvalid
	}
	typ := "movie"
	id := "tmdb:" + title.TMDB
	if title.Type == "tv" {
		typ = "series"
		if selection.Season == nil || selection.Episode == nil || *selection.Season < 0 || *selection.Season > 999 || *selection.Episode < 1 || *selection.Episode > 9999 {
			return Resource{}, "", model.ErrInvalid
		}
		id += ":" + strconv.Itoa(*selection.Season) + ":" + strconv.Itoa(*selection.Episode)
	} else if selection.Season != nil || selection.Episode != nil {
		return Resource{}, "", model.ErrInvalid
	}
	r, err := ParseID(id, typ)
	if err != nil {
		return r, "", model.ErrInvalid
	}
	return r, id, nil
}

func newCatalogReleaseList(opts model.ListOptions) (model.List[model.CatalogRelease], int, int) {
	limit := opts.Limit
	if limit < 1 || limit > 200 {
		limit = 50
	}
	offset := max(0, opts.Offset)
	return model.List[model.CatalogRelease]{Items: []model.CatalogRelease{}, Limit: limit, Offset: offset}, limit, offset
}

func (s *Service) CatalogReleases(ctx context.Context, workID int64, selection model.CatalogSelection, opts model.ListOptions, options ...model.CatalogReleaseFilters) (model.List[model.CatalogRelease], error) {
	return s.catalogReleases(ctx, workID, selection, opts, nil, options...)
}

func (s *Service) catalogReleases(ctx context.Context, workID int64, selection model.CatalogSelection, opts model.ListOptions, visitor *PublicInstallation, options ...model.CatalogReleaseFilters) (model.List[model.CatalogRelease], error) {
	result, _, _ := newCatalogReleaseList(opts)
	if visitor != nil {
		var err error
		_, err = s.PublicCatalogAccess(ctx, visitor, "browse")
		if err != nil {
			return result, err
		}
	}
	if opts.Sort != "" && opts.Sort != "recent" && opts.Sort != "size_desc" && opts.Sort != "source" {
		return result, model.ErrInvalid
	}
	title, err := s.DB.CatalogTitle(ctx, workID)
	if err != nil {
		return result, err
	}
	r, _, err := catalogResource(title, selection)
	if err != nil {
		return result, err
	}
	rows, err := s.DB.CatalogRecords(ctx, workID)
	if err != nil {
		return result, err
	}
	rows = slices.DeleteFunc(rows, func(rec store.CatalogRecord) bool { return !MatchesEpisode(rec.AIORecord, ParseRelease(rec.Title), r) })
	if visitor != nil {
		if !AllowsInstallation(visitor.Preferences, "", "", r.Type) {
			return result, nil
		}
		rows = slices.DeleteFunc(rows, func(rec store.CatalogRecord) bool {
			return !hashRE.MatchString(rec.Hash) || !AllowsInstallation(visitor.Preferences, rec.Provider, "", r.Type)
		})
	}
	return s.catalogReleasePage(ctx, workID, r, rows, opts, visitor, options...)
}

// Metadata-backed and direct torrent searches share formatting, availability,
// private-source safeguards and download actions.
func (s *Service) catalogReleasePage(ctx context.Context, workID int64, r Resource, rows []store.CatalogRecord, opts model.ListOptions, visitor *PublicInstallation, options ...model.CatalogReleaseFilters) (model.List[model.CatalogRelease], error) {
	return s.catalogReleasePageWithNames(ctx, workID, r, rows, opts, visitor, nil, options...)
}

func (s *Service) catalogReleasePageWithNames(ctx context.Context, workID int64, r Resource, rows []store.CatalogRecord, opts model.ListOptions, visitor *PublicInstallation, names map[string]string, options ...model.CatalogReleaseFilters) (model.List[model.CatalogRelease], error) {
	return s.catalogReleasePageInternal(ctx, workID, r, rows, opts, visitor, names, !directCatalogResource(r), options...)
}

func (s *Service) catalogReleasePageInternal(ctx context.Context, workID int64, r Resource, rows []store.CatalogRecord, opts model.ListOptions, visitor *PublicInstallation, names map[string]string, sortInMemory bool, options ...model.CatalogReleaseFilters) (model.List[model.CatalogRelease], error) {
	result, limit, offset := newCatalogReleaseList(opts)
	filters := model.CatalogReleaseFilters{}
	if len(options) > 0 {
		filters = options[0]
	}
	prefs := filters.StreamPreferences
	if !ValidCatalogPreferences(prefs) {
		return result, model.ErrInvalid
	}
	rows = slices.DeleteFunc(rows, func(rec store.CatalogRecord) bool { return !AllowsLanguage(rec.AIORecord, prefs) })
	if opts.ProviderID != "" {
		providers := model.SelectionValues(opts.ProviderID)
		rows = slices.DeleteFunc(rows, func(rec store.CatalogRecord) bool { return !slices.Contains(providers, rec.Provider) })
	}
	rules := prefs.Sorting
	if len(rules) == 0 {
		switch opts.Sort {
		case "recent":
			rules = []model.ResultSort{{Field: "published", Direction: "desc"}}
		case "source":
			rules = []model.ResultSort{{Field: "source", Direction: "asc"}}
		}
	}
	if names == nil {
		names = s.sourceNames()
	}
	ranks := make(map[string]resultRank, len(rows))
	for _, row := range rows {
		ranks[row.OccurrenceID] = recordRank(row.AIORecord, names[row.Provider], sortingLanguage(prefs))
	}
	if sortInMemory {
		slices.SortStableFunc(rows, func(a, b store.CatalogRecord) int {
			return compareResults(ranks[a.OccurrenceID], ranks[b.OccurrenceID], rules)
		})
	}
	if len(rows) == 0 {
		return result, nil
	}
	c, err := s.DB.AIOConfigCached(ctx)
	if err != nil {
		return result, err
	}
	if prefs.ResponseSeconds > 0 {
		c.ResponseSeconds = prefs.ResponseSeconds
	}
	var announces map[string]string
	defer func() { clear(announces) }()
	var filteredVisitor *PublicInstallation
	if visitor != nil {
		filteredVisitor = visitor.withAllowedServices(visitor.Preferences, r.Type)
		defer clear(filteredVisitor.Services)
		if len(filteredVisitor.Services) == 0 {
			return result, nil
		}
		announces, err = s.visitorAnnounces(ctx, c, visitor)
		if err != nil {
			return result, err
		}
	}
	rowProviders := make(map[string]bool, len(rows))
	for _, row := range rows {
		rowProviders[row.Provider] = true
	}
	seederAcc, err := s.resolveSeederAccess(ctx, c, visitor, rowProviders)
	if err != nil {
		return result, err
	}
	defer seederAcc.close()

	sortingByCached := sortInMemory && slices.ContainsFunc(rules, func(rule model.ResultSort) bool { return rule.Field == "cached" })
	sortingBySeeders := sortInMemory && slices.ContainsFunc(rules, func(rule model.ResultSort) bool { return rule.Field == "seeders" })
	canDeferCache := filters.DeferCache && !filters.CachedOnly && !sortingByCached
	if canDeferCache && visitor != nil {
		canDeferCache = !visitor.Preferences.CachedOnly && allCatalogRowsAllowUncached(rows, c, announces)
	}
	canDeferSeeders := filters.DeferCache && !sortingBySeeders
	allCache := !canDeferCache && (filters.CachedOnly || visitor != nil || sortingByCached)
	allSeeders := sortingBySeeders
	seederBudget := time.Duration(c.ResponseSeconds) * time.Second

	syncAvailability := func(target []store.CatalogRecord) (map[string]map[string]model.AIOAvailability, error) {
		hashes := make([]string, 0, len(target))
		records := make([]model.AIORecord, 0, len(target))
		for _, row := range target {
			if hashRE.MatchString(row.Hash) {
				hashes = append(hashes, row.Hash)
			}
			records = append(records, row.AIORecord)
		}
		slices.Sort(hashes)
		resource := "catalog:" + streamResourceKey(r, records) + ":" + fingerprint(strings.Join(hashes, ","))
		if visitor == nil {
			return s.availability(ctx, c, resource, hashes, "manual")
		}
		return s.publicAvailability(ctx, c, resource, hashes, filteredVisitor)
	}
	resolveSeeders := func(target []store.CatalogRecord, deferLookup bool) (map[string]model.CatalogSeeders, error) {
		if deferLookup {
			saved, _, e := s.savedCatalogSeeders(ctx, c, target, seederAcc)
			return saved, e
		}
		return s.resolveCatalogSeeders(ctx, c, target, seederAcc, seederBudget, nil)
	}

	var page []store.CatalogRecord
	var availability map[string]map[string]model.AIOAvailability
	var checking map[string]map[string]bool
	var seedersMap map[string]model.CatalogSeeders

	switch {
	case allSeeders && !allCache:
		// Resolve seeders for all candidates before sorting and paginating,
		// then evaluate (or defer) debrid availability only for the visible page.
		seedersMap, err = resolveSeeders(rows, false)
		if err != nil {
			return result, err
		}
		for _, row := range rows {
			if st, ok := seedersMap[row.OccurrenceID]; ok && st.State == "known" && st.Seeders != nil {
				rank := ranks[row.OccurrenceID]
				rank.seeders = cloneIntPtr(st.Seeders)
				ranks[row.OccurrenceID] = rank
			}
		}
		slices.SortStableFunc(rows, func(a, b store.CatalogRecord) int {
			return compareResults(ranks[a.OccurrenceID], ranks[b.OccurrenceID], rules)
		})
		result.Total = int64(len(rows))
		start := min(offset, len(rows))
		page = rows[start : start+min(limit, len(rows)-start)]
		if len(page) == 0 {
			return result, nil
		}
		if canDeferCache {
			availability, checking, err = s.savedCatalogAvailability(ctx, c, r, page, visitor)
		} else {
			availability, err = syncAvailability(page)
		}
		if err != nil {
			return result, err
		}

	case allCache && allSeeders:
		// Both debrid cache and tracker seeders are needed across every candidate;
		// run both evaluations concurrently before filtering, sorting and paginating.
		page = rows
		var availErr, seederErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			availability, availErr = syncAvailability(page)
		}()
		go func() {
			defer wg.Done()
			seedersMap, seederErr = resolveSeeders(page, false)
		}()
		wg.Wait()
		if availErr != nil {
			return result, availErr
		}
		if seederErr != nil {
			return result, seederErr
		}

	case allCache:
		// Debrid cache is needed across all rows, while seeders are only needed
		// for the surviving paginated page below.
		page = rows
		availability, err = syncAvailability(page)
		if err != nil {
			return result, err
		}

	default:
		// Neither debrid cache nor seeders affect global order; paginate first.
		result.Total = int64(len(rows))
		start := min(offset, len(rows))
		page = rows[start : start+min(limit, len(rows)-start)]
		if len(page) == 0 {
			return result, nil
		}
		if canDeferCache && canDeferSeeders {
			availability, checking, err = s.savedCatalogAvailability(ctx, c, r, page, visitor)
			if err != nil {
				return result, err
			}
			seedersMap, err = resolveSeeders(page, true)
			if err != nil {
				return result, err
			}
		} else {
			var availErr, seederErr error
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				if canDeferCache {
					availability, checking, availErr = s.savedCatalogAvailability(ctx, c, r, page, visitor)
				} else {
					availability, availErr = syncAvailability(page)
				}
			}()
			go func() {
				defer wg.Done()
				seedersMap, seederErr = resolveSeeders(page, canDeferSeeders)
			}()
			wg.Wait()
			if availErr != nil {
				return result, availErr
			}
			if seederErr != nil {
				return result, seederErr
			}
		}
	}

	if canDeferCache && (visitor == nil || !visitor.Preferences.SkipCacheCheck) && len(page) > 0 && len(availability) > 0 {
		pageHashes := make([]string, 0, len(page))
		pageRecords := make([]model.AIORecord, 0, len(page))
		for _, row := range page {
			if hashRE.MatchString(row.Hash) {
				pageHashes = append(pageHashes, row.Hash)
			}
			pageRecords = append(pageRecords, row.AIORecord)
		}
		if len(pageHashes) > 0 {
			s.scheduleAgingCacheRefresh(ctx, c, "catalog:"+streamResourceKey(r, pageRecords), pageHashes, availability, filteredVisitor, 0, "manual")
		}
	}

	rowByOccurrence := make(map[string]store.CatalogRecord, len(page))
	for _, row := range page {
		rowByOccurrence[row.OccurrenceID] = row
		languages := []string{}
		for _, language := range streamLanguages(row.AIORecord) {
			languages = append(languages, strings.ToUpper(language.code))
		}
		item := model.CatalogRelease{Fingerprint: row.Fingerprint, OccurrenceID: row.OccurrenceID, Provider: row.Provider, Title: row.Title, Size: max(0, row.Size), PublishedAt: row.PublishedAt, Languages: languages, Services: []model.CatalogAvailability{}}
		for _, service := range model.DebridServices() {
			states, enabled := availability[service]
			if !enabled {
				continue
			}
			observed, known := states[row.Hash]
			isChecking := !known && checking[service][row.Hash]
			if known && checking[service][row.Hash] {
				// An expired negative entry eligible for live recheck shows checking
				// so the download action updates once the fresh probe finishes.
				known = false
				isChecking = true
			}
			state, keep := evaluateCatalogAvailability(r, row, service, observed, known, isChecking, c, visitor, announces)
			if !keep {
				continue
			}
			item.Services = append(item.Services, state)
		}
		if visitor != nil {
			if len(item.Services) == 0 {
				continue
			}
			item.DownloadToken, err = s.sealPublicCatalogSource(workID, row)
			if err != nil {
				return result, err
			}
			item.Fingerprint = ""
		}
		item.ProviderName = names[row.Provider]
		if item.ProviderName == "" {
			item.ProviderName = row.Provider
		}
		presentation := row.AIORecord
		presentation.IdentificationType = r.Type
		item.Presentation = formatReleasePresentation(presentation, releaseBehavior(row.AIORecord, item.ProviderName))
		rank := ranks[row.OccurrenceID]
		rank.cached = 0
		for _, service := range item.Services {
			if service.State == "cached" {
				rank.cached = 2
				break
			}
			if service.State == "unknown" {
				rank.cached = 1
			}
		}
		if len(item.Services) == 0 {
			rank.cached = 1
		}
		if seedersMap != nil {
			if st, ok := seedersMap[row.OccurrenceID]; ok {
				copyState := st
				item.Seeders = &copyState
				if st.State == "known" && st.Seeders != nil {
					rank.seeders = cloneIntPtr(st.Seeders)
				}
			}
		}
		ranks[row.OccurrenceID] = rank
		if !filters.CachedOnly || slices.ContainsFunc(item.Services, func(service model.CatalogAvailability) bool { return service.State == "cached" }) {
			result.Items = append(result.Items, item)
		}
	}
	// Direct search is globally ordered in SQL before pagination unless all
	// candidates were loaded in memory for live seeder sorting.
	if sortInMemory {
		slices.SortStableFunc(result.Items, func(a, b model.CatalogRelease) int {
			return compareResults(ranks[a.OccurrenceID], ranks[b.OccurrenceID], rules)
		})
	}
	if allCache {
		result.Total = int64(len(result.Items))
		start := min(offset, len(result.Items))
		result.Items = result.Items[start : start+min(limit, len(result.Items)-start)]
		if !allSeeders && len(result.Items) > 0 {
			pageRows := make([]store.CatalogRecord, 0, len(result.Items))
			for _, item := range result.Items {
				if row, ok := rowByOccurrence[item.OccurrenceID]; ok {
					pageRows = append(pageRows, row)
				}
			}
			seedersMap, err = resolveSeeders(pageRows, canDeferSeeders)
			if err != nil {
				return result, err
			}
			for i := range result.Items {
				if st, ok := seedersMap[result.Items[i].OccurrenceID]; ok {
					copyState := st
					result.Items[i].Seeders = &copyState
				}
			}
		}
	}
	return result, nil
}

// A download is an explicit administrator action. Readiness checks use the
// providers' cached-only safeguards and never start a new uncached download.
func (s *Service) CatalogDownload(ctx context.Context, workID int64, input model.CatalogDownloadInput) (model.CatalogDownload, error) {
	if input.DownloadToken != "" {
		return model.CatalogDownload{}, model.ErrInvalid
	}
	return s.catalogDownload(ctx, workID, input, "", "", nil)
}

func (s *Service) catalogDownload(ctx context.Context, workID int64, input model.CatalogDownloadInput, operationID, expectedAccount string, visitor *PublicInstallation) (result model.CatalogDownload, downloadErr error) {
	if !model.IsDebridService(input.Service) || !store.ValidOccurrenceID(input.OccurrenceID) || input.Fingerprint == "" || len(input.Fingerprint) > 128 {
		return result, model.ErrInvalid
	}
	if input.PreparationID != "" {
		id, err := strconv.ParseInt(input.PreparationID, 10, 64)
		if input.AllowUncached || ((input.Service == "alldebrid" || input.Service == "torbox") && (err != nil || id < 0 || (input.Service == "alldebrid" && id == 0) || strconv.FormatInt(id, 10) != input.PreparationID)) || len(input.PreparationID) > 1024 {
			return result, model.ErrInvalid
		}
	}
	if err := s.acquireCapacity(ctx, &s.downloadSlots, "download_jobs", false); err != nil {
		return result, err
	}
	defer s.downloadSlots.release()
	title, r, id, rows, err := s.catalogDownloadContext(ctx, workID, input)
	if err != nil {
		return result, err
	}
	var selected *store.CatalogRecord
	for i := range rows {
		if rows[i].OccurrenceID == input.OccurrenceID {
			selected = &rows[i]
			break
		}
	}
	if selected == nil || !hashRE.MatchString(selected.Hash) || !MatchesEpisode(selected.AIORecord, ParseRelease(selected.Title), r) {
		return result, model.ErrNotFound
	}
	if input.Fingerprint != selected.Fingerprint {
		return result, model.ErrConflict
	}
	lock := "catalog-download:" + input.Service + ":" + selected.OccurrenceID
	trigger := "manual"
	if visitor != nil {
		feature := "browse"
		if workID == 0 {
			feature = "search"
		}
		if _, err = s.PublicCatalogAccess(ctx, visitor, feature); err != nil {
			return result, err
		}
		if visitor.Services[input.Service] == "" || !AllowsInstallation(visitor.Preferences, selected.Provider, input.Service, r.Type) {
			return result, ErrAuth
		}
		lock = "public-" + lock + ":" + fingerprint(visitor.Services[input.Service])
		trigger = "public"
	}
	release, locked, err := s.DB.AIOLock(ctx, lock)
	if err != nil {
		return result, err
	}
	if !locked {
		return result, model.ErrBusy
	}
	defer release()
	var h *operationHistory
	if operationID != "" {
		run, e := s.DB.ResumeDownloadOperation(ctx, operationID)
		err = e
		h = &operationHistory{service: s, run: run}
	} else {
		h, err = s.beginOperation(ctx, "download", input.Service, trigger, r.Type+":"+id, lock)
	}
	if err != nil {
		return result, err
	}
	result.OperationID = h.run.ID
	result.Service = input.Service
	defer func() {
		if errors.Is(downloadErr, ErrPending) {
			h.run.Processed = 1
			h.run.Phase = "waiting"
			h.finish(ctx, nil)
		} else {
			h.finish(ctx, downloadErr)
		}
	}()
	config, err := s.DB.AIOConfigCached(ctx)
	if err != nil {
		return result, err
	}
	var key string
	if visitor != nil {
		key = visitor.Services[input.Service]
	} else {
		secret := config.DebridSecret(input.Service)
		key, err = s.key(ctx, secret)
		if err != nil {
			return result, err
		}
	}
	if expectedAccount != "" && fingerprint(key) != expectedAccount {
		return result, model.ErrConflict
	}
	continuation := model.OperationDownload{WorkID: workID, Input: input, Account: fingerprint(key)}
	if visitor == nil {
		if err = s.DB.SaveOperationDownload(ctx, result.OperationID, continuation); err != nil {
			return result, err
		}
	}
	h.checkpoint(ctx, "download")
	var archive preparedArchive
	policy := playbackPolicy{SelectionFile: input.File, AllFiles: input.AllFiles, CachedOnly: !input.AllowUncached, Fingerprint: input.Fingerprint, Account: fingerprint(key), PreparationID: input.PreparationID, PreparedID: &result.PreparationID, Archive: &archive}
	if workID == 0 {
		policy.RawOccurrence = selected.OccurrenceID
	}
	if visitor != nil {
		policy.Preferences = &visitor.Preferences
	}
	var knownFiles []model.AIOFile
	if isMultiFileResourceType(title.Type) && input.PreparationID == "" && !input.AllowUncached {
		observed, e := s.DB.SharedAvailability(ctx, input.Service, []string{selected.Hash}, time.Now().Add(-time.Duration(config.CacheMinutes)*time.Minute))
		if e != nil {
			return result, e
		}
		if len(observed) == 1 && observed[0].Cached {
			knownFiles = resourceDownloadFiles(observed[0].Files, r)
			if input.File == "" && !input.AllFiles && len(knownFiles) > 1 {
				result.Files = knownFiles
				result.Status = "pending"
				return result, ErrPending
			}
			if input.AllFiles && input.Service != "torbox" && len(knownFiles) > model.MaxCatalogArchiveFiles {
				return result, ErrArchiveTooManyFiles
			}
		}
	}
	result.URL, downloadErr = s.playbackWithPolicy(withProviderHistory(ctx, h), input.Service, selected.Provider, selected.SourceID, r.Type, id, visitor, policy)
	if visitor == nil && result.PreparationID != "" {
		continuation.Input.PreparationID = result.PreparationID
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		err = s.DB.SaveOperationDownload(saveCtx, result.OperationID, continuation)
		cancel()
		if err != nil {
			return result, err
		}
	}
	result.Status = "ready"
	if errors.Is(downloadErr, ErrPending) {
		result.Status = "pending"
		var choice *bookFileChoice
		if errors.As(downloadErr, &choice) {
			result.Files = choice.Files
		}
		return result, downloadErr
	}
	if downloadErr == nil {
		h.run.Processed = 1
		h.run.Phase = "ready"
		result.MediaType = model.NormalizeVirusTotalCategory(title.Type)
		result.Account = fingerprint(key)
		if archive.Native || len(archive.Entries) > 0 {
			result.Archive = true
			result.FileCount = archive.FileCount
			result.Size = archive.TotalSize
			result.Filename = archiveFilename(selected.Title)
			result.ReleaseKey = strings.ToLower(selected.Hash) + ":archive"
			result.ArchiveEntries = archive.Entries
			result.PreparationID = ""
			return result, nil
		}
		chosenPath := input.File
		if chosenPath != "" {
			for _, f := range knownFiles {
				if f.Path == chosenPath && f.Size > 0 {
					result.Size = f.Size
					break
				}
			}
			result.Filename = path.Base(strings.ReplaceAll(chosenPath, "\\", "/"))
		} else if len(knownFiles) == 1 {
			chosenPath = knownFiles[0].Path
			result.Filename = path.Base(strings.ReplaceAll(knownFiles[0].Path, "\\", "/"))
			if knownFiles[0].Size > 0 {
				result.Size = knownFiles[0].Size
			}
		}
		if result.Filename == "" || result.Filename == "." || result.Filename == "/" {
			if parsed, pErr := url.Parse(result.URL); pErr == nil {
				base := path.Base(parsed.Path)
				if decoded, dErr := url.PathUnescape(base); dErr == nil && decoded != "" {
					base = decoded
				}
				if base != "" && base != "." && base != "/" {
					result.Filename = base
				}
			}
		}
		if result.Filename == "" {
			result.Filename = selected.Title
		}
		hasEpisode := (r.Season != nil && *r.Season > 0) || (r.Episode != nil && *r.Episode > 0)
		if result.Size == 0 && len(knownFiles) == 0 && selected.Size > 0 && !hasEpisode {
			result.Size = selected.Size
		}
		if chosenPath != "" {
			result.ReleaseKey = strings.ToLower(selected.Hash) + ":" + path.Clean(strings.ReplaceAll(chosenPath, "\\", "/"))
		} else if hasEpisode {
			seasonNum, episodeNum := 0, 0
			if r.Season != nil {
				seasonNum = *r.Season
			}
			if r.Episode != nil {
				episodeNum = *r.Episode
			}
			result.ReleaseKey = strings.ToLower(selected.Hash) + ":s" + strconv.Itoa(seasonNum) + "e" + strconv.Itoa(episodeNum) + ":" + result.Filename
		} else {
			result.ReleaseKey = strings.ToLower(selected.Hash) + ":" + result.Filename
		}
	}
	result.PreparationID = ""
	return result, downloadErr
}

func (s *Service) retireUnavailableOperationDownload(ctx context.Context, operationID string, err error) {
	if operationID != "" && (errors.Is(err, model.ErrNotFound) || errors.Is(err, model.ErrConflict)) {
		final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = s.DB.UnavailableOperationDownload(final, operationID)
	}
}

// Following a saved preparation never starts an uncached download. It also
// cannot reuse an object ID after the administrator changes provider accounts.
func (s *Service) CheckOperationDownload(ctx context.Context, id string, selectedFiles ...string) (model.CatalogDownload, error) {
	file := ""
	if len(selectedFiles) > 0 {
		file = selectedFiles[0]
	}
	return s.CheckOperationDownloadSelection(ctx, id, file, nil)
}

// CheckOperationDownloadSelection continues a saved download preparation while
// allowing callers to switch between a single file, all files as an archive, or
// clearing a prior archive selection back to file choice (allFiles = false).
func (s *Service) CheckOperationDownloadSelection(ctx context.Context, id, file string, allFiles *bool) (result model.CatalogDownload, checkErr error) {
	if file != "" && allFiles != nil && *allFiles {
		return model.CatalogDownload{}, model.ErrInvalid
	}
	if len(file) > 4096 {
		return model.CatalogDownload{}, model.ErrInvalid
	}
	defer func() {
		s.retireUnavailableOperationDownload(ctx, id, checkErr)
	}()
	saved, err := s.DB.OperationDownload(ctx, id)
	if err != nil {
		return model.CatalogDownload{}, err
	}
	config, err := s.DB.AIOConfigCached(ctx)
	if err != nil {
		return model.CatalogDownload{}, err
	}
	secret := config.DebridSecret(saved.Input.Service)
	key, err := s.key(ctx, secret)
	if err != nil {
		return model.CatalogDownload{}, err
	}
	if key == "" || fingerprint(key) != saved.Account {
		return model.CatalogDownload{}, model.ErrConflict
	}
	if file != "" {
		saved.Input.File = file
		saved.Input.AllFiles = false
	} else if allFiles != nil {
		saved.Input.AllFiles = *allFiles
		saved.Input.File = ""
	}
	saved.Input.AllowUncached = false
	return s.catalogDownload(ctx, saved.WorkID, saved.Input, id, saved.Account, nil)
}
