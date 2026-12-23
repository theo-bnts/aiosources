package aiosources

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/trackers"
)

type trackerService struct {
	*serviceRuntime
	access           *installations
	TrackerHTTP      *http.Client
	PublicTrackers   []string
	trackerAllowIP   func(netip.Addr) bool
	visitorSeedersMu sync.Mutex
	visitorSeeders   map[string]visitorSeederEntry
	trackerCapsMu    sync.Mutex
	trackerCaps      map[string]trackerCapability
	silentTrackers   map[string]time.Time
	seederFlightsMu  sync.Mutex
	seederFlights    map[string]*seederWaiter
	seederSem        chan struct{}
}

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
	// interrupted reports that the request doing the work left before an answer.
	interrupted bool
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

func (s *trackerService) seederTargetForRow(ctx context.Context, c model.AIOConfig, row store.CatalogRecord, access *seederAccess, now time.Time) (scope string, public bool, announce string, scrapeable bool) {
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
func (s *trackerService) savedCatalogSeeders(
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
		dbRows, err = s.DB.Availability.TrackerSeedersByScope(ctx, dbRequests, after)
		if err != nil {
			return nil, nil, err
		}
	}
	var generation int64
	if needGeneration {
		generation, err = s.DB.Availability.AIOCacheGeneration(ctx)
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
func (s *trackerService) resolveCatalogSeeders(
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

	generation, err := s.DB.Availability.AIOCacheGeneration(ctx)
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
