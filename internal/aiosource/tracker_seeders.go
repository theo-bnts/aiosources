package aiosource

import (
	"context"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/trackers"
)

const (
	trackerSeederCacheTTL         = 10 * time.Minute
	trackerSeederUnknownTTL       = 5 * time.Minute
	trackerUnsupportedTTL         = 6 * time.Hour
	maxLiveSeederScrapeHashes     = 1000
	maxDirectSeederSortCandidates = 500
	maxSingleHashScrapeHashes     = 25
	maxVisitorSeederEntries       = 4096
	maxTrackerCapEntries          = 1024
	publicTrackerTimeout          = 2500 * time.Millisecond
	privateTrackerTimeout         = 4 * time.Second
	trackerConcurrencyLimit       = 8
)

type trackerCapability struct {
	unsupportedUntil time.Time
	singleHashUntil  time.Time
}

type visitorSeederEntry struct {
	generation int64
	seeders    *int
	leechers   *int
	checkedAt  time.Time
}

type seederWaiter struct {
	done   chan struct{}
	result model.CatalogSeeders
}

// seederAccess captures which tracker announce credentials a request may use
// and whether private scrape results may read/write the shared instance cache.
// Personal visitor announces stay strictly in memory and never read or write
// administrator-scoped rows in PostgreSQL.
type seederAccess struct {
	announces        map[string]string
	persistPrivateDB bool
}

func (a *seederAccess) close() {
	if a != nil {
		clear(a.announces)
	}
}

func seederTTLs(c model.AIOConfig) (time.Duration, time.Duration) {
	known := trackerSeederCacheTTL
	if c.CacheMinutes > 0 {
		if configured := time.Duration(c.CacheMinutes) * time.Minute; configured < known {
			known = configured
		}
	}
	unknown := trackerSeederUnknownTTL
	if known < unknown {
		unknown = known
	}
	return known, unknown
}

func intPtr(v int) *int {
	return &v
}

func cloneIntPtr(v *int) *int {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func catalogSeedersFromCounts(seeders, leechers *int) model.CatalogSeeders {
	if seeders == nil {
		return model.CatalogSeeders{State: "unknown"}
	}
	return model.CatalogSeeders{
		State:    "known",
		Seeders:  cloneIntPtr(seeders),
		Leechers: cloneIntPtr(leechers),
	}
}

func privateSeederScope(provider, announceURL string) string {
	return "private:" + provider + ":" + fingerprint(announceURL)
}

func (s *Service) trackerIPAllowed(ip netip.Addr) bool {
	if s != nil && s.trackerAllowIP != nil {
		return s.trackerAllowIP(ip)
	}
	return outbound.AllowPublicIP(ip)
}

func (s *Service) publicTrackers() []string {
	if s == nil {
		return nil
	}
	return slices.Clone(s.PublicTrackers)
}

// A nil access disables both cached counts and live lookups, including public trackers.
func (s *Service) catalogSeederAccess(ctx context.Context, c model.AIOConfig, visitor *PublicInstallation, rows []store.CatalogRecord, skip bool) (*seederAccess, error) {
	if skip || len(rows) == 0 {
		return nil, nil
	}
	providers := make(map[string]bool, len(rows))
	for _, row := range rows {
		providers[row.Provider] = true
	}
	return s.resolveSeederAccess(ctx, c, visitor, providers)
}

// resolveSeederAccess resolves only the announce credentials permitted for the
// caller. When providers is non-empty, only those private sources are resolved.
// Invalid or rotated secrets skip that provider cleanly instead of failing Search.
func (s *Service) resolveSeederAccess(ctx context.Context, c model.AIOConfig, visitor *PublicInstallation, providers map[string]bool) (*seederAccess, error) {
	resolveInstance := func() *seederAccess {
		announces := map[string]string{}
		for id, tracker := range c.Trackers {
			if !tracker.Private || tracker.AnnounceSecret == "" {
				continue
			}
			if len(providers) > 0 && !providers[id] {
				continue
			}
			value, err := s.trackerAnnounce(ctx, tracker)
			if err != nil || value == "" {
				continue
			}
			announces[id] = value
		}
		return &seederAccess{announces: announces, persistPrivateDB: true}
	}
	if visitor == nil {
		return resolveInstance(), nil
	}
	var access model.PublicAccess
	var err error
	if visitor.Trusted == nil {
		access, err = s.DB.PublicAccessCached(ctx)
		if err != nil {
			return nil, err
		}
		if !access.Enabled || access.Generation != visitor.Generation {
			return nil, outbound.ErrAuth
		}
	} else {
		access, err = s.visitorCredentialAccess(ctx, visitor)
		if err != nil {
			return nil, err
		}
	}
	if access.UseInstanceAnnounces {
		return resolveInstance(), nil
	}
	if len(visitor.Announces) == 0 {
		return &seederAccess{announces: map[string]string{}, persistPrivateDB: false}, nil
	}
	if !validPublicAnnounces(visitor.Announces) {
		return nil, outbound.ErrAuth
	}
	filtered := s.filterPersonalAnnounces(c, visitor.Announces)
	if len(providers) > 0 {
		for id := range filtered {
			if !providers[id] {
				delete(filtered, id)
			}
		}
	}
	return &seederAccess{announces: filtered, persistPrivateDB: false}, nil
}

// dbSeederScopes builds the provider -> scope map safe to pass to SQL queries.
// Private scopes are included ONLY when the caller is authorized for instance
// announces; personal visitor announces are never queried from PostgreSQL.
func dbSeederScopes(c model.AIOConfig, access *seederAccess) map[string]string {
	scopes := map[string]string{}
	for id, tracker := range c.Trackers {
		if !tracker.Private {
			scopes[id] = "public"
		}
	}
	if access != nil && access.persistPrivateDB {
		for id, announce := range access.announces {
			if announce == "" {
				continue
			}
			if tracker, configured := c.Trackers[id]; !configured || tracker.Private {
				scopes[id] = privateSeederScope(id, announce)
			}
		}
	}
	return scopes
}

func (s *Service) isTrackerScopeUnsupported(scope string, now time.Time) bool {
	s.trackerCapsMu.Lock()
	defer s.trackerCapsMu.Unlock()
	if s.trackerCaps == nil {
		return false
	}
	capEntry, ok := s.trackerCaps[scope]
	return ok && now.Before(capEntry.unsupportedUntil)
}

func (s *Service) isTrackerScopeSingleHash(scope string, now time.Time) bool {
	s.trackerCapsMu.Lock()
	defer s.trackerCapsMu.Unlock()
	if s.trackerCaps == nil {
		return false
	}
	capEntry, ok := s.trackerCaps[scope]
	return ok && now.Before(capEntry.singleHashUntil)
}

func (s *Service) setTrackerCapability(scope string, unsupported, singleHash bool, now time.Time) {
	s.trackerCapsMu.Lock()
	defer s.trackerCapsMu.Unlock()
	if s.trackerCaps == nil {
		s.trackerCaps = map[string]trackerCapability{}
	}
	if len(s.trackerCaps) >= maxTrackerCapEntries {
		for k, v := range s.trackerCaps {
			if !now.Before(v.unsupportedUntil) && !now.Before(v.singleHashUntil) {
				delete(s.trackerCaps, k)
			}
		}
		if len(s.trackerCaps) >= maxTrackerCapEntries {
			clear(s.trackerCaps)
		}
	}
	entry := s.trackerCaps[scope]
	if unsupported {
		entry.unsupportedUntil = now.Add(trackerUnsupportedTTL)
	}
	if singleHash {
		entry.singleHashUntil = now.Add(trackerUnsupportedTTL)
	}
	s.trackerCaps[scope] = entry
}

func (s *Service) seederTargetForRow(ctx context.Context, c model.AIOConfig, row store.CatalogRecord, access *seederAccess, now time.Time) (scope string, public bool, announce string, scrapeable bool) {
	if !model.ValidInfoHash(row.Hash) {
		return "", false, "", false
	}
	tracker, configured := c.Trackers[row.Provider]
	if configured && !tracker.Private {
		if len(s.PublicTrackers) == 0 {
			return "public", true, "", false
		}
		return "public", true, "", true
	}
	if access == nil {
		return "", false, "", false
	}
	announce = access.announces[row.Provider]
	if announce == "" {
		return "", false, "", false
	}
	scope = privateSeederScope(row.Provider, announce)
	if !trackers.SupportsScrape(ctx, s.Network, "source:"+row.Provider, announce) {
		return scope, false, announce, false
	}
	if s.isTrackerScopeUnsupported(scope, now) {
		return scope, false, announce, false
	}
	return scope, false, announce, true
}

func (s *Service) getVisitorSeeder(scope, hash string, generation int64, now time.Time, knownTTL, unknownTTL time.Duration) (model.CatalogSeeders, bool) {
	key := scope + "\x00" + hash
	s.visitorSeedersMu.Lock()
	defer s.visitorSeedersMu.Unlock()
	if s.visitorSeeders == nil {
		return model.CatalogSeeders{}, false
	}
	entry, ok := s.visitorSeeders[key]
	if !ok || entry.generation != generation || now.Before(entry.checkedAt) {
		return model.CatalogSeeders{}, false
	}
	ttl := knownTTL
	if entry.seeders == nil {
		ttl = unknownTTL
	}
	if now.Sub(entry.checkedAt) >= ttl {
		delete(s.visitorSeeders, key)
		return model.CatalogSeeders{}, false
	}
	return catalogSeedersFromCounts(entry.seeders, entry.leechers), true
}

func (s *Service) putVisitorSeeders(scope string, entries map[string]model.CatalogSeeders, generation int64, now time.Time, knownTTL time.Duration) {
	if len(entries) == 0 {
		return
	}
	s.visitorSeedersMu.Lock()
	defer s.visitorSeedersMu.Unlock()
	if s.visitorSeeders == nil {
		s.visitorSeeders = map[string]visitorSeederEntry{}
	}
	if len(s.visitorSeeders)+len(entries) > maxVisitorSeederEntries {
		cutoff := now.Add(-knownTTL)
		for k, v := range s.visitorSeeders {
			if v.generation != generation || v.checkedAt.Before(cutoff) {
				delete(s.visitorSeeders, k)
			}
		}
		if len(s.visitorSeeders)+len(entries) > maxVisitorSeederEntries {
			// Evict oldest entries to enforce the hard upper bound.
			type kv struct {
				key       string
				checkedAt time.Time
			}
			all := make([]kv, 0, len(s.visitorSeeders))
			for k, v := range s.visitorSeeders {
				all = append(all, kv{key: k, checkedAt: v.checkedAt})
			}
			sort.Slice(all, func(i, j int) bool { return all[i].checkedAt.Before(all[j].checkedAt) })
			evict := len(s.visitorSeeders) + len(entries) - maxVisitorSeederEntries
			for i := 0; i < evict && i < len(all); i++ {
				delete(s.visitorSeeders, all[i].key)
			}
		}
	}
	for hash, item := range entries {
		var seeders, leechers *int
		if item.State == "known" && item.Seeders != nil {
			seeders = cloneIntPtr(item.Seeders)
			leechers = cloneIntPtr(item.Leechers)
		}
		s.visitorSeeders[scope+"\x00"+hash] = visitorSeederEntry{
			generation: generation,
			seeders:    seeders,
			leechers:   leechers,
			checkedAt:  now,
		}
	}
}

func (s *Service) clearVisitorSeeders() {
	s.visitorSeedersMu.Lock()
	clear(s.visitorSeeders)
	s.visitorSeedersMu.Unlock()
	s.trackerCapsMu.Lock()
	clear(s.trackerCaps)
	s.trackerCapsMu.Unlock()
}

type seederRowPlan struct {
	row        store.CatalogRecord
	hash       string
	scope      string
	public     bool
	announce   string
	scrapeable bool
}

// savedCatalogSeeders returns current seeder states from cache without making
// any network requests. Uncached scrapeable rows are returned as "checking"
// when deferring, or listed in missing for immediate resolution.
func (s *Service) savedCatalogSeeders(
	ctx context.Context,
	c model.AIOConfig,
	rows []store.CatalogRecord,
	access *seederAccess,
) (map[string]model.CatalogSeeders, []seederRowPlan, error) {
	states := make(map[string]model.CatalogSeeders, len(rows))
	if len(rows) == 0 {
		return states, nil, nil
	}
	now := time.Now()
	knownTTL, unknownTTL := seederTTLs(c)
	after := now.Add(-knownTTL)
	unknownAfter := now.Add(-unknownTTL)

	dbRequests := map[string][]string{}
	dbSeen := map[string]map[string]bool{}
	plans := make([]seederRowPlan, 0, len(rows))
	needGeneration := false

	for _, row := range rows {
		hash := strings.ToLower(row.Hash)
		scope, public, announce, scrapeable := s.seederTargetForRow(ctx, c, row, access, now)
		if scope == "" {
			states[row.OccurrenceID] = model.CatalogSeeders{State: "unknown"}
			continue
		}
		plan := seederRowPlan{
			row:        row,
			hash:       hash,
			scope:      scope,
			public:     public,
			announce:   announce,
			scrapeable: scrapeable,
		}
		plans = append(plans, plan)
		if public || (access != nil && access.persistPrivateDB) {
			if dbSeen[scope] == nil {
				dbSeen[scope] = map[string]bool{}
			}
			if !dbSeen[scope][hash] {
				dbSeen[scope][hash] = true
				dbRequests[scope] = append(dbRequests[scope], hash)
			}
		} else {
			needGeneration = true
		}
	}

	var dbRows map[string]map[string]model.TrackerSeeder
	var err error
	if len(dbRequests) > 0 {
		dbRows, err = s.DB.TrackerSeedersByScope(ctx, dbRequests, after)
		if err != nil {
			return nil, nil, err
		}
	}
	var generation int64
	if needGeneration {
		generation, err = s.DB.AIOCacheGeneration(ctx)
		if err != nil {
			return nil, nil, err
		}
	}

	missing := make([]seederRowPlan, 0)
	for _, plan := range plans {
		if plan.public || (access != nil && access.persistPrivateDB) {
			if perScope := dbRows[plan.scope]; perScope != nil {
				if obs, ok := perScope[plan.hash]; ok {
					if obs.Seeders != nil || obs.CheckedAt.After(unknownAfter) {
						states[plan.row.OccurrenceID] = catalogSeedersFromCounts(obs.Seeders, obs.Leechers)
						continue
					}
				}
			}
		} else {
			if obs, ok := s.getVisitorSeeder(plan.scope, plan.hash, generation, now, knownTTL, unknownTTL); ok {
				states[plan.row.OccurrenceID] = obs
				continue
			}
		}
		if !plan.scrapeable {
			states[plan.row.OccurrenceID] = model.CatalogSeeders{State: "unknown"}
			continue
		}
		states[plan.row.OccurrenceID] = model.CatalogSeeders{State: "checking"}
		missing = append(missing, plan)
	}
	return states, missing, nil
}

type seederScrapeGroup struct {
	scope    string
	provider string
	public   bool
	announce string
	hashes   []string
	byHash   map[string][]string // hash -> occurrence IDs
}

// resolveCatalogSeeders resolves fresh tracker seeder counts for rows, reading
// cache first and scraping missing hashes concurrently across trackers. When
// onUpdate is provided, each completed batch streams immediately.
func (s *Service) resolveCatalogSeeders(
	ctx context.Context,
	c model.AIOConfig,
	rows []store.CatalogRecord,
	access *seederAccess,
	budget time.Duration,
	onUpdate func([]model.CatalogReleaseSeeders),
) (map[string]model.CatalogSeeders, error) {
	states, missing, err := s.savedCatalogSeeders(ctx, c, rows, access)
	if err != nil {
		return nil, err
	}
	if onUpdate != nil {
		initial := make([]model.CatalogReleaseSeeders, 0, len(rows))
		for _, row := range rows {
			st := states[row.OccurrenceID]
			if st.State != "checking" {
				initial = append(initial, model.CatalogReleaseSeeders{
					OccurrenceID: row.OccurrenceID,
					Seeders:      st,
				})
			}
		}
		if len(initial) > 0 {
			onUpdate(initial)
		}
	}
	if len(missing) == 0 {
		return states, nil
	}

	generation, err := s.DB.AIOCacheGeneration(ctx)
	if err != nil {
		return nil, err
	}
	knownTTL, _ := seederTTLs(c)

	// Group missing rows by scrape scope, capping total live-scraped hashes.
	groups := map[string]*seederScrapeGroup{}
	groupOrder := make([]string, 0)
	uniqueCount := 0
	cappedOccurrences := make([]string, 0)

	for _, plan := range missing {
		g := groups[plan.scope]
		if g == nil {
			g = &seederScrapeGroup{
				scope:    plan.scope,
				provider: plan.row.Provider,
				public:   plan.public,
				announce: plan.announce,
				byHash:   map[string][]string{},
			}
			groups[plan.scope] = g
			groupOrder = append(groupOrder, plan.scope)
		}
		if _, exists := g.byHash[plan.hash]; !exists {
			if uniqueCount >= maxLiveSeederScrapeHashes {
				cappedOccurrences = append(cappedOccurrences, plan.row.OccurrenceID)
				continue
			}
			uniqueCount++
			g.hashes = append(g.hashes, plan.hash)
		}
		g.byHash[plan.hash] = append(g.byHash[plan.hash], plan.row.OccurrenceID)
	}
	if len(cappedOccurrences) > 0 {
		updates := make([]model.CatalogReleaseSeeders, 0, len(cappedOccurrences))
		for _, occID := range cappedOccurrences {
			unknown := model.CatalogSeeders{State: "unknown"}
			states[occID] = unknown
			updates = append(updates, model.CatalogReleaseSeeders{OccurrenceID: occID, Seeders: unknown})
		}
		if onUpdate != nil {
			onUpdate(updates)
		}
	}

	workCtx := ctx
	var cancel context.CancelFunc
	if budget > 0 {
		workCtx, cancel = responseWorkContext(ctx, budget)
		defer cancel()
	}

	var mu sync.Mutex
	recordBatch := func(g *seederScrapeGroup, batch map[string]model.CatalogSeeders) {
		if len(batch) == 0 {
			return
		}
		updates := make([]model.CatalogReleaseSeeders, 0, len(batch))
		mu.Lock()
		for hash, st := range batch {
			for _, occID := range g.byHash[hash] {
				states[occID] = st
				updates = append(updates, model.CatalogReleaseSeeders{
					OccurrenceID: occID,
					Seeders:      st,
				})
			}
		}
		mu.Unlock()
		if onUpdate != nil && len(updates) > 0 {
			onUpdate(updates)
		}
	}

	var wg sync.WaitGroup
	for _, scopeKey := range groupOrder {
		g := groups[scopeKey]
		if len(g.hashes) == 0 {
			continue
		}
		wg.Add(1)
		go func(g *seederScrapeGroup) {
			defer wg.Done()
			s.scrapeSeederGroup(workCtx, g, access != nil && access.persistPrivateDB, generation, knownTTL, func(batch map[string]model.CatalogSeeders) {
				recordBatch(g, batch)
			})
		}(g)
	}
	wg.Wait()

	// Settle any still-checking occurrences (for example if budget expired) to unknown.
	remaining := make([]model.CatalogReleaseSeeders, 0)
	mu.Lock()
	for _, plan := range missing {
		if states[plan.row.OccurrenceID].State == "checking" {
			unknown := model.CatalogSeeders{State: "unknown"}
			states[plan.row.OccurrenceID] = unknown
			remaining = append(remaining, model.CatalogReleaseSeeders{
				OccurrenceID: plan.row.OccurrenceID,
				Seeders:      unknown,
			})
		}
	}
	mu.Unlock()
	if onUpdate != nil && len(remaining) > 0 {
		onUpdate(remaining)
	}
	return states, nil
}

func (s *Service) acquireSeederSlot(ctx context.Context) bool {
	if s.seederSem == nil {
		return true
	}
	select {
	case s.seederSem <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *Service) releaseSeederSlot() {
	if s.seederSem != nil {
		<-s.seederSem
	}
}

func (s *Service) scrapeSeederGroup(
	ctx context.Context,
	g *seederScrapeGroup,
	persistPrivateDB bool,
	generation int64,
	knownTTL time.Duration,
	emit func(map[string]model.CatalogSeeders),
) {
	// Deduplicate hashes already being scraped concurrently for this same scope.
	toScrape := make([]string, 0, len(g.hashes))
	ownWaiters := map[string]*seederWaiter{}
	existingWaiters := map[string]*seederWaiter{}

	s.seederFlightsMu.Lock()
	if s.seederFlights == nil {
		s.seederFlights = map[string]*seederWaiter{}
	}
	for _, hash := range g.hashes {
		key := g.scope + "\x00" + hash
		if w, active := s.seederFlights[key]; active {
			existingWaiters[hash] = w
		} else {
			w := &seederWaiter{done: make(chan struct{}), result: model.CatalogSeeders{State: "unknown"}}
			s.seederFlights[key] = w
			ownWaiters[hash] = w
			toScrape = append(toScrape, hash)
		}
	}
	s.seederFlightsMu.Unlock()

	var waiterWg sync.WaitGroup
	if len(existingWaiters) > 0 {
		waiterWg.Add(1)
		go func() {
			defer waiterWg.Done()
			batch := make(map[string]model.CatalogSeeders, len(existingWaiters))
			for hash, w := range existingWaiters {
				select {
				case <-w.done:
					batch[hash] = w.result
				case <-ctx.Done():
					batch[hash] = model.CatalogSeeders{State: "unknown"}
				}
			}
			emit(batch)
		}()
	}

	completeHashes := func(results map[string]model.CatalogSeeders) {
		if len(results) == 0 {
			return
		}
		s.seederFlightsMu.Lock()
		for hash, res := range results {
			if w, ok := ownWaiters[hash]; ok {
				w.result = res
				delete(ownWaiters, hash)
				delete(s.seederFlights, g.scope+"\x00"+hash)
				close(w.done)
			}
		}
		s.seederFlightsMu.Unlock()
	}

	defer func() {
		if len(ownWaiters) == 0 {
			return
		}
		s.seederFlightsMu.Lock()
		for hash, w := range ownWaiters {
			delete(s.seederFlights, g.scope+"\x00"+hash)
			close(w.done)
		}
		clear(ownWaiters)
		s.seederFlightsMu.Unlock()
	}()

	if len(toScrape) > 0 {
		persistAndEmit := func(chunkResults map[string]model.CatalogSeeders, shouldPersist bool) {
			completeHashes(chunkResults)
			if shouldPersist && len(chunkResults) > 0 {
				now := time.Now()
				if g.public || persistPrivateDB {
					dbItems := make([]model.TrackerSeeder, 0, len(chunkResults))
					for hash, st := range chunkResults {
						var seeders, leechers *int
						if st.State == "known" && st.Seeders != nil {
							seeders = cloneIntPtr(st.Seeders)
							leechers = cloneIntPtr(st.Leechers)
						}
						dbItems = append(dbItems, model.TrackerSeeder{
							Generation: generation,
							Scope:      g.scope,
							Hash:       hash,
							Seeders:    seeders,
							Leechers:   leechers,
							CheckedAt:  now,
						})
					}
					baseCtx := s.ctx
					if baseCtx == nil {
						baseCtx = context.Background()
					}
					saveCtx, cancelSave := context.WithTimeout(context.WithoutCancel(baseCtx), 5*time.Second)
					_ = s.DB.SaveTrackerSeedersBatch(saveCtx, dbItems)
					cancelSave()
				} else {
					s.putVisitorSeeders(g.scope, chunkResults, generation, now, knownTTL)
				}
			}
			emit(chunkResults)
		}

		if g.public {
			s.scrapePublicHashes(ctx, toScrape, persistAndEmit)
		} else {
			s.scrapePrivateHashes(ctx, g.scope, g.provider, g.announce, toScrape, persistAndEmit)
		}
	}

	waiterWg.Wait()
}

func (s *Service) scrapePublicHashes(
	ctx context.Context,
	hashes []string,
	onChunk func(map[string]model.CatalogSeeders, bool),
) {
	endpoints := s.publicTrackers()
	if len(endpoints) == 0 {
		unknown := make(map[string]model.CatalogSeeders, len(hashes))
		for _, h := range hashes {
			unknown[h] = model.CatalogSeeders{State: "unknown"}
		}
		onChunk(unknown, false)
		return
	}

	client := s.TrackerHTTP
	if client == nil {
		client = trackers.NewHTTPClient(s.Network, s.trackerIPAllowed)
	}
	target := "source:public-trackers"

	var chunkWg sync.WaitGroup
	// Allow up to 2 chunks of 40 hashes concurrently per public group.
	chunkGate := make(chan struct{}, 2)

chunkLoop:
	for start := 0; start < len(hashes); start += trackers.HTTPBatchSize {
		if ctx.Err() != nil {
			break
		}
		end := min(start+trackers.HTTPBatchSize, len(hashes))
		chunk := hashes[start:end]
		select {
		case chunkGate <- struct{}{}:
		case <-ctx.Done():
			break chunkLoop
		}
		chunkWg.Add(1)
		go func(chunk []string) {
			defer chunkWg.Done()
			defer func() { <-chunkGate }()

			chunkCtx, cancelChunk := context.WithTimeout(ctx, publicTrackerTimeout)
			defer cancelChunk()

			var resMu sync.Mutex
			best := make(map[string]trackers.Entry, len(chunk))
			anyResponded := false

			var trWg sync.WaitGroup
			for _, trackerURL := range endpoints {
				trWg.Add(1)
				go func(trackerURL string) {
					defer trWg.Done()
					if !s.acquireSeederSlot(chunkCtx) {
						return
					}
					defer s.releaseSeederSlot()

					var entries map[string]trackers.Entry
					var ok bool
					if strings.HasPrefix(trackerURL, "udp://") {
						entries, ok = trackers.ScrapeUDP(chunkCtx, s.Network, s.trackerIPAllowed, target, trackerURL, chunk)
					} else {
						entries, ok = trackers.ScrapeHTTP(chunkCtx, client, target, trackerURL, chunk)
					}
					if !ok {
						return
					}
					resMu.Lock()
					anyResponded = true
					for h, entry := range entries {
						prev, exists := best[h]
						if !exists || entry.Seeders > prev.Seeders || (entry.Seeders == prev.Seeders && entry.Leechers > prev.Leechers) {
							best[h] = entry
						}
					}
					resMu.Unlock()
				}(trackerURL)
			}
			trWg.Wait()

			results := make(map[string]model.CatalogSeeders, len(chunk))
			for _, h := range chunk {
				if entry, ok := best[h]; ok {
					var leechers *int
					if entry.HasLeechers {
						leechers = intPtr(entry.Leechers)
					}
					results[h] = model.CatalogSeeders{
						State:    "known",
						Seeders:  intPtr(entry.Seeders),
						Leechers: leechers,
					}
				} else {
					results[h] = model.CatalogSeeders{State: "unknown"}
				}
			}
			// Persist when at least one tracker responded or the per-tracker timeout
			// elapsed without caller cancellation.
			onChunk(results, anyResponded || ctx.Err() == nil)
		}(chunk)
	}
	chunkWg.Wait()
}

func catalogSeedersFromEntry(entry trackers.Entry) model.CatalogSeeders {
	var leechers *int
	if entry.HasLeechers {
		leechers = intPtr(entry.Leechers)
	}
	return model.CatalogSeeders{
		State:    "known",
		Seeders:  intPtr(entry.Seeders),
		Leechers: leechers,
	}
}

func unknownSeedersMap(hashes []string) map[string]model.CatalogSeeders {
	out := make(map[string]model.CatalogSeeders, len(hashes))
	for _, h := range hashes {
		out[h] = model.CatalogSeeders{State: "unknown"}
	}
	return out
}

func chunkSeedersFromEntries(hashes []string, entries map[string]trackers.Entry) map[string]model.CatalogSeeders {
	results := make(map[string]model.CatalogSeeders, len(hashes))
	for _, h := range hashes {
		if entry, found := entries[h]; found {
			results[h] = catalogSeedersFromEntry(entry)
		} else {
			results[h] = model.CatalogSeeders{State: "unknown"}
		}
	}
	return results
}

func onlyLastHashReturned(entries map[string]trackers.Entry, chunk []string) bool {
	if len(chunk) < 2 || len(entries) != 1 {
		return false
	}
	_, hasLast := entries[chunk[len(chunk)-1]]
	return hasLast
}

func (s *Service) scrapePrivateSingleHashes(
	ctx context.Context,
	client *http.Client,
	scope, target, announceURL string,
	hashes []string,
	onChunk func(map[string]model.CatalogSeeders, bool),
) {
	limit := min(len(hashes), maxSingleHashScrapeHashes)
	if limit < len(hashes) {
		onChunk(unknownSeedersMap(hashes[limit:]), false)
	}
	var unsupported atomic.Bool
	var wg sync.WaitGroup
	gate := make(chan struct{}, 2)

singleLoop:
	for _, h := range hashes[:limit] {
		if ctx.Err() != nil || unsupported.Load() {
			break
		}
		select {
		case gate <- struct{}{}:
		case <-ctx.Done():
			break singleLoop
		}
		wg.Add(1)
		go func(hash string) {
			defer wg.Done()
			defer func() { <-gate }()
			if unsupported.Load() || !s.acquireSeederSlot(ctx) {
				return
			}
			defer s.releaseSeederSlot()

			reqCtx, cancelReq := context.WithTimeout(ctx, privateTrackerTimeout)
			defer cancelReq()
			entries, status := trackers.ScrapeHTTPDetailed(reqCtx, client, target, announceURL, []string{hash})
			if status == trackers.Unsupported {
				unsupported.Store(true)
				s.setTrackerCapability(scope, true, false, time.Now())
				onChunk(map[string]model.CatalogSeeders{hash: {State: "unknown"}}, false)
				return
			}
			if status == trackers.OK {
				onChunk(chunkSeedersFromEntries([]string{hash}, entries), ctx.Err() == nil)
				return
			}
			onChunk(map[string]model.CatalogSeeders{hash: {State: "unknown"}}, ctx.Err() == nil)
		}(h)
	}
	wg.Wait()
}

func (s *Service) scrapePrivateHashes(
	ctx context.Context,
	scope, provider, announceURL string,
	hashes []string,
	onChunk func(map[string]model.CatalogSeeders, bool),
) {
	u, err := url.Parse(announceURL)
	if err != nil {
		onChunk(unknownSeedersMap(hashes), false)
		return
	}
	target := "source:" + provider

	if u.Scheme == "udp" {
		if !s.acquireSeederSlot(ctx) {
			return
		}
		defer s.releaseSeederSlot()
		udpCtx, cancelUDP := context.WithTimeout(ctx, max(privateTrackerTimeout, time.Duration(len(hashes)/trackers.UDPBatchSize+1)*2*time.Second))
		defer cancelUDP()
		entries, ok := trackers.ScrapeUDP(udpCtx, s.Network, s.trackerIPAllowed, target, announceURL, hashes)
		if !ok {
			onChunk(unknownSeedersMap(hashes), ctx.Err() == nil)
			return
		}
		onChunk(chunkSeedersFromEntries(hashes, entries), ctx.Err() == nil)
		return
	}

	client := s.TrackerHTTP
	if client == nil {
		client = trackers.NewHTTPClient(s.Network, s.trackerIPAllowed)
	}
	if _, supported := trackers.HTTPScrapeURL(announceURL); !supported {
		onChunk(unknownSeedersMap(hashes), false)
		return
	}

	if s.isTrackerScopeSingleHash(scope, time.Now()) {
		s.scrapePrivateSingleHashes(ctx, client, scope, target, announceURL, hashes, onChunk)
		return
	}

	// Probe the first batch before fanning out remaining batches so unsupported
	// trackers (403/404) or single-hash-only trackers are detected in one step.
	firstEnd := min(trackers.HTTPBatchSize, len(hashes))
	firstChunk := hashes[:firstEnd]
	if !s.acquireSeederSlot(ctx) {
		return
	}
	reqCtx, cancelReq := context.WithTimeout(ctx, privateTrackerTimeout)
	entries, status := trackers.ScrapeHTTPDetailed(reqCtx, client, target, announceURL, firstChunk)
	cancelReq()
	s.releaseSeederSlot()

	if status == trackers.Unsupported {
		s.setTrackerCapability(scope, true, false, time.Now())
		onChunk(unknownSeedersMap(hashes), false)
		return
	}

	// If a multi-hash batch was rejected (400/414) or returned empty / only the
	// last hash (typical of trackers reading $_GET['info_hash']), probe chunk[0]
	// alone once to determine whether single-hash scraping works.
	shouldProbeSingle := len(firstChunk) > 1 && (status == trackers.BatchRejected ||
		(status == trackers.OK && (len(entries) == 0 || (len(firstChunk) > 2 && onlyLastHashReturned(entries, firstChunk)))))
	if shouldProbeSingle && ctx.Err() == nil {
		if s.acquireSeederSlot(ctx) {
			probeCtx, cancelProbe := context.WithTimeout(ctx, privateTrackerTimeout)
			probeEntries, probeStatus := trackers.ScrapeHTTPDetailed(probeCtx, client, target, announceURL, firstChunk[:1])
			cancelProbe()
			s.releaseSeederSlot()
			if probeStatus == trackers.Unsupported {
				s.setTrackerCapability(scope, true, false, time.Now())
				onChunk(unknownSeedersMap(hashes), false)
				return
			}
			if probeStatus == trackers.OK {
				if _, found := probeEntries[firstChunk[0]]; found {
					s.setTrackerCapability(scope, false, true, time.Now())
					resolved := map[string]model.CatalogSeeders{
						firstChunk[0]: catalogSeedersFromEntry(probeEntries[firstChunk[0]]),
					}
					remaining := make([]string, 0, len(hashes)-1)
					for _, h := range hashes[1:] {
						if status == trackers.OK {
							if entry, ok := entries[h]; ok {
								resolved[h] = catalogSeedersFromEntry(entry)
								continue
							}
						}
						remaining = append(remaining, h)
					}
					onChunk(resolved, ctx.Err() == nil)
					if len(remaining) > 0 {
						s.scrapePrivateSingleHashes(ctx, client, scope, target, announceURL, remaining, onChunk)
					}
					return
				}
			}
		}
	}

	if status == trackers.OK {
		onChunk(chunkSeedersFromEntries(firstChunk, entries), ctx.Err() == nil)
	} else {
		onChunk(unknownSeedersMap(firstChunk), ctx.Err() == nil)
		if status == trackers.BatchRejected {
			if firstEnd < len(hashes) {
				onChunk(unknownSeedersMap(hashes[firstEnd:]), false)
			}
			return
		}
	}

	if firstEnd >= len(hashes) {
		return
	}

	var chunkWg sync.WaitGroup
	chunkGate := make(chan struct{}, 2)

privateChunkLoop:
	for start := firstEnd; start < len(hashes); start += trackers.HTTPBatchSize {
		if ctx.Err() != nil || s.isTrackerScopeUnsupported(scope, time.Now()) {
			break
		}
		end := min(start+trackers.HTTPBatchSize, len(hashes))
		chunk := hashes[start:end]
		select {
		case chunkGate <- struct{}{}:
		case <-ctx.Done():
			break privateChunkLoop
		}
		chunkWg.Add(1)
		go func(chunk []string) {
			defer chunkWg.Done()
			defer func() { <-chunkGate }()
			if s.isTrackerScopeUnsupported(scope, time.Now()) || !s.acquireSeederSlot(ctx) {
				return
			}
			defer s.releaseSeederSlot()

			reqCtx, cancelReq := context.WithTimeout(ctx, privateTrackerTimeout)
			defer cancelReq()
			chunkEntries, chunkStatus := trackers.ScrapeHTTPDetailed(reqCtx, client, target, announceURL, chunk)
			if chunkStatus == trackers.Unsupported {
				s.setTrackerCapability(scope, true, false, time.Now())
				onChunk(unknownSeedersMap(chunk), false)
				return
			}
			if chunkStatus == trackers.OK {
				onChunk(chunkSeedersFromEntries(chunk, chunkEntries), ctx.Err() == nil)
				return
			}
			onChunk(unknownSeedersMap(chunk), ctx.Err() == nil)
		}(chunk)
	}
	chunkWg.Wait()
}
