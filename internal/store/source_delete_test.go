package store

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/settings"
)

func TestDeleteSourceDataPurgesOwnedDataWithoutBroadeningAccess(t *testing.T) {
	ctx, db := sharingDatabase(t)
	all := sharingGrant(t, ctx, db)
	only := sharingGrant(t, ctx, db, "removed")
	mixed := sharingGrant(t, ctx, db, "removed", "retained")
	private, err := db.Sharing.CreateShare(ctx, model.ShareInput{Name: "Private source selection", Format: "stremio", Enabled: true, Scope: "selected", SourceIDs: []string{"removed"}, Fields: CatalogFields(), StreamPreferences: &model.StreamPreferences{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"removed", "retained"} {
		provider := model.Provider{ID: id, Adapter: "http_json"}
		run := mirrorClaim(t, ctx, db, provider, model.ModeFull)
		var err error
		run, err = db.SavePage(ctx, run, model.Page{Items: []model.Record{{SourceID: "one", Fields: map[string]any{"title": "Synthetic release"}, CoverageScopes: []string{"chosen"}}}, Done: true}, "published")
		if err != nil {
			t.Fatal(err)
		}
		mirrorFinish(t, ctx, db, run, model.StatusSucceeded)
		var occurrence string
		if err = db.pool.QueryRow(ctx, `SELECT occurrence_id FROM aiosources.torrents WHERE provider_id=$1`, id).Scan(&occurrence); err != nil {
			t.Fatal(err)
		}
		if _, err = db.pool.Exec(ctx, `INSERT INTO aiosources.operation_runs(id,kind,service,trigger,lock_key,status,phase,finished_at) VALUES($1,'download','torbox','manual',1,'succeeded','waiting',now())`, id+"-download"); err != nil {
			t.Fatal(err)
		}
		if _, err = db.pool.Exec(ctx, `INSERT INTO aiosources.operation_events(run_id,phase,processed,errors) VALUES($1,'waiting',0,0)`, id+"-download"); err != nil {
			t.Fatal(err)
		}
		if err = db.Operations.SaveOperationDownload(ctx, id+"-download", model.OperationDownload{WorkID: 1, Input: model.CatalogDownloadInput{OccurrenceID: occurrence, Service: "torbox"}, Account: "synthetic-account"}); err != nil {
			t.Fatal(err)
		}
	}
	provider := model.Provider{ID: "removed", Adapter: "http_json"}
	run := mirrorClaim(t, ctx, db, provider, model.ModeFull)
	run, err = db.SavePage(ctx, run, model.Page{Items: []model.Record{{SourceID: "pending", Fields: map[string]any{"title": "Pending synthetic release"}, CoverageScopes: []string{"chosen"}}}}, "staging")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, run, model.StatusFailed)
	if _, err = db.pool.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,years) VALUES('movie','991','{2020}');
 INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,status,reason) SELECT provider_id,source_id,md5(fields::text),(SELECT id FROM aiosources.aio_works WHERE tmdb_id='991'),'matched','fixture' FROM aiosources.torrents;
 INSERT INTO aiosources.aio_match_reviews(provider_id,source_id,fingerprint,evidence_fingerprint,media_type,tmdb_id) SELECT provider_id,source_id,md5(fields::text),md5(fields::text),'movie','991' FROM aiosources.torrents;`); err != nil {
		t.Fatal(err)
	}
	if err = db.PutSecret(ctx, "shared-announce", []byte("encrypted-synthetic-value")); err != nil {
		t.Fatal(err)
	}
	config := settings.DefaultAIOConfig()
	config.Trackers = map[string]model.AIOTracker{"removed": {Private: true, AnnounceSecret: "shared-announce"}, "retained": {Private: true, AnnounceSecret: "shared-announce"}}
	if err = db.SetAIOConfig(ctx, config); err != nil {
		t.Fatal(err)
	}
	if _, err = db.pool.Exec(ctx, `INSERT INTO aiosources.aio_shared_availability(service,hash,cached,checked_at,files) VALUES('torbox',repeat('a',40),true,now(),'[]')`); err != nil {
		t.Fatal(err)
	}
	checkpoint := sharingPage(t, ctx, db, all, CatalogPageRequest{Limit: 100}).Checkpoint
	cursor := sharingPage(t, ctx, db, all, CatalogPageRequest{Limit: 1}).NextCursor
	before := mirrorRows(t, ctx, db, "retained")
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.operation_runs SET status='running',finished_at=NULL WHERE id='removed-download'`); err != nil {
		t.Fatal(err)
	}
	if err = db.DeleteSourceData(ctx, "removed", func() error { t.Error("active download allowed deletion"); return nil }); !errors.Is(err, model.ErrBusy) {
		t.Fatalf("active download not protected: %v", err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.operation_runs SET status='succeeded',finished_at=now() WHERE id='removed-download'`); err != nil {
		t.Fatal(err)
	}
	var otherJournal int64
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.catalog_journal WHERE provider_id='retained'`).Scan(&otherJournal); err != nil {
		t.Fatal(err)
	}
	removed := false
	if err = db.DeleteSourceData(ctx, "removed", func() error { removed = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if !removed {
		t.Fatal("definition removal was not coordinated")
	}
	for _, table := range []string{"operation_runs", "operation_downloads"} {
		column := "id"
		if table == "operation_downloads" {
			column = "run_id"
		}
		var count int
		if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.`+table+` WHERE `+column+`='removed-download'`).Scan(&count); err != nil || count != 0 {
			t.Fatalf("download residue in %s: %d %v", table, count, err)
		}
		if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.`+table+` WHERE `+column+`='retained-download'`).Scan(&count); err != nil || count != 1 {
			t.Fatalf("other download changed in %s: %d %v", table, count, err)
		}
	}
	for _, table := range []string{"runs", "torrents", "staged_torrents", "raw_records", "pages", "catalog_journal", "catalog_baselines", "torrent_history", "torrent_history_baselines", "aio_matches", "aio_match_queue", "aio_match_reviews", "activity_logs", "schedule_clocks", "collection_state", "provider_requests", "remote_checkpoints"} {
		var count int
		if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.`+table+` WHERE provider_id=$1`, "removed").Scan(&count); err != nil || count != 0 {
			t.Fatalf("remaining %s: %d %v", table, count, err)
		}
	}
	if got := mirrorRows(t, ctx, db, "retained"); !reflect.DeepEqual(before, got) {
		t.Fatal("other source publication changed")
	}
	var afterJournal int64
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.catalog_journal WHERE provider_id='retained'`).Scan(&afterJournal); err != nil || afterJournal != otherJournal {
		t.Fatalf("other source journal changed: %d %d %v", otherJournal, afterJournal, err)
	}
	if value, err := db.Secret(ctx, "shared-announce"); err != nil || string(value) != "encrypted-synthetic-value" {
		t.Fatalf("secret changed: %v", err)
	}
	config, err = db.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := config.Trackers["removed"]; ok || len(config.Trackers) != 1 || config.Revision != 3 {
		t.Fatalf("tracker configuration not cleaned: %+v", config)
	}
	if _, err = db.Sharing.Share(ctx, only.Share.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("source-only access remains: %v", err)
	}
	if _, err = db.Sharing.Share(ctx, private.Share.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("private selection was broadened: %v", err)
	}
	var works int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_works`).Scan(&works); err != nil || works != 1 {
		t.Fatalf("shared metadata changed: %d %v", works, err)
	}
	reduced, err := db.Sharing.Share(ctx, mixed.Share.ID)
	if err != nil || !reflect.DeepEqual(reduced.SourceIDs, []string{"retained"}) || reduced.Scope != "selected" {
		t.Fatalf("access broadened: %+v %v", reduced, err)
	}
	if _, err = db.CatalogPage(ctx, all.Share.ID, all.Password, CatalogPageRequest{Cursor: cursor}); !errors.Is(err, ErrCatalogExpired) {
		t.Fatalf("old snapshot still usable: %v", err)
	}
	fresh := sharingPage(t, ctx, db, all, CatalogPageRequest{Checkpoint: checkpoint})
	if fresh.Mode != "full" || len(fresh.Items) != 1 || fresh.Items[0].Origin.ProviderID != "retained" {
		t.Fatalf("peer does not receive authoritative replacement: %+v", fresh)
	}
	var cached int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_shared_availability`).Scan(&cached); err != nil || cached != 1 {
		t.Fatalf("shared cache changed: %d %v", cached, err)
	}
}

func TestDeleteSourceDataRejectsActiveWorkAndRollsBackRemovalFailure(t *testing.T) {
	ctx, db := sharingDatabase(t)
	provider := model.Provider{ID: "guarded", Adapter: "http_json"}
	queued, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: provider.ID, Config: provider, Mode: model.ModeFull})
	if err != nil {
		t.Fatal(err)
	}
	called := false
	remove := func() error { called = true; return nil }
	if err = db.DeleteSourceData(ctx, provider.ID, remove); !errors.Is(err, model.ErrBusy) || called {
		t.Fatalf("active import removed: %v", err)
	}
	if _, err = db.Runs.RequestCancel(ctx, queued.ID); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("synthetic definition removal failure")
	if err = db.DeleteSourceData(ctx, provider.ID, func() error { return failure }); !errors.Is(err, failure) {
		t.Fatalf("removal error lost: %v", err)
	}
	if _, err = db.Runs.GetRun(ctx, queued.ID); err != nil {
		t.Fatalf("data removed despite rollback: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err = db.DeleteSourceData(cancelled, provider.ID, remove); err == nil || called {
		t.Fatal("cancelled deletion continued")
	}
}

func TestDeleteSourceDataSuppressesRowTriggersAndPrunesOnlyAffectedCorrespondences(t *testing.T) {
	ctx, db := sharingDatabase(t)
	_ = sharingGrant(t, ctx, db)

	// Enable publication history alongside catalog tracking so both row-level
	// triggers on torrents are active before source deletion.
	overview, err := db.StorageOverview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	overview.Settings.Options.PublicationHistory = true
	if err = db.UpdateStorageSettings(ctx, overview.Settings); err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"removed", "retained_a", "retained_b"} {
		for _, sourceID := range []string{"s1", "s2", "s3"} {
			publishSharingRow(t, ctx, db, id, sourceID, `{"title":"Synthetic Show S01E01 1080p"}`, nil)
		}
	}
	if _, err = db.pool.Exec(ctx, `
 INSERT INTO aiosources.metadata_queue(provider_id,source_id,published_at)
 VALUES('removed','s1',now()),('removed','s2',now()),('retained_a','s1',now());
 INSERT INTO aiosources.torrent_history_baselines(occurrence_id,provider_id,source_id,fields,origin,deleted)
 SELECT occurrence_id,provider_id,source_id,fields,aiosources.catalog_origin(origin,provider_id,source_id),FALSE
 FROM aiosources.torrents WHERE provider_id IN ('removed','retained_a') AND source_id='s1';
 INSERT INTO aiosources.aio_release_groups(scope,scope_key,match_rule,match_key,confidence,canonical_title,member_count,provider_count)
 VALUES
  ('hash','hash-prune','exact_info_hash','key-prune','exact','Pruned group',2,2),
  ('hash','hash-survive','exact_info_hash','key-survive','exact','Surviving group',3,3),
  ('hash','hash-untouched','exact_info_hash','key-untouched','exact','Untouched group',2,2);
 INSERT INTO aiosources.aio_release_group_members(group_id,provider_id,source_id,fingerprint,match_rule)
 VALUES
  ((SELECT id FROM aiosources.aio_release_groups WHERE match_key='key-prune'),'removed','s1','fp','exact_info_hash'),
  ((SELECT id FROM aiosources.aio_release_groups WHERE match_key='key-prune'),'retained_a','s1','fp','exact_info_hash'),
  ((SELECT id FROM aiosources.aio_release_groups WHERE match_key='key-survive'),'removed','s2','fp','exact_info_hash'),
  ((SELECT id FROM aiosources.aio_release_groups WHERE match_key='key-survive'),'retained_a','s2','fp','exact_info_hash'),
  ((SELECT id FROM aiosources.aio_release_groups WHERE match_key='key-survive'),'retained_b','s2','fp','exact_info_hash'),
  ((SELECT id FROM aiosources.aio_release_groups WHERE match_key='key-untouched'),'retained_a','s3','fp','exact_info_hash'),
  ((SELECT id FROM aiosources.aio_release_groups WHERE match_key='key-untouched'),'retained_b','s3','fp','exact_info_hash');
 DELETE FROM aiosources.aio_release_correspondence_queue;`); err != nil {
		t.Fatal(err)
	}

	var journalSeqBefore, historySeqBefore int64
	if err = db.pool.QueryRow(ctx, `SELECT last_value FROM aiosources.catalog_journal_sequence_seq`).Scan(&journalSeqBefore); err != nil {
		t.Fatal(err)
	}
	if err = db.pool.QueryRow(ctx, `SELECT last_value FROM aiosources.torrent_history_id_seq`).Scan(&historySeqBefore); err != nil {
		t.Fatal(err)
	}

	if err = db.DeleteSourceData(ctx, "removed", nil); err != nil {
		t.Fatal(err)
	}

	var journalSeqAfter, historySeqAfter int64
	if err = db.pool.QueryRow(ctx, `SELECT last_value FROM aiosources.catalog_journal_sequence_seq`).Scan(&journalSeqAfter); err != nil {
		t.Fatal(err)
	}
	if err = db.pool.QueryRow(ctx, `SELECT last_value FROM aiosources.torrent_history_id_seq`).Scan(&historySeqAfter); err != nil {
		t.Fatal(err)
	}
	// Only the single retention floor boundary increment is allowed on
	// catalog_journal; per-torrent publication/history triggers must stay silent.
	if journalSeqAfter-journalSeqBefore > 1 {
		t.Fatalf("catalog_publication_record fired during source deletion: seq %d -> %d", journalSeqBefore, journalSeqAfter)
	}
	if historySeqAfter != historySeqBefore {
		t.Fatalf("torrent_history_record fired during source deletion: seq %d -> %d", historySeqBefore, historySeqAfter)
	}

	// Verify correspondence groups: 2-provider group pruned, 3-provider group
	// preserved without removed member, unrelated group untouched.
	var remainingKeys []string
	rows, err := db.pool.Query(ctx, `SELECT match_key FROM aiosources.aio_release_groups ORDER BY match_key`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		remainingKeys = append(remainingKeys, key)
	}
	rows.Close()
	if !reflect.DeepEqual(remainingKeys, []string{"key-survive", "key-untouched"}) {
		t.Fatalf("unexpected remaining correspondence groups: %v", remainingKeys)
	}

	var queuedKeys []string
	qrows, err := db.pool.Query(ctx, `SELECT scope_key FROM aiosources.aio_release_correspondence_queue ORDER BY scope_key`)
	if err != nil {
		t.Fatal(err)
	}
	for qrows.Next() {
		var key string
		if err = qrows.Scan(&key); err != nil {
			qrows.Close()
			t.Fatal(err)
		}
		queuedKeys = append(queuedKeys, key)
	}
	qrows.Close()
	if !reflect.DeepEqual(queuedKeys, []string{"hash-prune", "hash-survive"}) {
		t.Fatalf("unexpected queued correspondence scopes: %v", queuedKeys)
	}

	for _, table := range []string{"metadata_queue", "torrent_episode_keys", "source_torrent_counts", "aio_release_group_members", "torrent_history", "torrent_history_baselines"} {
		var count int
		if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.`+table+` WHERE provider_id='removed'`).Scan(&count); err != nil || count != 0 {
			t.Fatalf("remaining removed rows in %s: %d %v", table, count, err)
		}
	}
	var retainedQueue, retainedHistory, retainedBaseline int
	if err = db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.metadata_queue WHERE provider_id='retained_a'),
 (SELECT count(*) FROM aiosources.torrent_history WHERE provider_id='retained_a'),
 (SELECT count(*) FROM aiosources.torrent_history_baselines WHERE provider_id='retained_a')`).Scan(&retainedQueue, &retainedHistory, &retainedBaseline); err != nil {
		t.Fatal(err)
	}
	if retainedQueue != 1 || retainedHistory < 3 || retainedBaseline != 1 {
		t.Fatalf("other source state damaged: queue=%d history=%d baseline=%d", retainedQueue, retainedHistory, retainedBaseline)
	}

	// Normal torrent writes must still record history and journal entries after
	// storage_reset returns to 'off'.
	publishSharingRow(t, ctx, db, "retained_a", "after-delete", `{"title":"After Delete S01E02"}`, nil)
	var postHistorySeq, postJournalSeq int64
	if err = db.pool.QueryRow(ctx, `SELECT last_value FROM aiosources.torrent_history_id_seq`).Scan(&postHistorySeq); err != nil {
		t.Fatal(err)
	}
	if err = db.pool.QueryRow(ctx, `SELECT last_value FROM aiosources.catalog_journal_sequence_seq`).Scan(&postJournalSeq); err != nil {
		t.Fatal(err)
	}
	if postHistorySeq <= historySeqAfter || postJournalSeq <= journalSeqAfter {
		t.Fatalf("triggers remained suppressed after DeleteSourceData: history %d->%d journal %d->%d", historySeqAfter, postHistorySeq, journalSeqAfter, postJournalSeq)
	}

	for _, idx := range []string{"torrent_history_provider", "torrent_history_baselines_provider"} {
		var exists bool
		if err = db.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_indexes WHERE schemaname='aiosources' AND indexname=$1)`, idx).Scan(&exists); err != nil || !exists {
			t.Fatalf("expected index %s to exist: %v", idx, err)
		}
	}
}
