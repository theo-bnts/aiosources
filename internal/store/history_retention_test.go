package store

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/retention"
)

const historyBatchSize = 5000

func ageCollectionHistory(t *testing.T, ctx context.Context, db *Store, id string) {
	t.Helper()
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SELECT set_config('aiosources.history_retention','on',true)`); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`UPDATE aiosources.runs SET created_at=created_at-interval '8 days',started_at=started_at-interval '8 days',finished_at=finished_at-interval '8 days' WHERE id=$1`,
		`UPDATE aiosources.torrents SET first_seen_at=first_seen_at-interval '8 days',last_seen_at=last_seen_at-interval '8 days',collection_verified_at=collection_verified_at-interval '8 days' WHERE raw_id IN (SELECT id FROM aiosources.raw_records WHERE run_id=$1)`,
		`UPDATE aiosources.pages SET created_at=created_at-interval '8 days' WHERE run_id=$1`,
		`UPDATE aiosources.raw_records SET created_at=created_at-interval '8 days' WHERE run_id=$1`,
		`UPDATE aiosources.events SET created_at=created_at-interval '8 days' WHERE run_id=$1`,
		`UPDATE aiosources.activity_logs SET created_at=created_at-interval '8 days' WHERE run_id=$1`,
		`UPDATE aiosources.torrent_history SET occurred_at=occurred_at-interval '8 days' WHERE run_id=$1`,
	} {
		if _, err = tx.Exec(ctx, query, id); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func drainHistory(t *testing.T, ctx context.Context, db *Store) {
	t.Helper()
	for range 12 {
		removed, err := db.Retention.PruneHistory(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if removed == 0 {
			return
		}
	}
	t.Fatal("history cleanup did not settle")
}

func TestDiagnosticRetentionCommitsWhileCatalogPublicationIsBusy(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.activity_logs(event_id,level,kind,message,created_at) VALUES('old-log','info','service.started','Started',now()-interval '8 days')`); err != nil {
		t.Fatal(err)
	}
	publisher, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(publisher)
	if _, err = publisher.Exec(ctx, `SELECT pg_advisory_xact_lock($1,$2)`, postgres.MigrationLockNamespace, postgres.CatalogPublicationLockID); err != nil {
		t.Fatal(err)
	}
	pass, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	removed, err := db.Retention.PruneHistory(pass)
	if err != nil || removed != 1 {
		t.Fatalf("catalog publication delayed diagnostic cleanup: %d %v", removed, err)
	}
	var left int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.activity_logs WHERE event_id='old-log'`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("diagnostic cleanup did not commit: %d %v", left, err)
	}
}

func TestHistoryRetentionPreservesPublishedDataAndCollectionBaseline(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	provider := model.Provider{ID: "retained-source", Adapter: "http_json"}
	run := mirrorClaim(t, ctx, db, provider, model.ModeFull)
	run, err := db.SavePage(ctx, run, model.Page{Items: []model.Record{coverageRecord("published")}, Done: true}, "finished-page")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, run, model.StatusSucceeded)
	before := mirrorRows(t, ctx, db, provider.ID)["published"]
	ageCollectionHistory(t, ctx, db, run.ID)
	var queueBefore int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_match_queue`).Scan(&queueBefore); err != nil {
		t.Fatal(err)
	}
	drainHistory(t, ctx, db)
	after := mirrorRows(t, ctx, db, provider.ID)["published"]
	if !reflect.DeepEqual(before.Fields, after.Fields) || after.RawID != nil || after.SourceID != "published" {
		t.Fatalf("history cleanup changed publication: before=%+v after=%+v", before, after)
	}
	if _, err = db.Runs.GetRun(ctx, run.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expired run remains: %v", err)
	}
	known, err := db.Known(ctx, provider.ID, []string{"published"}, time.Now().Add(time.Second))
	if err != nil || !known["published"] {
		t.Fatalf("expiry lost a successful boundary: %v %v", known, err)
	}
	next, err := db.Runs.EnqueueRun(ctx, model.Run{ProviderID: provider.ID, Config: provider, Mode: model.ModeIncremental})
	if err != nil || next.Mode != model.ModeIncremental || next.InitialFull {
		t.Fatalf("expiry restarted initial Full: %+v %v", next, err)
	}
	var queueAfter int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_match_queue`).Scan(&queueAfter); err != nil || queueAfter != queueBefore {
		t.Fatalf("expiry created false identification work: %d %d %v", queueBefore, queueAfter, err)
	}
	for _, table := range []string{"raw_records", "pages", "events", "torrent_history"} {
		var count int
		if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.`+table).Scan(&count); err != nil || (table != "events" && count != 0) {
			t.Fatalf("old %s retained: %d %v", table, count, err)
		}
	}
}

func TestHistoryRetentionPreservesOldFullRecoveryAndCoverage(t *testing.T) {
	for _, status := range []model.RunStatus{model.StatusRunning, model.StatusPaused, model.StatusFailed, model.StatusCancelled} {
		t.Run(string(status), func(t *testing.T) {
			ctx, endpoint, db := activityDatabase(t)
			provider := model.Provider{ID: "unfinished", Adapter: "http_json"}
			run := mirrorClaim(t, ctx, db, provider, model.ModeFull)
			cursor := json.RawMessage(`{"page":2}`)
			run, err := db.SavePage(ctx, run, model.Page{Items: []model.Record{coverageRecord("first", "root")}, Next: cursor, Metadata: map[string]any{"traversal_phase": "options_list", "fingerprint_scope": "root-filter", "total": 1}}, "first-page")
			if err != nil {
				t.Fatal(err)
			}
			if status != model.StatusRunning {
				reason := model.PauseReason("")
				if status == model.StatusPaused {
					reason = model.PauseBudget
				}
				if _, err = db.FinishRun(ctx, run.ID, status, "", reason); err != nil {
					t.Fatal(err)
				}
			}
			ageCollectionHistory(t, ctx, db, run.ID)
			drainHistory(t, ctx, db)
			if live := mirrorRows(t, ctx, db, provider.ID); len(live) != 0 {
				t.Fatal("cleanup published unfinished staging")
			}
			var staged, raw int
			if err = db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.staged_torrents WHERE run_id=$1 AND raw_id IS NULL),(SELECT count(*) FROM aiosources.raw_records WHERE run_id=$1)`, run.ID).Scan(&staged, &raw); err != nil || staged != 1 || raw != 0 {
				t.Fatalf("staging or expired records changed: %d %d %v", staged, raw, err)
			}
			if complete, e := db.Runs.FilterComplete(ctx, run.ID, "root", []string{"root-filter"}); e != nil || !complete {
				t.Fatalf("expiry lost filter evidence: %v %v", complete, e)
			}
			if status == model.StatusRunning {
				if _, err = db.FinishRun(ctx, run.ID, model.StatusPaused, "", model.PauseBudget); err != nil {
					t.Fatal(err)
				}
			}
			db.Close()
			reopened, e := Open(ctx, endpoint)
			if e != nil {
				t.Fatal(e)
			}
			defer reopened.Close()
			if _, err = reopened.Runs.ResumeRun(ctx, run.ID); err != nil {
				t.Fatal(err)
			}
			resumed, e := reopened.ClaimNext(ctx)
			if e != nil || resumed == nil {
				t.Fatalf("resume: %+v %v", resumed, e)
			}
			if string(resumed.Cursor) != `{"page": 2}` || resumed.DistinctRecords != 1 {
				t.Fatalf("checkpoint changed: %+v", resumed)
			}
			_, err = reopened.SavePage(ctx, *resumed, model.Page{Items: []model.Record{coverageRecord("first", "root")}, Next: json.RawMessage(`{"page":3}`)}, "first-page")
			if !errors.Is(err, model.ErrStalled) {
				t.Fatalf("expiry lost duplicate-page detection: %v", err)
			}
			saved, e := reopened.Runs.GetRun(ctx, run.ID)
			if e != nil {
				t.Fatal(e)
			}
			saved, err = reopened.SavePage(ctx, saved, model.Page{Items: []model.Record{coverageRecord("second", "root")}, Done: true}, "second-page")
			if err != nil {
				t.Fatal(err)
			}
			mirrorFinish(t, ctx, reopened, saved, model.StatusSucceeded)
			if live := mirrorRows(t, ctx, reopened, provider.ID); len(live) != 2 || live["first"].Fields["title"] == nil {
				t.Fatalf("resumed publication lost committed staging: %+v", live)
			}
		})
	}
}

func TestHistoryRetentionIsBoundedAndCancellationRollsBack(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	// This scenario verifies the optional complete processing history.
	setStorageMode(t, ctx, db, model.StorageFull)
	run := mirrorClaim(t, ctx, db, model.Provider{ID: "bounded", Adapter: "http_json"}, model.ModeFull)
	run, err := db.SavePage(ctx, run, model.Page{Items: []model.Record{coverageRecord("staged")}, Next: json.RawMessage(`{"page":2}`)}, "first")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.FinishRun(ctx, run.ID, model.StatusPaused, "", model.PauseBudget); err != nil {
		t.Fatal(err)
	}
	if _, err = db.pool.Exec(ctx, `INSERT INTO aiosources.raw_records(run_id,provider_id,source_id,page_id,page_index,raw,content_type,created_at)
 SELECT $1,'bounded',n::text,(SELECT id FROM aiosources.pages WHERE run_id=$1 LIMIT 1),1,'','application/json',now() FROM generate_series(1,$2::int) n`, run.ID, historyBatchSize); err != nil {
		t.Fatal(err)
	}
	ageCollectionHistory(t, ctx, db, run.ID)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = db.Retention.PruneHistory(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled cleanup: %v", err)
	}
	var count int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.raw_records`).Scan(&count); err != nil || count != historyBatchSize+1 {
		t.Fatalf("cancelled cleanup removed content: %d %v", count, err)
	}
	if _, err = db.Retention.PruneHistory(ctx); err != nil {
		t.Fatal(err)
	}
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.raw_records`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("cleanup exceeded its record batch: %d %v", count, err)
	}
	drainHistory(t, ctx, db)
}

func TestHistoryRetentionPreservesMetadataParentAndRetryGeneration(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	provider := metadataSource("metadata-parent")
	provider.Traversal.MetadataAfterIncremental = true
	parent := mirrorClaim(t, ctx, db, provider, model.ModeIncremental)
	parent, err := db.SavePage(ctx, parent, model.Page{Items: []model.Record{coverageRecord("new")}, Done: true}, "listing")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, parent, model.StatusSucceeded)
	ageCollectionHistory(t, ctx, db, parent.ID)
	drainHistory(t, ctx, db)
	child, err := db.ClaimNext(ctx)
	if err != nil || child == nil || child.MetadataParentRunID != parent.ID {
		t.Fatalf("follow-up was lost: %+v %v", child, err)
	}
	candidates, err := db.MetadataCandidates(ctx, *child, "", 10)
	if err != nil || len(candidates) != 1 || candidates[0].SourceID != "new" {
		t.Fatalf("expired parent lost follow-up membership: %+v %v", candidates, err)
	}
	if _, err = db.FinishRun(ctx, child.ID, model.StatusFailed, "temporary failure", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Runs.ResumeRun(ctx, child.ID); err != nil {
		t.Fatal(err)
	}
	attempt, err := db.Runs.CoverageAttempt(ctx, child.ID)
	if err != nil || attempt == "" {
		t.Fatalf("missing retry generation: %q %v", attempt, err)
	}
	ageCollectionHistory(t, ctx, db, child.ID)
	drainHistory(t, ctx, db)
	if after, e := db.Runs.CoverageAttempt(ctx, child.ID); e != nil || after != attempt {
		t.Fatalf("event expiry lost retry generation: %q %q %v", attempt, after, e)
	}
}

func TestHistoryRetentionCompactsCatalogWithoutChangingRecentSnapshots(t *testing.T) {
	ctx, db := sharingDatabase(t)
	publishSharingRow(t, ctx, db, "shared", "a", `{"title":"A original"}`, nil)
	publishSharingRow(t, ctx, db, "shared", "b", `{"title":"B original"}`, nil)
	grant := sharingGrant(t, ctx, db)
	oldPage := sharingPage(t, ctx, db, grant, CatalogPageRequest{Limit: 1})
	oldFull := sharingPage(t, ctx, db, grant, CatalogPageRequest{})
	publishSharingRow(t, ctx, db, "shared", "a", `{"title":"A at boundary"}`, nil)
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SELECT set_config('aiosources.history_retention','on',true); UPDATE aiosources.catalog_journal SET recorded_at=now()-interval '8 days'`); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	publishSharingRow(t, ctx, db, "shared", "c", `{"title":"C recent"}`, nil)
	recent := sharingPage(t, ctx, db, grant, CatalogPageRequest{Limit: 1})
	recentFull := sharingPage(t, ctx, db, grant, CatalogPageRequest{})
	publishSharingRow(t, ctx, db, "shared", "a", `{"title":"A after snapshot"}`, nil)
	drainHistory(t, ctx, db)
	if _, err = db.CatalogPage(ctx, grant.Share.ID, grant.Password, CatalogPageRequest{Cursor: oldPage.NextCursor}); !errors.Is(err, ErrCatalogExpired) {
		t.Fatalf("expired cursor was accepted: %v", err)
	}
	reset := sharingPage(t, ctx, db, grant, CatalogPageRequest{Checkpoint: oldFull.Checkpoint})
	if reset.Mode != "full" || len(reset.Items) != 3 {
		t.Fatalf("old checkpoint did not restart authoritatively: %+v", reset)
	}
	next := sharingPage(t, ctx, db, grant, CatalogPageRequest{Cursor: recent.NextCursor})
	if len(next.Items) != 1 || next.Items[0].Fields["title"] != "A at boundary" {
		t.Fatalf("compaction changed a recent snapshot: %+v", next)
	}
	delta := sharingPage(t, ctx, db, grant, CatalogPageRequest{Checkpoint: recentFull.Checkpoint})
	if delta.Mode != "incremental" || len(delta.Items) != 1 || delta.Items[0].Fields["title"] != "A after snapshot" {
		t.Fatalf("recent delta changed: %+v", delta)
	}
	var count int
	if err = db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.catalog_journal)+(SELECT count(*) FROM aiosources.catalog_baselines)`).Scan(&count); err != nil || count != 4 {
		t.Fatalf("old duplicate versions remain: %d %v", count, err)
	}
	if _, err = db.pool.Exec(ctx, `DELETE FROM aiosources.catalog_journal`); err == nil {
		t.Fatal("cleanup left the journal mutable")
	}
}

func TestHistoryRetentionCatalogRemainsCompleteAcrossCleanupBatches(t *testing.T) {
	ctx, db := sharingDatabase(t)
	grant := sharingGrant(t, ctx, db)
	publishSharingRow(t, ctx, db, "shared", "a", `{"title":"A original"}`, nil)
	publishSharingRow(t, ctx, db, "shared", "b", `{"title":"B original"}`, nil)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.catalog_journal(provider_id,source_id,origin,fields,deleted)
SELECT 'shared','a',original.origin,jsonb_build_object('title','A version '||version),FALSE
FROM generate_series(1,$1::integer) version CROSS JOIN LATERAL (
 SELECT origin FROM aiosources.catalog_journal WHERE provider_id='shared' AND source_id='a' ORDER BY sequence LIMIT 1
) original`, historyBatchSize); err != nil {
		t.Fatal(err)
	}
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SELECT set_config('aiosources.history_retention','on',true);
UPDATE aiosources.catalog_journal SET recorded_at=now()-interval '8 days'`); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	publishSharingRow(t, ctx, db, "shared", "a", `{"title":"A current"}`, nil)
	page := sharingPage(t, ctx, db, grant, CatalogPageRequest{Limit: 1})
	if _, err = db.Retention.PruneHistory(ctx); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.catalog_journal WHERE recorded_at<now()-interval '7 days'`).Scan(&remaining); err != nil || remaining != 2 {
		t.Fatalf("first cleanup was not bounded: %d %v", remaining, err)
	}
	next := sharingPage(t, ctx, db, grant, CatalogPageRequest{Cursor: page.NextCursor})
	if len(next.Items) != 1 || next.Items[0].Fields["title"] != "A current" {
		t.Fatalf("partial cleanup changed the paged snapshot: %+v", next)
	}
	drainHistory(t, ctx, db)
	full := sharingPage(t, ctx, db, grant, CatalogPageRequest{})
	if len(full.Items) != 2 || full.Items[0].Fields["title"] != "B original" || full.Items[1].Fields["title"] != "A current" {
		t.Fatalf("later cleanup lost a live catalog copy: %+v", full)
	}
	if err = db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.catalog_baselines)+(SELECT count(*) FROM aiosources.catalog_journal)`).Scan(&remaining); err != nil || remaining != 3 {
		t.Fatalf("expired versions remain: %d %v", remaining, err)
	}
}

func TestHistoryRetentionExpiresOperationsLogsAndIdleStremioRequests(t *testing.T) {
	ctx, db := sharingDatabase(t)
	old, err := db.Operations.BeginOperation(ctx, model.OperationRun{Kind: "matching", Service: "local", Trigger: "manual"}, "matcher")
	if err != nil {
		t.Fatal(err)
	}
	old.Status = "succeeded"
	if err = db.Operations.SaveOperation(ctx, old); err != nil {
		t.Fatal(err)
	}
	active, err := db.Operations.BeginOperation(ctx, model.OperationRun{Kind: "metadata", Service: "tmdb", Trigger: "automatic"}, "metadata")
	if err != nil {
		t.Fatal(err)
	}
	for _, age := range []time.Duration{8 * 24 * time.Hour, 6 * 24 * time.Hour} {
		if err = db.RecordStremioRequest(ctx, model.StremioRequest{CreatedAt: time.Now().Add(-age), MediaType: "movie", Resource: "imdb:tt123", Outcome: "empty"}); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Activity.RecordActivity(ctx, "info", "service.started", "", "", "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.operation_runs SET created_at=created_at-interval '8 days',updated_at=updated_at-interval '8 days',finished_at=finished_at-interval '8 days'; UPDATE aiosources.operation_events SET created_at=created_at-interval '8 days'; UPDATE aiosources.activity_logs SET created_at=created_at-interval '8 days'; INSERT INTO aiosources.stremio_requests(created_at,media_type,resource,duration_ms,outcome,matched,eligible,invalid_hash,wrong_episode,private_unavailable,file_unavailable,returned,truncated,results) VALUES(now()-interval '8 days','movie','imdb:tt123',1,'empty',0,0,0,0,0,0,0,false,'[]')`); err != nil {
		t.Fatal(err)
	}
	drainHistory(t, ctx, db)
	if _, err = db.Operations.Operation(ctx, old.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("closed operation remains: %v", err)
	}
	if current, e := db.Operations.Operation(ctx, active.ID); e != nil || current.Status != "running" {
		t.Fatalf("cleanup expired active work: %+v %v", current, e)
	}
	logs, e := db.Activity.Logs(ctx, model.LogOptions{ListOptions: model.ListOptions{Limit: 50}})
	if e != nil || logs.Total != 0 {
		t.Fatalf("old logs remain: %+v %v", logs, e)
	}
	stats, e := db.Statistics.StremioStatistics(ctx)
	if e != nil || stats.Requests != 1 {
		t.Fatalf("idle requests were not purged: %+v %v", stats, e)
	}
}

func TestHistoryRetentionDetachesRecentReferencesToExpiredArchives(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	// This scenario verifies the optional complete processing history.
	setStorageMode(t, ctx, db, model.StorageFull)
	provider := model.Provider{ID: "archive-reference", Adapter: "http_json"}
	old := mirrorClaim(t, ctx, db, provider, model.ModeFull)
	old, err := db.SavePage(ctx, old, model.Page{Items: []model.Record{coverageRecord("same")}, Done: true}, "old-page")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, old, model.StatusSucceeded)
	var oldRaw, oldPage int64
	if err = db.pool.QueryRow(ctx, `SELECT id,page_id FROM aiosources.raw_records WHERE run_id=$1`, old.ID).Scan(&oldRaw, &oldPage); err != nil {
		t.Fatal(err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.raw_records SET raw='original',fields='{"title":"Original"}',payload_retained=TRUE WHERE id=$1`, oldRaw); err != nil {
		t.Fatal(err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.pages SET body='original',payload_retained=TRUE WHERE id=$1`, oldPage); err != nil {
		t.Fatal(err)
	}
	ageCollectionHistory(t, ctx, db, old.ID)
	recent := mirrorClaim(t, ctx, db, provider, model.ModePreview)
	recent, err = db.SavePage(ctx, recent, model.Page{Items: []model.Record{coverageRecord("same")}, Done: true}, "recent-page")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, recent, model.StatusSucceeded)
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.raw_records SET fields='{}',payload_id=$2,payload_retained=TRUE WHERE run_id=$1`, recent.ID, oldRaw); err != nil {
		t.Fatal(err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.pages SET payload_id=$2,payload_retained=TRUE WHERE run_id=$1`, recent.ID, oldPage); err != nil {
		t.Fatal(err)
	}
	drainHistory(t, ctx, db)
	for _, table := range []string{"raw_records", "pages"} {
		var count int
		if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.`+table+` WHERE run_id=$1 AND payload_id IS NULL AND NOT payload_retained`, recent.ID).Scan(&count); err != nil || count != 1 {
			t.Fatalf("recent %s lost its identity or retained an expired reference: %d %v", table, count, err)
		}
	}
	if _, err = db.Runs.GetRun(ctx, recent.ID); err != nil {
		t.Fatal("recent run expired", err)
	}
	if _, err = db.Runs.GetRun(ctx, old.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatal("expired run remains", err)
	}
}

func TestHistoryRetentionRollsBackWhenDiagnosticRowIsBusy(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	// This scenario verifies the optional complete processing history.
	setStorageMode(t, ctx, db, model.StorageFull)
	run := mirrorClaim(t, ctx, db, model.Provider{ID: "busy-publication", Adapter: "http_json"}, model.ModeFull)
	run, err := db.SavePage(ctx, run, model.Page{Items: []model.Record{coverageRecord("held")}, Next: json.RawMessage(`{"page":2}`)}, "held-page")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.FinishRun(ctx, run.ID, model.StatusPaused, "", model.PauseManual); err != nil {
		t.Fatal(err)
	}
	ageCollectionHistory(t, ctx, db, run.ID)
	reader, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(reader)
	if _, err = reader.Exec(ctx, `SELECT id FROM aiosources.raw_records WHERE run_id=$1 FOR UPDATE`, run.ID); err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if _, err = db.Retention.PruneHistory(deadline); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked cleanup did not respect its deadline: %v", err)
	}
	var count int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.raw_records WHERE run_id=$1`, run.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("interrupted cleanup partially committed: %d %v", count, err)
	}
	postgres.Rollback(reader)
	drainHistory(t, ctx, db)
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.raw_records WHERE run_id=$1`, run.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("cleanup did not retry safely: %d %v", count, err)
	}
}

func TestSucceededRunReleasesEphemeralWorkStateAndMetadataParentIdentities(t *testing.T) {
	ctx, _, db := activityDatabase(t)

	// 1. A succeeded run without metadata follow-up releases all run_* work tables immediately.
	plainProvider := model.Provider{ID: "plain-cleanup", Adapter: "http_json"}
	plain := mirrorClaim(t, ctx, db, plainProvider, model.ModeFull)
	page := model.Page{
		Position: "options:root:1",
		Items:    []model.Record{coverageRecord("one", "root"), coverageRecord("two", "root")},
		Metadata: map[string]any{"traversal_phase": "options_list", "total": 2, "fingerprint_scope": "root-filter"},
		Done:     true,
	}
	plain, err := db.SavePage(ctx, plain, page, "plain-page")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, plain, model.StatusSucceeded)
	for _, table := range []string{"run_progress_identities", "run_scope_memberships", "run_scope_counts", "run_scope_refresh_candidates", "run_record_identities"} {
		var left int
		if err = db.pool.QueryRow(ctx, "SELECT count(*) FROM aiosources."+table+" WHERE run_id=$1", plain.ID).Scan(&left); err != nil || left != 0 {
			t.Fatalf("succeeded run retained %s rows: %d %v", table, left, err)
		}
	}
	var filterLeft int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.run_filter_records WHERE page_id IN (SELECT id FROM aiosources.pages WHERE run_id=$1)`, plain.ID).Scan(&filterLeft); err != nil || filterLeft != 0 {
		t.Fatalf("succeeded run retained run_filter_records rows: %d %v", filterLeft, err)
	}

	// 2. A succeeded run with an unfinished metadata follow-up keeps ONLY its run_record_identities
	//    until the metadata child succeeds, then clears both parent and child identities.
	metaProvider := metadataSource("meta-cleanup")
	metaProvider.Traversal.MetadataAfterIncremental = true
	parent := mirrorClaim(t, ctx, db, metaProvider, model.ModeIncremental)
	parent, err = db.SavePage(ctx, parent, model.Page{Items: []model.Record{coverageRecord("fresh", "root")}, Done: true}, "meta-listing")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, parent, model.StatusSucceeded)
	var parentScopeLeft, parentProgressLeft, parentIdentitiesLeft int
	if err = db.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM aiosources.run_scope_memberships WHERE run_id=$1),
		(SELECT count(*) FROM aiosources.run_progress_identities WHERE run_id=$1),
		(SELECT count(*) FROM aiosources.run_record_identities WHERE run_id=$1)`, parent.ID).Scan(&parentScopeLeft, &parentProgressLeft, &parentIdentitiesLeft); err != nil {
		t.Fatal(err)
	}
	if parentScopeLeft != 0 || parentProgressLeft != 0 || parentIdentitiesLeft != 1 {
		t.Fatalf("unexpected parent work-state counts while metadata child is pending: scope=%d progress=%d identities=%d", parentScopeLeft, parentProgressLeft, parentIdentitiesLeft)
	}

	// Simulate pre-upgrade leftover rows on plain (succeeded, no child) and verify PruneHistory drains them
	// while still preserving parent's identities for its pending metadata child.
	for _, stmt := range []string{
		`INSERT INTO aiosources.run_progress_identities(run_id,source_id) VALUES($1,'legacy')`,
		`INSERT INTO aiosources.run_scope_memberships(run_id,scope_id,source_id) VALUES($1,'root','legacy')`,
		`INSERT INTO aiosources.run_record_identities(run_id,source_id) VALUES($1,'legacy')`,
	} {
		if _, err = db.pool.Exec(ctx, stmt, plain.ID); err != nil {
			t.Fatal(err)
		}
	}
	drainHistory(t, ctx, db)
	var legacyLeft int
	if err = db.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM aiosources.run_progress_identities WHERE run_id=$1)+
		(SELECT count(*) FROM aiosources.run_scope_memberships WHERE run_id=$1)+
		(SELECT count(*) FROM aiosources.run_record_identities WHERE run_id=$1)`, plain.ID).Scan(&legacyLeft); err != nil || legacyLeft != 0 {
		t.Fatalf("PruneHistory did not drain legacy succeeded run_* rows: %d %v", legacyLeft, err)
	}
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.run_record_identities WHERE run_id=$1`, parent.ID).Scan(&parentIdentitiesLeft); err != nil || parentIdentitiesLeft != 1 {
		t.Fatalf("PruneHistory dropped parent identities needed by queued metadata child: %d %v", parentIdentitiesLeft, err)
	}

	child, err := db.ClaimNext(ctx)
	if err != nil || child == nil || child.MetadataParentRunID != parent.ID {
		t.Fatalf("claim metadata child: %+v %v", child, err)
	}
	savedChild, err := db.SavePage(ctx, *child, model.Page{Done: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, savedChild, model.StatusSucceeded)
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.run_record_identities WHERE run_id IN ($1,$2)`, parent.ID, savedChild.ID).Scan(&parentIdentitiesLeft); err != nil || parentIdentitiesLeft != 0 {
		t.Fatalf("completing metadata child did not release parent/child identities: %d %v", parentIdentitiesLeft, err)
	}
}

func TestHistoryRetentionExpiresSupersededFailedFullStagingAndDiscardPreparation(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	provider := model.Provider{ID: "superseded-full", Adapter: "http_json"}

	// 1. First Full fails with staged data.
	failedOld := mirrorClaim(t, ctx, db, provider, model.ModeFull)
	failedOld, err := db.SavePage(ctx, failedOld, model.Page{Items: []model.Record{coverageRecord("a", "root"), coverageRecord("b", "root")}, Next: json.RawMessage(`{"page":2}`)}, "old-full")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, failedOld, model.StatusFailed)
	loadedFailed, err := db.Runs.GetRun(ctx, failedOld.ID)
	if err != nil || !loadedFailed.HasPreparedData {
		t.Fatalf("expected failed full run to report HasPreparedData=true: %+v %v", loadedFailed, err)
	}

	// 2. A successful Full supersedes the failed run.
	succeededNew := mirrorClaim(t, ctx, db, provider, model.ModeFull)
	succeededNew, err = db.SavePage(ctx, succeededNew, model.Page{Items: []model.Record{coverageRecord("a", "root"), coverageRecord("b", "root")}, Done: true}, "new-full")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, succeededNew, model.StatusSucceeded)

	// Even if the succeeded run is aged out of runs, the superseded failed run must not
	// reappear as a ghost awaiting import completion, and PruneHistory must drain it.
	ageCollectionHistory(t, ctx, db, succeededNew.ID)
	ageCollectionHistory(t, ctx, db, failedOld.ID)
	// Keep failedOld slightly older than succeededNew so collection_state.last_full_succeeded_at > failedOld.finished_at.
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.runs SET created_at=created_at-interval '1 day',finished_at=finished_at-interval '1 day' WHERE id=$1`, failedOld.ID); err != nil {
		t.Fatal(err)
	}
	if stats := sourceStats(t, ctx, db, provider.ID); stats.PendingImport != nil {
		t.Fatalf("superseded failed Full leaked into awaiting import completion: %+v", stats.PendingImport)
	}
	drainHistory(t, ctx, db)
	var stagedLeft int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.staged_torrents WHERE run_id=$1`, failedOld.ID).Scan(&stagedLeft); err != nil || stagedLeft != 0 {
		t.Fatalf("superseded expired failed Full kept staged_torrents: %d %v", stagedLeft, err)
	}
	if _, err = db.Runs.GetRun(ctx, failedOld.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("superseded expired failed Full run was not retired: %v", err)
	}

	// 3. A newer PAUSED Full started after the successful Full stays visible and retained
	//    until explicitly discarded via DiscardRunPreparation.
	pausedNew := mirrorClaim(t, ctx, db, provider, model.ModeFull)
	pausedNew, err = db.SavePage(ctx, pausedNew, model.Page{Items: []model.Record{coverageRecord("c", "root")}, Next: json.RawMessage(`{"page":2}`)}, "paused-full")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.FinishRun(ctx, pausedNew.ID, model.StatusPaused, "Page budget reached", model.PauseBudget); err != nil {
		t.Fatal(err)
	}
	if stats := sourceStats(t, ctx, db, provider.ID); stats.PendingImport == nil || stats.PendingImport.RunID != pausedNew.ID || stats.PendingImport.Torrents != 1 {
		t.Fatalf("newer paused Full was hidden: %+v", stats.PendingImport)
	}
	discarded, err := db.Runs.DiscardRunPreparation(ctx, pausedNew.ID)
	if err != nil || discarded.Status != model.StatusCancelled || discarded.HasPreparedData {
		t.Fatalf("DiscardRunPreparation failed: %+v %v", discarded, err)
	}
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.staged_torrents WHERE run_id=$1`, pausedNew.ID).Scan(&stagedLeft); err != nil || stagedLeft != 0 {
		t.Fatalf("DiscardRunPreparation left staged_torrents behind: %d %v", stagedLeft, err)
	}
	if stats := sourceStats(t, ctx, db, provider.ID); stats.PendingImport != nil {
		t.Fatalf("discarded Full still shown as awaiting import completion: %+v", stats.PendingImport)
	}
	if live := mirrorRows(t, ctx, db, provider.ID); len(live) != 2 {
		t.Fatalf("DiscardRunPreparation altered published catalog: %+v", live)
	}

	// 4. Stacked failed Full runs without any succeeded Full: older expired one drains,
	//    newest one remains recoverable.
	stackProvider := model.Provider{ID: "stacked-failed", Adapter: "http_json"}
	firstFail := mirrorClaim(t, ctx, db, stackProvider, model.ModeFull)
	firstFail, err = db.SavePage(ctx, firstFail, model.Page{Items: []model.Record{coverageRecord("x")}, Next: json.RawMessage(`{"page":2}`)}, "f1")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, firstFail, model.StatusFailed)
	secondFail := mirrorClaim(t, ctx, db, stackProvider, model.ModeFull)
	secondFail, err = db.SavePage(ctx, secondFail, model.Page{Items: []model.Record{coverageRecord("y")}, Next: json.RawMessage(`{"page":2}`)}, "f2")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, secondFail, model.StatusFailed)
	ageCollectionHistory(t, ctx, db, firstFail.ID)
	ageCollectionHistory(t, ctx, db, secondFail.ID)
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.runs SET created_at=created_at-interval '1 day',finished_at=finished_at-interval '1 day' WHERE id=$1`, firstFail.ID); err != nil {
		t.Fatal(err)
	}
	drainHistory(t, ctx, db)
	var firstStaged, secondStaged int
	if err = db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.staged_torrents WHERE run_id=$1),(SELECT count(*) FROM aiosources.staged_torrents WHERE run_id=$2)`, firstFail.ID, secondFail.ID).Scan(&firstStaged, &secondStaged); err != nil {
		t.Fatal(err)
	}
	if firstStaged != 0 || secondStaged != 1 {
		t.Fatalf("stacked failed Full cleanup unexpected: first=%d second=%d", firstStaged, secondStaged)
	}
}

func explainText(t *testing.T, ctx context.Context, db *Store, query string, args ...any) string {
	t.Helper()
	rows, err := db.pool.Query(ctx, "EXPLAIN "+query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN failed: %v\nquery: %s", err, query)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line string
		if err = rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}

func TestHistoryRetentionAvoidsSeqScanWithSingleRunStatistics(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	if _, err := db.pool.Exec(ctx, `
INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config,created_at,finished_at)
SELECT 'failed-'||lpad(i::text,4,'0'),'p1','P1','full','failed','r1','{"url":"https://example.test"}'::jsonb,
 now()-interval '20 days'+(i||' minutes')::interval,now()-interval '19 days'+(i||' minutes')::interval
FROM generate_series(1,40) i;
INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config,created_at,finished_at)
SELECT 'ok-'||lpad(i::text,4,'0'),'p2','P2','incremental','succeeded','r1','{"url":"https://example.test"}'::jsonb,
 now()-interval '2 days'+(i||' minutes')::interval,now()-interval '2 days'+((i+1)||' minutes')::interval
FROM generate_series(1,200) i;
INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config,created_at,finished_at)
VALUES('paused-only','p3','P3','full','paused','r1','{"url":"https://example.test"}'::jsonb,now()-interval '15 days',now()-interval '15 days');
INSERT INTO aiosources.staged_torrents(run_id,provider_id,source_id,fields)
SELECT 'paused-only','p3','s-'||i,jsonb_build_object('title',repeat('x',300))
FROM generate_series(1,4000) i;
INSERT INTO aiosources.run_scope_memberships(run_id,scope_id,source_id)
SELECT 'failed-0001','scope_1','m-'||i
FROM generate_series(1,4000) i;`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `VACUUM ANALYZE aiosources.runs,aiosources.staged_torrents,aiosources.run_catalog_entities,aiosources.run_scope_memberships`); err != nil {
		t.Fatal(err)
	}

	if plan := explainText(t, ctx, db, retention.DistinctPreparedRunIDsSQL()); strings.Contains(plan, "Seq Scan on staged_torrents") {
		t.Fatalf("distinctPreparedRunIDs fell back to Seq Scan on staged_torrents:\n%s", plan)
	}
	scopeTable := retention.WorkTable{Name: "run_scope_memberships", OrderBy: "w.source_id"}
	if plan := explainText(t, ctx, db, retention.DeleteLegacySucceededWorkBatchSQL(scopeTable, ""), historyBatchSize); strings.Contains(plan, "Seq Scan on run_scope_memberships") {
		t.Fatalf("legacy succeeded drain fell back to Seq Scan on run_scope_memberships:\n%s", plan)
	}
	if plan := explainText(t, ctx, db, retention.DeleteRunWorkBatchForIDsSQL(scopeTable), []string{"failed-0001"}, historyBatchSize); strings.Contains(plan, "Seq Scan on run_scope_memberships") {
		t.Fatalf("expired work-state drain fell back to Seq Scan on run_scope_memberships:\n%s", plan)
	}

	// Ensure run_catalog_entities is also tracked by distinctPreparedRunIDs and superseded cleanup.
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.run_catalog_entities(run_id,kind,identity,data) VALUES('failed-0002','torrent','id-1','{}'::jsonb)`); err != nil {
		t.Fatal(err)
	}
	drainHistory(t, ctx, db)

	var pausedStaged, expiredFailed, entityLeft, scopeLeft int
	if err := db.pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM aiosources.staged_torrents WHERE run_id='paused-only'),
 (SELECT count(*) FROM aiosources.runs WHERE id LIKE 'failed-%'),
 (SELECT count(*) FROM aiosources.run_catalog_entities),
 (SELECT count(*) FROM aiosources.run_scope_memberships)`).Scan(&pausedStaged, &expiredFailed, &entityLeft, &scopeLeft); err != nil {
		t.Fatal(err)
	}
	if pausedStaged != 4000 || expiredFailed != 0 || entityLeft != 0 || scopeLeft != 0 {
		t.Fatalf("unexpected post-prune counts: pausedStaged=%d expiredFailed=%d entityLeft=%d scopeLeft=%d", pausedStaged, expiredFailed, entityLeft, scopeLeft)
	}
}

func TestRetentionRemovesOutdatedAvailabilityAndConnectionRequests(t *testing.T) {
	ctx, db := sharingDatabase(t)
	hash := strings.Repeat("a", 40)
	grant, err := db.Sharing.CreateShare(ctx, model.ShareInput{Format: "torznab", Name: "Client", Scope: "all", Enabled: true, Fields: CatalogFields()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.pool.Exec(ctx, `INSERT INTO aiosources.share_requests(id,share_id,requested_at,lease_until) VALUES
 ('old',$1,now()-interval '2 days',NULL),('abandoned',$1,now()-interval '2 days',now()-interval '1 day'),
 ('active',$1,now()-interval '2 days',now()+interval '1 minute'),('recent',$1,now(),NULL)`, grant.Share.ID); err != nil {
		t.Fatal(err)
	}
	for age, key := range map[string]string{"32 days": "old", "29 days": "kept"} {
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_availability(service,account,hash,cached,checked_at) VALUES('torbox',$1,$2,true,now()-$3::text::interval)`, key, hash, age); err != nil {
			t.Fatal(err)
		}
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_resources(service,account,resource,hashes,checked_at,last_attempt) VALUES('torbox',$1,'movie:1','{}',now()-$2::text::interval,now())`, key, age); err != nil {
			t.Fatal(err)
		}
		service := map[string]string{"old": "torbox", "kept": "alldebrid"}[key]
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_shared_availability(service,hash,cached,checked_at,files) VALUES($1,$2,true,now()-$3::text::interval,'[]')`, service, hash, age); err != nil {
			t.Fatal(err)
		}
	}
	drainHistory(t, ctx, db)
	for query, want := range map[string]string{
		`SELECT string_agg(id,',' ORDER BY id) FROM aiosources.share_requests`:   "active,recent",
		`SELECT string_agg(account,',') FROM aiosources.aio_availability`:        "kept",
		`SELECT string_agg(account,',') FROM aiosources.aio_resources`:           "kept",
		`SELECT string_agg(service,',') FROM aiosources.aio_shared_availability`: "alldebrid",
	} {
		var got string
		if err := db.pool.QueryRow(ctx, query).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %q, %v", query, got, err)
		}
	}
}
