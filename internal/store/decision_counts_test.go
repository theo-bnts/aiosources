package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestDecisionCountSelectionsMatchSQLUnion(t *testing.T) {
	snap := decisionCountsSnapshot{
		byProvider: map[string]decisionCountRow{
			"alpha": {total: 6, matched: 2, ambiguous: 1, unmatched: 3},
			"beta":  {total: 5, unmatched: 1, pending: 4},
		},
		totals: decisionCountRow{total: 11, matched: 2, ambiguous: 1, unmatched: 4, pending: 4},
	}
	for _, tc := range []struct {
		providers []string
		statuses  string
		want      int64
	}{
		{nil, "", 11},
		{nil, "matched,unmatched", 6},
		{nil, "ambiguous,unmatched,ambiguous", 5},
		{[]string{"alpha"}, "matched,unmatched", 5},
		{[]string{"alpha", "beta"}, "pending,ambiguous", 5},
		{[]string{"empty"}, "unmatched,matched", 0},
	} {
		if got := decisionCountForStatus(snap, tc.providers, tc.statuses); got != tc.want {
			t.Errorf("%v %q got %d, want %d", tc.providers, tc.statuses, got, tc.want)
		}
	}
}

func TestDecisionLookupMigrationPreservesDecisionsAndUpserts(t *testing.T) {
	ctx, db := releasedDatabase(t, 112)
	if err := db.migrateThrough(ctx, 122); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `
INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES ('alpha','1','{"title":"Example"}');
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,revision,status,reason)
 SELECT provider_id,source_id,fields_fingerprint,0,'unmatched','original' FROM aiosources.torrents;
DELETE FROM aiosources.aio_match_queue;`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{Status: "unmatched"})
	if err != nil || len(before.Items) != 1 || before.Items[0].Reason != "original" {
		t.Fatalf("migrated decision: %+v, %v", before, err)
	}
	if _, err = db.pool.Exec(ctx, `
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,revision,status,reason)
 SELECT provider_id,source_id,fields_fingerprint,0,'ambiguous','updated' FROM aiosources.torrents
 ON CONFLICT (provider_id,source_id) DO UPDATE SET status=EXCLUDED.status,reason=EXCLUDED.reason`); err != nil {
		t.Fatal(err)
	}
	after, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{})
	if err != nil || after.Total != 1 || len(after.Items) != 1 || after.Items[0].Status != "ambiguous" {
		t.Fatalf("updated decision: %+v, %v", after, err)
	}
}

func TestDiagnosticsFastPathUsesPartialIndexAndMatchesSemantics(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if err := db.SaveAIOWork(ctx, model.AIOWork{Type: "movie", TMDB: "777", Titles: []string{"Indexed Film"}}, []string{"indexed film"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `
INSERT INTO aiosources.torrents(provider_id,source_id,fields)
SELECT CASE WHEN n%2=0 THEN 'alpha' ELSE 'beta' END, 'm-'||lpad(n::text,4,'0'), jsonb_build_object('title','Matched Release '||n)
FROM generate_series(1,2000) n;
INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
 ('alpha','u-1','{"title":"Unmatched Alpha 1"}'),
 ('alpha','u-2','{"title":"Unmatched Alpha 2"}'),
 ('beta','u-1','{"title":"Unmatched Beta 1"}'),
 ('alpha','a-1','{"title":"Ambiguous Alpha 1"}'),
 ('beta','a-1','{"title":"Ambiguous Beta 1"}'),
 ('alpha','u-stale','{"title":"Stale Fingerprint"}'),
 ('alpha','u-queued','{"title":"Queued Record"}');
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
SELECT provider_id,source_id,
 CASE WHEN source_id='u-stale' THEN 'outdated' ELSE fields_fingerprint END,
 CASE WHEN source_id LIKE 'm-%' THEN (SELECT id FROM aiosources.aio_works LIMIT 1) ELSE NULL END,
 CASE WHEN source_id LIKE 'm-%' THEN 1 ELSE 0 END,
 CASE
  WHEN source_id LIKE 'm-%' THEN 'matched'
  WHEN source_id LIKE 'a-%' THEN 'ambiguous'
  ELSE 'unmatched'
 END,
 'fixture reason'
FROM aiosources.torrents;
DELETE FROM aiosources.aio_match_queue WHERE source_id<>'u-queued';
ANALYZE aiosources.torrents; ANALYZE aiosources.aio_matches; ANALYZE aiosources.aio_match_queue;`); err != nil {
		t.Fatal(err)
	}

	unmatched, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{Status: "unmatched", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if unmatched.Total != 3 || len(unmatched.Items) != 3 {
		t.Fatalf("expected 3 current unmatched rows (excluding stale/queued), got total=%d items=%+v", unmatched.Total, unmatched.Items)
	}
	wantKeys := []string{"alpha/u-1", "alpha/u-2", "beta/u-1"}
	for i, item := range unmatched.Items {
		if got := item.ProviderID + "/" + item.SourceID; got != wantKeys[i] {
			t.Fatalf("unmatched order[%d] = %s, want %s", i, got, wantKeys[i])
		}
		if item.Status != "unmatched" || item.Reason != "fixture reason" || item.IMDb != "" || item.UpdatedAt == nil {
			t.Fatalf("unexpected unmatched item: %+v", item)
		}
	}

	alphaUnmatched, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{Status: "unmatched", ProviderID: "alpha", Limit: 1, Offset: 1})
	if err != nil {
		t.Fatal(err)
	}
	if alphaUnmatched.Total != 2 || len(alphaUnmatched.Items) != 1 || alphaUnmatched.Items[0].SourceID != "u-2" {
		t.Fatalf("provider-filtered unmatched page: %+v", alphaUnmatched)
	}

	multiProvider, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{Status: "ambiguous", ProviderID: "alpha,beta", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if multiProvider.Total != 2 || len(multiProvider.Items) != 2 {
		t.Fatalf("multi-provider ambiguous: %+v", multiProvider)
	}

	queryFiltered, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{Status: "unmatched", Query: "Beta", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if queryFiltered.Total != 1 || len(queryFiltered.Items) != 1 || queryFiltered.Items[0].ProviderID != "beta" {
		t.Fatalf("query fallback unmatched: %+v", queryFiltered)
	}

	// Verify PostgreSQL chooses the partial covering index aio_matches_diagnostic_status
	// and never touches aio_works on the direct fast path.
	var planJSON []byte
	if err := db.pool.QueryRow(ctx, `EXPLAIN (FORMAT JSON)
SELECT t.occurrence_id,m.provider_id,m.source_id,COALESCE(t.fields->>'title',''),m.status,COALESCE(m.reason,''),'',m.updated_at
FROM aiosources.aio_matches m
JOIN aiosources.torrents t USING(provider_id,source_id)
LEFT JOIN aiosources.aio_match_queue q USING(provider_id,source_id)
WHERE m.status='unmatched' AND COALESCE(m.fingerprint=t.fields_fingerprint,false) AND q.provider_id IS NULL
ORDER BY m.provider_id,m.source_id LIMIT 50 OFFSET 0`).Scan(&planJSON); err != nil {
		t.Fatal(err)
	}
	planText := string(planJSON)
	if !strings.Contains(planText, "aio_matches_diagnostic_status") {
		t.Fatalf("expected direct diagnostics query to use aio_matches_diagnostic_status, plan:\n%s", planText)
	}
	if strings.Contains(planText, `"aio_works"`) {
		t.Fatalf("direct diagnostics query must not scan aio_works, plan:\n%s", planText)
	}
	var parsed []map[string]any
	if err := json.Unmarshal(planJSON, &parsed); err != nil {
		t.Fatal(err)
	}
}

func TestMatchedByTypeCountsCurrentTorrentsAcrossSources(t *testing.T) {
	ctx, db := sharingDatabase(t)
	_, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,openlibrary_id,igdb_id,software_key,musicbrainz_id,years) VALUES
 ('movie','1','','','','','{}'), ('tv','2','','','','','{}'),
 ('book',NULL,'OL1W','','','','{}'), ('game',NULL,'','3','','','{}'),
 ('software',NULL,'','','brew:example','','{}'),
 ('music',NULL,'','','','12345678-1234-1234-1234-123456789abc','{}');
INSERT INTO aiosources.torrents(provider_id,source_id,fields)
SELECT provider,kind,jsonb_build_object('title',kind) FROM (VALUES
 ('alpha','movie'),('alpha','tv'),('alpha','book'),('alpha','game'),
 ('beta','software'),('beta','music'),('beta','book'),('beta','book-copy'),
 ('alpha','queued'),('beta','stale'),('alpha','changed'),('beta','ambiguous')
) AS releases(provider,kind);
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason,media_hint)
SELECT t.provider_id,t.source_id,CASE WHEN t.source_id='changed' THEN 'old' ELSE t.fields_fingerprint END,
 w.id,CASE WHEN t.source_id='stale' THEN 0 ELSE w.revision END,
 CASE WHEN t.source_id='ambiguous' THEN 'ambiguous' ELSE 'matched' END,'fixture','movie'
FROM aiosources.torrents t JOIN aiosources.aio_works w
 ON w.media_type=CASE WHEN t.source_id IN ('book-copy','queued','stale','changed','ambiguous') THEN 'book' ELSE t.source_id END;
DELETE FROM aiosources.aio_match_queue WHERE source_id<>'queued';`)
	if err != nil {
		t.Fatal(err)
	}
	status, err := db.AIOStatus(ctx)
	want := model.AIOMatchedByType{Videos: 2, Books: 3, Games: 1, Software: 1, Music: 1}
	if err != nil || status.MatchedByType != want || status.Matched != 8 || status.MatchingPending != 3 || status.Ambiguous != 1 {
		t.Fatalf("unexpected identification breakdown: %+v, %v", status, err)
	}
	stats, err := db.SourceTorrentStats(ctx, []string{"alpha", "beta"})
	if err != nil || len(stats.Items) != 2 || stats.Items[0].Matched != 4 || stats.Items[1].Matched != 4 || stats.Totals.Imported != 12 {
		t.Fatalf("unexpected per-source totals: %+v, %v", stats, err)
	}
}

func TestDecisionCountsSharedReadAndInvalidation(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if err := db.SaveAIOWork(ctx, model.AIOWork{Type: "movie", TMDB: "888", Titles: []string{"Shared Stats Film"}}, []string{"shared stats film"}); err != nil {
		t.Fatal(err)
	}
	publishSharingRow(t, ctx, db, "alpha", "m1", `{"title":"Shared Stats Film"}`, nil)
	publishSharingRow(t, ctx, db, "alpha", "u1", `{"title":"Unknown Film"}`, nil)
	publishSharingRow(t, ctx, db, "beta", "p1", `{"title":"Pending Film"}`, nil)
	if _, err := db.pool.Exec(ctx, `
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
SELECT provider_id,source_id,fields_fingerprint,
 CASE WHEN source_id='m1' THEN (SELECT id FROM aiosources.aio_works LIMIT 1) END,
 CASE WHEN source_id='m1' THEN 1 ELSE 0 END,
 CASE WHEN source_id='m1' THEN 'matched' ELSE 'unmatched' END,
 'fixture'
FROM aiosources.torrents WHERE provider_id='alpha';
DELETE FROM aiosources.aio_match_queue WHERE provider_id='alpha';`); err != nil {
		t.Fatal(err)
	}

	// Concurrent callers across AIOStatus and SourceTorrentStats coalesce safely under -race.
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 6; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			st, err := db.AIOStatus(ctx)
			if err != nil {
				errs <- err
				return
			}
			if st.Matched != 1 || st.Unmatched != 1 || st.MatchingPending != 1 {
				t.Errorf("concurrent AIOStatus mismatch: %+v", st)
			}
		}()
		go func() {
			defer wg.Done()
			stats, err := db.SourceTorrentStats(ctx, []string{"alpha", "beta"})
			if err != nil {
				errs <- err
				return
			}
			if stats.Totals.Imported != 3 || len(stats.Items) != 2 || stats.Items[0].Matched != 1 || stats.Items[0].Unmatched != 1 || stats.Items[1].Pending != 1 {
				t.Errorf("concurrent SourceTorrentStats mismatch: %+v", stats)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// Make a real snapshot cacheable. A new queue entry must be reflected on
	// the very first read, even when it came from a different connection and
	// did not pass through an application invalidation hook.
	snap, err := db.computeDecisionCounts(ctx)
	if err != nil || snap.snapshot == "" {
		t.Fatal("missing decision snapshot", err)
	}
	snap.computeDuration = decisionCountsCacheThreshold
	db.decisionMu.Lock()
	db.decisionCache = &snap
	db.decisionMu.Unlock()
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_match_queue(provider_id,source_id) VALUES('alpha','m1')`); err != nil {
		t.Fatal(err)
	}
	opts := model.ListOptions{Status: "unmatched,matched,unmatched", ProviderID: "alpha", Limit: 1}
	combined, err := db.ListAIOMatchDiagnostics(ctx, opts)
	if err != nil || combined.Total != 1 || len(combined.Items) != 1 {
		t.Fatalf("diagnostics reused an outdated snapshot: %+v, %v", combined, err)
	}
	refreshed, err := db.AIOStatus(ctx)
	if err != nil || refreshed.Matched != 0 || refreshed.MatchedByType != (model.AIOMatchedByType{}) || refreshed.Unmatched != 1 || refreshed.MatchingPending != 2 {
		t.Fatalf("first read after enqueue: %+v, %v", refreshed, err)
	}

	// Invalidation clears cache and bumps generation so ResetSourceData immediately reflects zero rows.
	db.decisionMu.Lock()
	db.decisionCache = &decisionCountsSnapshot{
		byProvider:      map[string]decisionCountRow{"alpha": {total: 50, matched: 50}},
		totals:          decisionCountRow{total: 50, matched: 50},
		computeDuration: decisionCountsCacheThreshold + 50*time.Millisecond,
	}
	genBefore := db.decisionGen
	db.decisionMu.Unlock()

	if err := db.ResetSourceData(ctx, 1); err != nil {
		t.Fatalf("ResetSourceData: %v", err)
	}
	db.decisionMu.Lock()
	genAfter := db.decisionGen
	cacheAfter := db.decisionCache
	db.decisionMu.Unlock()
	if genAfter <= genBefore || cacheAfter != nil {
		t.Fatalf("ResetSourceData did not invalidate decision cache: gen %d->%d cache=%v", genBefore, genAfter, cacheAfter)
	}
	afterReset, err := db.AIOStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if afterReset.Matched != 0 || afterReset.MatchedByType != (model.AIOMatchedByType{}) || afterReset.Unmatched != 0 || afterReset.MatchingPending != 0 {
		t.Fatalf("expected zero counts after ResetSourceData, got %+v", afterReset)
	}
}

func TestMappingResetClearsWarmDecisionAndFeedTotals(t *testing.T) {
	ctx, db := sharingDatabase(t)
	publishSharingRow(t, ctx, db, "alpha", "one", `{"title":"Test"}`, nil)
	db.decisionMu.Lock()
	db.decisionCache = &decisionCountsSnapshot{
		totals:          decisionCountRow{total: 1, unmatched: 1},
		computeDuration: decisionCountsCacheThreshold,
	}
	db.decisionMu.Unlock()
	db.storeTorznabCount("movie", 0, 1, decisionCountsCacheThreshold)
	if err := db.ResetAIOMapping(ctx); err != nil {
		t.Fatal(err)
	}
	stats, err := db.AIOStatus(ctx)
	if err != nil || stats.Unmatched != 0 || stats.MatchingPending != 1 {
		t.Fatalf("reset kept previous counts: %+v, %v", stats, err)
	}
	if _, _, ok := db.cachedTorznabCount("movie"); ok {
		t.Fatal("reset kept a previous media feed count")
	}
}

func TestStatisticsIndependentReadsAndCancellation(t *testing.T) {
	ctx, db := sharingDatabase(t)
	publishSharingRow(t, ctx, db, "alpha", "one", `{"title":"Test"}`, nil)
	lock, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rollback(lock)
	if _, err = lock.Exec(ctx, `LOCK TABLE aiosources.aio_matches,aiosources.staged_torrents IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	read, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	first, cancelFirst := context.WithCancel(read)
	defer cancelFirst()
	second, cancelSecond := context.WithCancel(read)
	defer cancelSecond()
	finished := make(chan error, 2)
	for _, waiting := range []context.Context{first, second} {
		go func() {
			_, err := db.IdentificationCoverage(waiting)
			finished <- err
		}()
	}
	var flight *decisionCountFlight
	for {
		db.decisionMu.Lock()
		flight = db.decisionFlight
		shared := flight != nil && flight.waiters == 2
		db.decisionMu.Unlock()
		if shared {
			break
		}
		select {
		case <-read.Done():
			t.Fatal("coverage requests did not share a read")
		case <-time.After(time.Millisecond):
		}
	}
	summary, err := db.IdentificationSummary(read)
	if err != nil || summary.MatchingPending != 1 {
		t.Fatal("schedule waited for coverage", summary, err)
	}
	files, total, err := db.FileCounts(read)
	if err != nil || total != 1 || files["alpha"] != 1 {
		t.Fatal("file counts waited for staged imports or coverage", files, total, err)
	}
	cancelFirst()
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Fatal("first caller", err)
	}
	db.decisionMu.Lock()
	stillRunning := db.decisionFlight == flight && flight.waiters == 1
	db.decisionMu.Unlock()
	if !stillRunning {
		t.Fatal("one caller canceled the other caller's read")
	}
	cancelSecond()
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Fatal("second caller", err)
	}
	select {
	case <-flight.done:
		if flight.err == nil {
			t.Fatal("blocked read was not canceled")
		}
	case <-read.Done():
		t.Fatal("abandoned scan still waiting for the lock")
	}
}
