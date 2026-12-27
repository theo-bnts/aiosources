package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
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
	// A later migration queues unmatched records for another decision.
	if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.aio_match_queue`); err != nil {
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
	if err := db.Metadata.Videos.SaveAIOWork(ctx, model.AIOWork{Type: "movie", TMDB: "777", Titles: []string{"Indexed Film"}}, []string{"indexed film"}); err != nil {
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
	if err := db.Metadata.Videos.SaveAIOWork(ctx, model.AIOWork{Type: "movie", TMDB: "888", Titles: []string{"Shared Stats Film"}}, []string{"shared stats film"}); err != nil {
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
	db.decisions.mu.Lock()
	db.decisions.snapshot = &snap
	db.decisions.mu.Unlock()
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
	db.decisions.mu.Lock()
	db.decisions.snapshot = &decisionCountsSnapshot{
		byProvider:      map[string]decisionCountRow{"alpha": {total: 50, matched: 50}},
		totals:          decisionCountRow{total: 50, matched: 50},
		computeDuration: decisionCountsCacheThreshold + 50*time.Millisecond,
	}
	genBefore := db.decisions.generation
	db.decisions.mu.Unlock()

	if err := db.ResetSourceData(ctx, 1); err != nil {
		t.Fatalf("ResetSourceData: %v", err)
	}
	db.decisions.mu.Lock()
	genAfter := db.decisions.generation
	cacheAfter := db.decisions.snapshot
	db.decisions.mu.Unlock()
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
	db.decisions.mu.Lock()
	db.decisions.snapshot = &decisionCountsSnapshot{
		totals:          decisionCountRow{total: 1, unmatched: 1},
		computeDuration: decisionCountsCacheThreshold,
	}
	db.decisions.mu.Unlock()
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
	defer postgres.Rollback(lock)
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
		db.decisions.mu.Lock()
		flight = db.decisions.flight
		shared := flight != nil && flight.waiters == 2
		db.decisions.mu.Unlock()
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
	files, total, err := db.Statistics.FileCounts(read)
	if err != nil || total != 1 || files["alpha"] != 1 {
		t.Fatal("file counts waited for staged imports or coverage", files, total, err)
	}
	cancelFirst()
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Fatal("first caller", err)
	}
	db.decisions.mu.Lock()
	stillRunning := db.decisions.flight == flight && flight.waiters == 1
	db.decisions.mu.Unlock()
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

func TestDecisionEpochSurvivesUnrelatedWritesAndInvalidatesOnRelevantChanges(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if err := db.Metadata.Videos.SaveAIOWork(ctx, model.AIOWork{Type: "movie", TMDB: "910", Titles: []string{"Epoch Film"}}, []string{"epoch film"}); err != nil {
		t.Fatal(err)
	}
	publishSharingRow(t, ctx, db, "alpha", "m1", `{"title":"Epoch Film"}`, nil)
	if _, err := db.pool.Exec(ctx, `
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
 SELECT provider_id,source_id,fields_fingerprint,(SELECT id FROM aiosources.aio_works WHERE tmdb_id='910'),1,'matched','fixture'
 FROM aiosources.torrents WHERE provider_id='alpha';
DELETE FROM aiosources.aio_match_queue WHERE provider_id='alpha';`); err != nil {
		t.Fatal(err)
	}

	snap, err := db.computeDecisionCounts(ctx)
	if err != nil || snap.totals.matched != 1 || snap.snapshot == "" {
		t.Fatalf("initial computeDecisionCounts: %+v, %v", snap, err)
	}
	snap.computeDuration = decisionCountsCacheThreshold
	db.decisions.mu.Lock()
	db.decisions.snapshot = &snap
	db.decisions.mu.Unlock()

	// Unrelated writes (tmdb_state, settings, inserting a new work,
	// non-fingerprint torrent timestamp update) must NOT invalidate the decision epoch cache.
	if _, err := db.pool.Exec(ctx, `
UPDATE aiosources.tmdb_state SET last_sync=now();
INSERT INTO aiosources.aio_works(media_type,tmdb_id,years) VALUES('movie','911',ARRAY[2025]);
UPDATE aiosources.torrents SET last_seen_at=now() WHERE provider_id='alpha' AND source_id='m1';
UPDATE aiosources.aio_works SET updated_at=now() WHERE tmdb_id='910';`); err != nil {
		t.Fatal(err)
	}
	if cached, ok := db.cachedDecisionCounts(ctx, db.pool); !ok || cached.totals.matched != 1 {
		t.Fatalf("unrelated writes invalidated decision cache: ok=%v %+v", ok, cached)
	}

	// Updating work revision or media type, queue insertion, match status change, or
	// torrent fingerprint change MUST advance the epoch and miss immediately.
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.aio_works SET revision=revision+1 WHERE tmdb_id='910'`); err != nil {
		t.Fatal(err)
	}
	if _, ok := db.cachedDecisionCounts(ctx, db.pool); ok {
		t.Fatal("work revision change kept stale decision cache")
	}
	if status, err := db.AIOStatus(ctx); err != nil || status.Matched != 0 || status.MatchingPending != 1 {
		t.Fatalf("stale work revision not pending after cache miss: %+v, %v", status, err)
	}
}

func TestDecisionCountsFollowKeptTorrentsThatWaitAgain(t *testing.T) {
	prevMin := decisionCountsCacheMinRows
	decisionCountsCacheMinRows = 1
	defer func() { decisionCountsCacheMinRows = prevMin }()

	ctx, db := sharingDatabase(t)
	catalogEntityFixture(t, ctx, db)
	const requeue = `INSERT INTO aiosources.aio_match_queue(provider_id,source_id) SELECT provider_id,source_id FROM aiosources.torrents
WHERE provider_id='allowed' ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`
	expect := func(query string, matched, pending int64) {
		t.Helper()
		if _, err := db.pool.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
		if status, err := db.AIOStatus(ctx); err != nil || status.Matched != matched || status.MatchingPending != pending {
			t.Fatalf("got %d matched and %d pending, want %d and %d, %v", status.Matched, status.MatchingPending, matched, pending, err)
		}
	}
	expect(`UPDATE aiosources.torrents SET fields=fields || '{"audiolangs":["fr"]}' WHERE provider_id='allowed'`, 2, 0)
	expect(requeue, 0, 2)
	// Torrents that already wait change no counter, however often they are queued.
	if _, err := db.pool.Exec(ctx, requeue); err != nil {
		t.Fatal(err)
	}
	if !db.hasFreshDecisionCounts(ctx) {
		t.Fatal("queueing waiting torrents again discarded the counters")
	}
}

func TestParallelDecisionCountSlicingMatchesSerialAndSupportsCancellation(t *testing.T) {
	prevMin := decisionCountsParallelMinRows
	decisionCountsParallelMinRows = 50
	defer func() { decisionCountsParallelMinRows = prevMin }()

	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `
INSERT INTO aiosources.aio_works(media_type,tmdb_id,openlibrary_id,igdb_id,software_key,musicbrainz_id,years) VALUES
 ('movie','1001','','','','','{2024}'),
 ('tv','1002','','','','','{2024}'),
 ('book',NULL,'OL1003W','','','','{2023}'),
 ('game',NULL,'','1004','','','{2022}'),
 ('software',NULL,'','','brew:app','','{}'),
 ('music',NULL,'','','','12345678-1234-1234-1234-123456789012','{2021}');
INSERT INTO aiosources.torrents(provider_id,source_id,fields)
SELECT
 (ARRAY['alpha','beta','gamma','delta'])[1 + (n % 4)],
 'row-'||lpad(n::text, 4, '0'),
 jsonb_build_object('title','Release '||n)
FROM generate_series(1, 320) n;
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
SELECT
 t.provider_id,
 t.source_id,
 CASE WHEN right(t.source_id,1)='9' THEN 'stale-fp' ELSE t.fields_fingerprint END,
 CASE
  WHEN right(t.source_id,1) IN ('0','1','2','3','4','5') THEN w.id
  ELSE NULL
 END,
 CASE
  WHEN right(t.source_id,1) = '5' THEN 999
  WHEN right(t.source_id,1) IN ('0','1','2','3','4') THEN w.revision
  ELSE 0
 END,
 CASE
  WHEN right(t.source_id,1) IN ('0','1','2','3','4','5') THEN 'matched'
  WHEN right(t.source_id,1) IN ('6','7') THEN 'ambiguous'
  ELSE 'unmatched'
 END,
 'fixture'
FROM aiosources.torrents t
LEFT JOIN LATERAL (
 SELECT id, revision FROM aiosources.aio_works ORDER BY id OFFSET (ascii(right(t.source_id,1)) % 6) LIMIT 1
) w ON true;
DELETE FROM aiosources.aio_match_queue WHERE right(source_id,1) <> '8';`); err != nil {
		t.Fatal(err)
	}

	parallelSnap, err := db.computeDecisionCounts(ctx)
	if err != nil {
		t.Fatalf("parallel computeDecisionCounts: %v", err)
	}
	decisionCountsParallelMinRows = 1 << 60
	serialSnap, err := db.computeDecisionCounts(ctx)
	if err != nil {
		t.Fatalf("serial computeDecisionCounts: %v", err)
	}
	if parallelSnap.totals != serialSnap.totals || parallelSnap.matchedByType != serialSnap.matchedByType || parallelSnap.snapshot != serialSnap.snapshot {
		t.Fatalf("parallel vs serial mismatch:\nparallel=%+v\nserial=%+v", parallelSnap, serialSnap)
	}
	for id, want := range serialSnap.byProvider {
		if got := parallelSnap.byProvider[id]; got != want {
			t.Fatalf("provider %s mismatch: got %+v want %+v", id, got, want)
		}
	}
	if parallelSnap.totals.total != 320 || parallelSnap.matchedByType.Videos == 0 || parallelSnap.matchedByType.Books == 0 {
		t.Fatalf("unexpected seeded fixture totals: %+v", parallelSnap)
	}

	// Verify beginRepeatableDecisionTx forces generic plans so an upper bound inside
	// the lexicographically smallest provider does not collapse row estimates, and
	// verify splitting inside the first provider matches the serial counts exactly.
	tx, err := beginRepeatableDecisionTx(ctx, db.pool, "", "verify generic plan")
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	var planCacheMode string
	if err := tx.QueryRow(ctx, `SHOW plan_cache_mode`).Scan(&planCacheMode); err != nil {
		t.Fatal(err)
	}
	if planCacheMode != "force_generic_plan" {
		t.Fatalf("plan_cache_mode = %q, want force_generic_plan", planCacheMode)
	}
	bound := decisionKeyBound{providerID: "alpha", sourceID: "row-0160"}
	splitSnap := newDecisionCountsSnapshot()
	for _, pair := range [][2]*decisionKeyBound{{nil, &bound}, {&bound, nil}} {
		sql, args := decisionRangeQuery(nil, pair[0], pair[1])
		part, err := scanDecisionRows(ctx, tx, sql, args...)
		if err != nil {
			t.Fatal(err)
		}
		splitSnap.merge(part)
	}
	if splitSnap.totals != serialSnap.totals || splitSnap.matchedByType != serialSnap.matchedByType {
		t.Fatalf("first-provider split mismatch:\nsplit=%+v\nserial=%+v", splitSnap, serialSnap)
	}
	for id, want := range serialSnap.byProvider {
		if got := splitSnap.byProvider[id]; got != want {
			t.Fatalf("first-provider split %s mismatch: got %+v want %+v", id, got, want)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	// Verify parallel slice cancellation when aio_matches is locked.
	decisionCountsParallelMinRows = 50
	lock, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(lock)
	if _, err := lock.Exec(ctx, `LOCK TABLE aiosources.aio_matches IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	cctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if _, err := db.computeDecisionCounts(cctx); err == nil {
		t.Fatal("expected blocked parallel slice read to cancel/timeout")
	}
}

func TestSingleTableStatCountersStayExactUnderConcurrentMutations(t *testing.T) {
	ctx, db := sharingDatabase(t)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for worker := range 4 {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			p := w + 1
			steps := []struct {
				sql  string
				args []any
			}{
				{`INSERT INTO aiosources.aio_works(media_type,tmdb_id,openlibrary_id,years)
SELECT CASE WHEN n%3=0 THEN 'movie' WHEN n%3=1 THEN 'tv' ELSE 'book' END,
 CASE WHEN n%3<>2 THEN (($1*100)+n)::text ELSE NULL END,
 CASE WHEN n%3=2 THEN 'OL'||(($1*100)+n)||'W' ELSE '' END,
 ARRAY[2024]
FROM generate_series(1,30) n`, []any{p}},
				{`UPDATE aiosources.aio_works SET media_type='movie',tmdb_id=(9000+id)::text,openlibrary_id='' WHERE openlibrary_id='OL'||(($1*100)+2)||'W'`, []any{p}},
				{`DELETE FROM aiosources.aio_works WHERE tmdb_id=(($1*100)+3)::text`, []any{p}},
				{`INSERT INTO aiosources.torrents(provider_id,source_id,fields)
SELECT 'src-'||$1::int, 't-'||n, '{"title":"Torrent"}' FROM generate_series(1,25) n
ON CONFLICT(provider_id,source_id) DO UPDATE SET fields='{"title":"Torrent v2"}'`, []any{p}},
				{`DELETE FROM aiosources.torrents WHERE provider_id='src-'||$1::int AND source_id IN ('t-1','t-2')`, []any{p}},
				{`INSERT INTO aiosources.ol_change_jobs(id,revision,changed_at)
SELECT 'OLJ'||(($1*100)+n)||'W', n, now() FROM generate_series(1,12) n`, []any{p}},
				{`DELETE FROM aiosources.ol_change_jobs WHERE id IN ('OLJ'||(($1*100)+1)||'W','OLJ'||(($1*100)+2)||'W')`, []any{p}},
				{`INSERT INTO aiosources.aio_release_groups(scope,scope_key,match_rule,match_key,confidence,member_count,provider_count,enriched_count)
VALUES ('hash','hk-'||$1::int,'exact_info_hash','mk-'||$1::int,'exact',2,2,1)`, []any{p}},
				{`UPDATE aiosources.aio_release_groups SET member_count=3,enriched_count=2 WHERE match_key='mk-'||$1::int`, []any{p}},
				{`INSERT INTO aiosources.aio_release_correspondence_queue(scope,scope_key) VALUES('hash','qk-'||$1::int)`, []any{p}},
			}
			for _, step := range steps {
				if _, err := db.pool.Exec(ctx, step.sql, step.args...); err != nil {
					errs <- err
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	var countWorks, countVideos, countVideoMovies, countJobs, countGroups, countMembers, countEnriched, countQueue int64
	if err := db.pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM aiosources.aio_works),
 (SELECT count(*) FROM aiosources.aio_works WHERE media_type IN ('movie','tv')),
 (SELECT count(*) FROM aiosources.aio_works WHERE media_type='movie'),
 (SELECT count(*) FROM aiosources.ol_change_jobs),
 (SELECT count(*) FROM aiosources.aio_release_groups),
 (SELECT COALESCE(sum(member_count),0) FROM aiosources.aio_release_groups),
 (SELECT COALESCE(sum(enriched_count),0) FROM aiosources.aio_release_groups),
 (SELECT count(*) FROM aiosources.aio_release_correspondence_queue)`).Scan(
		&countWorks, &countVideos, &countVideoMovies, &countJobs, &countGroups, &countMembers, &countEnriched, &countQueue); err != nil {
		t.Fatal(err)
	}
	vc, err := db.VideoCounts(ctx)
	if err != nil || vc.VideoWorks != countVideos || vc.VideoMovies != countVideoMovies {
		t.Fatalf("VideoCounts=%+v want works=%d movies=%d err=%v", vc, countVideos, countVideoMovies, err)
	}
	books, err := db.Metadata.Books.OpenLibraryStatus(ctx)
	if err != nil || books.Pending != countJobs {
		t.Fatalf("OpenLibraryStatus.Pending=%d want %d err=%v", books.Pending, countJobs, err)
	}
	summary, err := db.IdentificationSummary(ctx)
	if err != nil || summary.CorrespondenceGroups != countGroups || summary.CorrespondenceMembers != countMembers || summary.CorrespondenceEnriched != countEnriched || summary.CorrespondencesPending != countQueue {
		t.Fatalf("IdentificationSummary=%+v want (%d,%d,%d,%d) err=%v", summary, countGroups, countMembers, countEnriched, countQueue, err)
	}
	files, totalFiles, err := db.Statistics.FileCounts(ctx)
	if err != nil || totalFiles != 92 || len(files) != 4 {
		t.Fatalf("FileCounts=%v total=%d err=%v", files, totalFiles, err)
	}

	// ON DELETE CASCADE from aio_works into aio_release_groups also updates correspondence counts.
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.aio_release_groups SET work_id=(SELECT id FROM aiosources.aio_works WHERE media_type='movie' LIMIT 1);
DELETE FROM aiosources.aio_works WHERE media_type='movie'`); err != nil {
		t.Fatal(err)
	}
	summary, err = db.IdentificationSummary(ctx)
	if err != nil || summary.CorrespondenceGroups != 0 || summary.CorrespondenceMembers != 0 || summary.CorrespondenceEnriched != 0 {
		t.Fatalf("ON DELETE CASCADE left stale correspondence counts: %+v, %v", summary, err)
	}
}

func TestPerProviderDecisionEpochsIncrementalRefreshAndMigration126(t *testing.T) {
	prevMin := decisionCountsCacheMinRows
	decisionCountsCacheMinRows = 1
	defer func() { decisionCountsCacheMinRows = prevMin }()

	ctx, db := releasedDatabase(t, 112)
	if err := db.migrateThrough(ctx, 125); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `
INSERT INTO aiosources.aio_works(media_type,tmdb_id,openlibrary_id,igdb_id,years) VALUES
 ('movie','3001','','','{2025}'),
 ('tv','3002','','','{2025}'),
 ('book',NULL,'OL3003W','','{2025}');
INSERT INTO aiosources.aio_trending_snapshots(period,category,rank,work_id,revision,torrents,episodes,seasons,score,score_unit)
SELECT 'week','videos',1,id,revision,5,0,0,5,'' FROM aiosources.aio_works WHERE tmdb_id='3001';
INSERT INTO aiosources.aio_trending_state(period,computed_at) VALUES('week',now());
INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
 ('alpha','m-1','{"title":"Alpha Movie"}'),
 ('alpha','b-1','{"title":"Alpha Book"}'),
 ('beta','t-1','{"title":"Beta Series 1"}'),
 ('beta','t-2','{"title":"Beta Series 2"}'),
 ('gamma','u-1','{"title":"Gamma Unmatched"}');
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
SELECT t.provider_id,t.source_id,t.fields_fingerprint,
 CASE t.source_id
  WHEN 'm-1' THEN (SELECT id FROM aiosources.aio_works WHERE tmdb_id='3001')
  WHEN 'b-1' THEN (SELECT id FROM aiosources.aio_works WHERE openlibrary_id='OL3003W')
  WHEN 't-1' THEN (SELECT id FROM aiosources.aio_works WHERE tmdb_id='3002')
  ELSE NULL
 END,
 CASE WHEN t.source_id IN ('m-1','b-1','t-1') THEN 1 ELSE 0 END,
 CASE WHEN t.source_id IN ('m-1','b-1','t-1') THEN 'matched' ELSE 'unmatched' END,
 'fixture'
FROM aiosources.torrents t;
DELETE FROM aiosources.aio_match_queue WHERE source_id<>'t-2';`); err != nil {
		t.Fatal(err)
	}

	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate 125 -> 126: %v", err)
	}
	// A later migration queues unmatched records for another decision.
	if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.aio_match_queue WHERE source_id<>'t-2'`); err != nil {
		t.Fatal(err)
	}

	var computedEpoch int64
	if err := db.pool.QueryRow(ctx, `SELECT extract(epoch FROM computed_at)::bigint FROM aiosources.aio_trending_state WHERE period='week'`).Scan(&computedEpoch); err != nil || computedEpoch != 0 {
		t.Fatalf("migration 126 did not mark trending snapshots stale: epoch=%d err=%v", computedEpoch, err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_trending_snapshots(period,category,rank,work_id,revision,torrents,episodes,seasons,score,score_unit)
SELECT 'week','videos',100,id,revision,1,0,0,1,'' FROM aiosources.aio_works WHERE tmdb_id='3002'`); err != nil {
		t.Fatalf("rank=100 rejected after migration 126: %v", err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_trending_snapshots(period,category,rank,work_id,revision,torrents,episodes,seasons,score,score_unit)
SELECT 'week','videos',101,id,revision,1,0,0,1,'' FROM aiosources.aio_works WHERE tmdb_id='3002'`); err == nil {
		t.Fatal("rank=101 should be rejected by constraint")
	}

	// Verify initial full compute and cached O(1) simple Explorer & Diagnostics counts.
	status, err := db.AIOStatus(ctx)
	if err != nil || status.Matched != 3 || status.Unmatched != 1 || status.MatchingPending != 1 || status.MatchedByType != (model.AIOMatchedByType{Videos: 2, Books: 1}) {
		t.Fatalf("initial status: %+v err=%v", status, err)
	}
	listed, err := db.Catalog.ListTorrents(ctx, model.ListOptions{ProviderID: "alpha,beta", Limit: 10})
	if err != nil || listed.Total != 4 || len(listed.Items) != 4 {
		t.Fatalf("ListTorrents simple provider count: %+v err=%v", listed, err)
	}
	pendingPage, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{Status: "pending", Limit: 10})
	if err != nil || pendingPage.Total != 1 || len(pendingPage.Items) != 1 || pendingPage.Items[0].SourceID != "t-2" {
		t.Fatalf("ListAIOMatchDiagnostics simple pending page: %+v err=%v", pendingPage, err)
	}
	emptyOffset, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{Status: "pending", Limit: 10, Offset: 5})
	if err != nil || emptyOffset.Total != 1 || len(emptyOffset.Items) != 0 {
		t.Fatalf("ListAIOMatchDiagnostics simple pending past-end: %+v err=%v", emptyOffset, err)
	}
	multiPage, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{Status: "pending,unmatched", Limit: 10})
	if err != nil || multiPage.Total != 2 || len(multiPage.Items) != 2 {
		t.Fatalf("ListAIOMatchDiagnostics simple multi-status: %+v err=%v", multiPage, err)
	}

	// Mutate ONLY beta: alpha, gamma, and global ('') epochs must stay untouched, and
	// incremental refresh must recompute beta cleanly without scanning other providers.
	epochsBefore, _, _, err := readDecisionEpochs(ctx, db.pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.aio_matches SET work_id=(SELECT id FROM aiosources.aio_works WHERE tmdb_id='3002'),revision=1,status='matched' WHERE provider_id='beta' AND source_id='t-2';
DELETE FROM aiosources.aio_match_queue WHERE provider_id='beta' AND source_id='t-2'`); err != nil {
		t.Fatal(err)
	}
	// Right after migration 126 only '' has an epoch row; mutating beta must mark ONLY beta dirty.
	epochsAfter, _, _, err := readDecisionEpochs(ctx, db.pool)
	if err != nil {
		t.Fatal(err)
	}
	if epochsAfter[""] != epochsBefore[""] || epochsAfter["alpha"] != epochsBefore["alpha"] || epochsAfter["gamma"] != epochsBefore["gamma"] || epochsAfter["beta"] == epochsBefore["beta"] {
		t.Fatalf("unexpected per-provider epochs after beta mutation: before=%v after=%v", epochsBefore, epochsAfter)
	}
	prevByProvider := map[string]decisionCountRow{"alpha": {total: 2}, "beta": {total: 2}, "gamma": {total: 1}}
	if got := dirtyDecisionProviders(epochsAfter, epochsBefore, prevByProvider); !slices.Equal(got, []string{"beta"}) {
		t.Fatalf("expected only beta dirty after upgraded single-provider mutation, got %v", got)
	}
	status, err = db.AIOStatus(ctx)
	if err != nil || status.Matched != 4 || status.MatchingPending != 0 || status.MatchedByType != (model.AIOMatchedByType{Videos: 3, Books: 1}) {
		t.Fatalf("incremental refresh after beta match: %+v err=%v", status, err)
	}

	// Simulate an upgraded database with empty per-provider epochs, warm the cache,
	// touch only alpha in aio_match_queue, and verify incremental refresh sees only alpha dirty.
	if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.decision_epochs WHERE provider_id <> ''`); err != nil {
		t.Fatal(err)
	}
	db.invalidateDecisionCounts()
	if _, err := db.AIOStatus(ctx); err != nil {
		t.Fatal(err)
	}
	warmSnap, ok := db.cachedDecisionCounts(ctx, db.pool)
	if !ok {
		t.Fatal("expected warm decision counts cache after deleting non-empty epochs")
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_match_queue(provider_id,source_id) VALUES('alpha','m-1')`); err != nil {
		t.Fatal(err)
	}
	queuedEpochs, _, _, err := readDecisionEpochs(ctx, db.pool)
	if err != nil {
		t.Fatal(err)
	}
	if got := dirtyDecisionProviders(queuedEpochs, warmSnap.providerEpochs, warmSnap.byProvider); !slices.Equal(got, []string{"alpha"}) {
		t.Fatalf("expected only alpha dirty on queue insert, got %v", got)
	}
	status, err = db.AIOStatus(ctx)
	if err != nil || status.Matched != 3 || status.MatchingPending != 1 {
		t.Fatalf("incremental refresh after alpha queue insert: %+v err=%v", status, err)
	}
	if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.aio_match_queue WHERE provider_id='alpha' AND source_id='m-1'`); err != nil {
		t.Fatal(err)
	}
	status, err = db.AIOStatus(ctx)
	if err != nil || status.Matched != 4 || status.MatchingPending != 0 {
		t.Fatalf("incremental refresh after alpha queue delete: %+v err=%v", status, err)
	}

	// Deleting all torrents of gamma removes gamma from provider stats cleanly with zero scan.
	if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.torrents WHERE provider_id='gamma'`); err != nil {
		t.Fatal(err)
	}
	status, err = db.AIOStatus(ctx)
	if err != nil || status.Matched != 4 || status.Unmatched != 0 || status.MatchingPending != 0 {
		t.Fatalf("incremental refresh after deleting gamma: %+v err=%v", status, err)
	}
	stats, err := db.SourceTorrentStats(ctx, []string{"alpha", "beta", "gamma"})
	if err != nil || stats.Totals.Imported != 4 || stats.Items[2].Imported != 0 || stats.Items[2].Unmatched != 0 {
		t.Fatalf("source stats after deleting gamma: %+v err=%v", stats, err)
	}
}

func TestDecisionEpochCleanupKeepsTheLatestAndUnsettledChanges(t *testing.T) {
	ctx, db := sharingDatabase(t)
	older, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(older)
	if _, err = older.Exec(ctx, `SELECT pg_current_xact_id()`); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err = db.pool.Exec(ctx, `INSERT INTO aiosources.decision_epochs(provider_id,txid) VALUES('alpha',pg_current_xact_id()),('beta',pg_current_xact_id())`); err != nil {
			t.Fatal(err)
		}
	}
	before, _, _, err := readDecisionEpochs(ctx, db.pool)
	if err != nil {
		t.Fatal(err)
	}
	db.decisions.mu.Lock()
	db.decisions.epochCount = decisionCountsMaxEpochRows + 1
	db.decisions.mu.Unlock()
	db.pruneDecisionEpochsIfNeeded(ctx, db.pool)
	if kept, _, _, err := readDecisionEpochs(ctx, db.pool); err != nil || kept["alpha"] != before["alpha"] || kept["beta"] != before["beta"] {
		t.Fatalf("cleanup removed changes newer than a running transaction: before=%v after=%v err=%v", before, kept, err)
	}
	postgres.Rollback(older)
	// Transactions of the other test databases also count as running.
	for {
		db.pruneDecisionEpochsIfNeeded(ctx, db.pool)
		after, _, _, err := readDecisionEpochs(ctx, db.pool)
		if err != nil {
			t.Fatal("cleanup kept obsolete changes", after, err)
		}
		if after["alpha"].count == 1 && after["beta"].count == 1 {
			if after["alpha"].maxID != before["alpha"].maxID || after["beta"].maxID != before["beta"].maxID {
				t.Fatalf("cleanup removed the latest changes: before=%v after=%v", before, after)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestDirtyDecisionProvidersUpgradedAndChangedCases(t *testing.T) {
	prevProviders := map[string]decisionCountRow{
		"untouched": {total: 100},
		"first":     {total: 20},
		"missing":   {total: 10},
		"changed":   {total: 30},
		"same":      {total: 40},
	}
	prevEpochs := map[string]decisionEpochWatermark{
		"":        {count: 1, minID: 1, maxID: 1, sumID: 1},
		"missing": {count: 1, minID: 2, maxID: 2, sumID: 2},
		"changed": {count: 1, minID: 3, maxID: 3, sumID: 3},
		"same":    {count: 1, minID: 4, maxID: 4, sumID: 4},
	}
	curEpochs := map[string]decisionEpochWatermark{
		"":        {count: 1, minID: 1, maxID: 1, sumID: 1},
		"first":   {count: 1, minID: 5, maxID: 5, sumID: 5},
		"changed": {count: 2, minID: 3, maxID: 6, sumID: 9},
		"same":    {count: 1, minID: 4, maxID: 4, sumID: 4},
	}
	want := []string{"changed", "first", "missing"}
	if got := dirtyDecisionProviders(curEpochs, prevEpochs, prevProviders); !slices.Equal(got, want) {
		t.Fatalf("dirtyDecisionProviders() = %v, want %v", got, want)
	}
}

func TestDecisionCountsPreservesFlightAcrossCallerTimeoutAndExpiresWhenAbandoned(t *testing.T) {
	ctx, db := sharingDatabase(t)
	publishSharingRow(t, ctx, db, "alpha", "one", `{"title":"Grace Test"}`, nil)

	lock, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(lock)
	if _, err := lock.Exec(ctx, `LOCK TABLE aiosources.aio_matches IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	prevGrace := decisionCountsDetachGrace
	decisionCountsDetachGrace = 2 * time.Second
	defer func() { decisionCountsDetachGrace = prevGrace }()

	firstCtx, firstCancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer firstCancel()
	if _, err := db.IdentificationCoverage(firstCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded on locked read, got %v", err)
	}
	db.decisions.mu.Lock()
	flight := db.decisions.flight
	db.decisions.mu.Unlock()
	if flight == nil {
		t.Fatal("caller deadline canceled shared flight instead of keeping grace window")
	}

	if err := lock.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	status, err := db.IdentificationCoverage(ctx)
	if err != nil || status.MatchingPending != 1 {
		t.Fatalf("retry during grace window did not complete shared flight: %+v %v", status, err)
	}

	db.invalidateDecisionCounts()
	lock2, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(lock2)
	if _, err := lock2.Exec(ctx, `LOCK TABLE aiosources.aio_matches IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	decisionCountsDetachGrace = 100 * time.Millisecond
	abandonedCtx, abandonedCancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer abandonedCancel()
	if _, err := db.IdentificationCoverage(abandonedCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded on abandoned read, got %v", err)
	}
	db.decisions.mu.Lock()
	abandonedFlight := db.decisions.flight
	db.decisions.mu.Unlock()
	if abandonedFlight == nil {
		t.Fatal("expected abandoned flight to enter grace window")
	}
	select {
	case <-abandonedFlight.done:
		if abandonedFlight.err == nil {
			t.Fatal("expected abandoned flight to stop with error after grace window")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("abandoned flight did not terminate after grace window expired")
	}
}

func TestDecisionCountSlicesClampsToAvailablePoolSlots(t *testing.T) {
	prevMin := decisionCountsParallelMinRows
	decisionCountsParallelMinRows = 50
	defer func() { decisionCountsParallelMinRows = prevMin }()

	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields)
SELECT 'alpha','row-'||n::text,jsonb_build_object('title','Release '||n) FROM generate_series(1,120) n`); err != nil {
		t.Fatal(err)
	}

	pool := db.workerPool()
	holdCount := int(pool.Config().MaxConns) - 1
	held := make([]*pgxpool.Conn, 0, holdCount)
	defer func() {
		for _, conn := range held {
			conn.Release()
		}
	}()
	for range holdCount {
		conn, err := pool.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, conn)
	}

	deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	snap, err := db.computeDecisionCounts(deadline)
	if err != nil || snap.totals.total != 120 {
		t.Fatalf("computeDecisionCounts stalled or lost rows with 1 free pool slot: %+v %v", snap.totals, err)
	}
}

func TestDecisionCountsSerializesRapidDoubleCancellation(t *testing.T) {
	ctx, db := sharingDatabase(t)
	publishSharingRow(t, ctx, db, "alpha", "one", `{"title":"Double Cancel"}`, nil)

	blocker := make(chan struct{})
	flight1 := &decisionCountFlight{
		done:   blocker,
		cancel: func() {},
	}
	db.decisions.mu.Lock()
	db.decisions.runningDone = flight1.done
	db.decisions.mu.Unlock()

	f2Ctx, f2Cancel := context.WithCancel(ctx)
	f2Done := make(chan error, 1)
	go func() {
		_, err := db.IdentificationCoverage(f2Ctx)
		f2Done <- err
	}()
	for {
		db.decisions.mu.Lock()
		started := db.decisions.flight != nil && db.decisions.flight.waiters == 1
		db.decisions.mu.Unlock()
		if started {
			break
		}
		time.Sleep(time.Millisecond)
	}
	db.decisions.mu.Lock()
	f2 := db.decisions.flight
	db.decisions.mu.Unlock()
	f2Cancel()
	if err := <-f2Done; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected flight 2 canceled, got %v", err)
	}
	<-f2.done

	db.decisions.mu.Lock()
	running := db.decisions.runningDone
	db.decisions.mu.Unlock()
	if running != blocker {
		t.Fatal("canceled waiting flight 2 cleared decisionRunningDone before flight 1 finished")
	}

	f3Done := make(chan error, 1)
	go func() {
		status, err := db.IdentificationCoverage(ctx)
		if err == nil && status.MatchingPending != 1 {
			err = errors.New("unexpected pending count")
		}
		f3Done <- err
	}()
	select {
	case err := <-f3Done:
		t.Fatalf("flight 3 did not wait for flight 1 to finish: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(blocker)
	select {
	case err := <-f3Done:
		if err != nil {
			t.Fatalf("flight 3 failed after flight 1 completed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("flight 3 did not proceed after flight 1 completed")
	}
}
