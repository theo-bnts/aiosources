package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func informationResetFixture(t *testing.T) (context.Context, *Store) {
	t.Helper()
	ctx, db := sharingDatabase(t)
	_, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,openlibrary_id,display_title,years) VALUES
 ('book',NULL,'OL100W','Synthetic Book','{2024}'),('movie','101','','Synthetic Film','{2024}'),('tv','202','','Synthetic Series','{2025}');
INSERT INTO aiosources.aio_titles(work_id,title,normalized) SELECT id,display_title,lower(display_title) FROM aiosources.aio_works;
INSERT INTO aiosources.aio_metadata_changes(change_date,media_type,tmdb_id,observed_through,closed) VALUES('2026-01-02','movie','101','2026-01-02 12:00:00+00',FALSE);
INSERT INTO aiosources.ol_authors(id,name) VALUES('OL200A','Synthetic Author');
INSERT INTO aiosources.ol_editions(id,work_keys,title,normalized,isbn) VALUES('OL300M','{OL100W}','Synthetic Edition','synthetic edition','{9780000000422}');
INSERT INTO aiosources.ol_redirects(source,target) VALUES('OL400W','OL100W');
UPDATE aiosources.ol_import_state SET works=1,authors=1,editions=1,position=1234,complete=TRUE,data_complete=TRUE;
INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
 ('fixture','book',jsonb_build_object('title','Synthetic Book EPUB','info_hash',repeat('a',40))),
 ('mirror','book-copy',jsonb_build_object('title','Synthetic Book EPUB','info_hash',repeat('a',40))),
 ('fixture','movie',jsonb_build_object('title','Synthetic Film 1080p','info_hash',repeat('b',40))),
 ('fixture','tv',jsonb_build_object('title','Synthetic Series S01E01','info_hash',repeat('c',40))),
 ('fixture','denied-book',jsonb_build_object('title','Excluded Book EPUB','info_hash',repeat('d',40))),
 ('fixture','denied-video',jsonb_build_object('title','Excluded Film','imdb_id','tt1234567','info_hash',repeat('e',40))),
 ('fixture','detached-book',jsonb_build_object('title','Opaque Filename','info_hash',repeat('f',40))),
 ('fixture','ambiguous-book',jsonb_build_object('title','Undecided Book EPUB','info_hash',repeat('9',40))),
 ('fixture','unmatched-video',jsonb_build_object('title','Unmatched Film 1080p','info_hash',repeat('0',40))),
 ('fixture','other',jsonb_build_object('title','Other Data','info_hash',repeat('6',40)));
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
 SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture'
 FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.media_type=t.source_id;
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,status,reason)
 SELECT provider_id,source_id,fields_fingerprint,CASE source_id WHEN 'ambiguous-book' THEN 'ambiguous' ELSE 'unmatched' END,'Synthetic undecided record'
 FROM aiosources.torrents WHERE source_id IN ('ambiguous-book','unmatched-video');
INSERT INTO aiosources.aio_match_reviews(provider_id,source_id,fingerprint,evidence_fingerprint,media_type,tmdb_id,openlibrary_id)
 SELECT t.provider_id,t.source_id,t.fields_fingerprint,md5(aiosources.aio_review_evidence(t.fields)::text),w.media_type,COALESCE(w.tmdb_id,''),w.openlibrary_id
 FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.media_type=t.source_id;
INSERT INTO aiosources.aio_match_reviews(provider_id,source_id,fingerprint,evidence_fingerprint,media_type,tmdb_id,openlibrary_id)
 SELECT provider_id,source_id,fields_fingerprint,md5(aiosources.aio_review_evidence(fields)::text),
 CASE source_id WHEN 'detached-book' THEN 'book' ELSE '' END,'',CASE source_id WHEN 'detached-book' THEN 'OL999W' ELSE '' END
 FROM aiosources.torrents WHERE source_id IN ('denied-book','denied-video','detached-book');
DELETE FROM aiosources.aio_match_queue;
INSERT INTO aiosources.aio_availability(service,account,hash,cached,checked_at)
 SELECT 'torbox',account,repeat(hash,40),TRUE,now() FROM unnest(ARRAY['one','two']) account CROSS JOIN unnest(ARRAY['a','b','c','d','e','f','6','7','8']) hash;
INSERT INTO aiosources.aio_shared_availability(service,hash,cached,checked_at,files)
 SELECT 'torbox',repeat(hash,40),TRUE,now(),'[]' FROM unnest(ARRAY['a','b','c','d','e','f','6','7','8']) hash;
INSERT INTO aiosources.aio_accepted_releases(service,hash,accepted_at)
 SELECT service,hash,now() FROM aiosources.aio_shared_availability;
INSERT INTO aiosources.aio_resources(service,account,resource,hashes,checked_at,last_attempt) VALUES
 ('torbox','one','book:openlibrary:OL100W',ARRAY[repeat('a',40),repeat('7',40)],now(),now()),
 ('torbox','one','movie:tmdb:101',ARRAY[repeat('b',40),repeat('8',40)],now(),now()),
 ('torbox','one','other:unknown',ARRAY[repeat('6',40)],now(),now());
INSERT INTO aiosources.aio_cleanup(account,hash,magnet_id) VALUES('one',repeat('a',40),123);
INSERT INTO aiosources.aio_preparations(service,account,hash,provider_id,expires_at) VALUES('realdebrid','one',repeat('a',40),'123',now()+interval '1 day');
INSERT INTO aiosources.operation_runs(id,kind,service,trigger,resource,lock_key,status,finished_at) VALUES
 ('book-meta','metadata','openlibrary','manual','',101,'succeeded',now()),
 ('video-meta','metadata','tmdb','manual','',102,'succeeded',now()),
 ('book-cache','cache','torbox','playback','book:openlibrary:OL100W',103,'succeeded',now()),
 ('video-cache','cache','torbox','playback','movie:imdb:tt1234567',104,'succeeded',now()),
 ('book-download','download','torbox','manual','book:openlibrary:OL100W',105,'succeeded',now()),
 ('video-download','download','torbox','manual','movie:tmdb:101',106,'succeeded',now()),
 ('book-public','download','torbox','public','book:openlibrary:OL999W',107,'succeeded',now()),
 ('shared-matching','matching','local','manual','',108,'succeeded',now());
INSERT INTO aiosources.operation_events(run_id,phase,processed,errors) SELECT id,'succeeded',1,0 FROM aiosources.operation_runs;
INSERT INTO aiosources.operation_downloads(run_id,work_id,input,account)
 SELECT CASE t.source_id WHEN 'movie' THEN 'video-download' ELSE 'book-download' END,w.id,jsonb_build_object('occurrence_id',t.occurrence_id),'one'
 FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.media_type=t.source_id WHERE t.source_id IN ('book','movie');
INSERT INTO aiosources.activity_logs(event_id,level,kind,message,run_id,service)
 SELECT 'test-'||id,'info','test.operation','Synthetic operation',id,CASE WHEN kind='metadata' THEN service ELSE '' END FROM aiosources.operation_runs;
INSERT INTO aiosources.activity_logs(event_id,level,kind,message,service) VALUES
 ('book-summary','info','openlibrary.sync_completed','Synthetic book update','openlibrary'),
 ('video-summary','info','tmdb.sync_completed','Synthetic video update','tmdb'),
 ('security','info','security.session_revoked','Synthetic security event','');`)
	if err != nil {
		t.Fatal(err)
	}
	for _, request := range []model.StremioRequest{
		{MediaType: "movie", Resource: "imdb:tt1234567", Outcome: "empty"},
		{MediaType: "invalid", Resource: "Manifest", Outcome: "results", Kind: "manifest"},
	} {
		if err := db.RecordStremioRequest(ctx, request); err != nil {
			t.Fatal(err)
		}
	}
	return ctx, db
}

func TestInformationResetForeignKeyLookupIsIndexedWithoutAStatusFilter(t *testing.T) {
	ctx, db := informationResetFixture(t)
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SET LOCAL enable_seqscan=off`); err != nil {
		t.Fatal(err)
	}
	var plan string
	if err = tx.QueryRow(ctx, `EXPLAIN(FORMAT JSON) UPDATE aiosources.aio_matches SET work_id=NULL WHERE work_id=1`).Scan(&plan); err != nil || !strings.Contains(plan, "aio_matches_work") {
		t.Fatal("foreign-key cleanup would scan every identification per deleted work", plan, err)
	}
}

func TestInformationResetRemovesOnlyItsDependentData(t *testing.T) {
	for _, scope := range []string{"books", "videos"} {
		t.Run(scope, func(t *testing.T) {
			ctx, db := informationResetFixture(t)
			if err := db.resetInformation(ctx, scope); err != nil {
				t.Fatal(err)
			}
			var works, reviews, queue, accounts, shared, accepted, operations, events, continuations, logs, requests, torrents, ownership, preparations int
			err := db.pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM aiosources.aio_works),(SELECT count(*) FROM aiosources.aio_match_reviews),(SELECT count(*) FROM aiosources.aio_match_queue),
 (SELECT count(*) FROM aiosources.aio_availability),(SELECT count(*) FROM aiosources.aio_shared_availability),(SELECT count(*) FROM aiosources.aio_accepted_releases),
 (SELECT count(*) FROM aiosources.operation_runs),(SELECT count(*) FROM aiosources.operation_events),(SELECT count(*) FROM aiosources.operation_downloads),
 (SELECT count(*) FROM aiosources.activity_logs),(SELECT count(*) FROM aiosources.stremio_requests),(SELECT count(*) FROM aiosources.torrents),
 (SELECT count(*) FROM aiosources.aio_cleanup),(SELECT count(*) FROM aiosources.aio_preparations)`).Scan(
				&works, &reviews, &queue, &accounts, &shared, &accepted, &operations, &events, &continuations, &logs, &requests, &torrents, &ownership, &preparations)
			if err != nil {
				t.Fatal(err)
			}
			got := []int{works, reviews, queue, accounts, shared, accepted, operations, events, continuations, logs, requests, torrents, ownership, preparations}
			want := map[string][]int{
				"books":  {2, 3, 5, 10, 5, 5, 4, 4, 1, 6, 2, 10, 1, 1},
				"videos": {1, 3, 4, 10, 5, 5, 5, 5, 1, 7, 1, 10, 1, 1},
			}[scope]
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("reset %s did not preserve independent data: got %v, want %v", scope, got, want)
			}
			var videoChanges bool
			if err := db.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.aio_metadata_changes)`).Scan(&videoChanges); err != nil || videoChanges != (scope == "books") {
				t.Fatal("reset changed the wrong change history", scope, videoChanges, err)
			}
			var decisions []string
			if err := db.pool.QueryRow(ctx, `SELECT ARRAY(SELECT source_id FROM aiosources.aio_matches ORDER BY source_id)`).Scan(&decisions); err != nil {
				t.Fatal(err)
			}
			wantDecisions := map[string][]string{
				"books": {"movie", "tv", "unmatched-video"}, "videos": {"ambiguous-book", "book"},
			}[scope]
			if !reflect.DeepEqual(decisions, wantDecisions) {
				t.Fatal("reset retained automatic decisions from the removed category", decisions, wantDecisions)
			}
			var otherCached bool
			if err := db.pool.QueryRow(ctx, `SELECT cached FROM aiosources.aio_shared_availability WHERE hash=repeat('6',40)`).Scan(&otherCached); err != nil || !otherCached {
				t.Fatal("unrelated availability was removed", err)
			}
			// The two copies and two accounts must not retain a book observation.
			if scope == "books" {
				var remaining int
				if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_availability WHERE hash=repeat('a',40)`).Scan(&remaining); err != nil || remaining != 0 {
					t.Fatal("a source/account copy retained reset availability", remaining, err)
				}
			}
		})
	}
}

func TestBookResetDoesNotClassifyAVideoFromAnInactiveReview(t *testing.T) {
	ctx, db := informationResetFixture(t)
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.aio_match_reviews SET media_type='book',tmdb_id='',openlibrary_id='OL100W',active=FALSE WHERE source_id='movie'`); err != nil {
		t.Fatal(err)
	}
	if err := db.ResetBookInformation(ctx); err != nil {
		t.Fatal(err)
	}
	var cached, matched bool
	if err := db.pool.QueryRow(ctx, `SELECT
 EXISTS(SELECT 1 FROM aiosources.aio_shared_availability WHERE hash=repeat('b',40) AND cached),
 EXISTS(SELECT 1 FROM aiosources.aio_matches m JOIN aiosources.aio_works w ON w.id=m.work_id WHERE m.source_id='movie' AND w.media_type='movie')`).Scan(&cached, &matched); err != nil || !cached || !matched {
		t.Fatal("inactive book review removed current video data", cached, matched, err)
	}
}

func TestInformationResetRefusesALiveDownloadAndRollsBack(t *testing.T) {
	ctx, db := informationResetFixture(t)
	const name = "catalog-download:torbox:synthetic-book"
	release, locked, err := db.AIOLock(ctx, name)
	if err != nil || !locked {
		t.Fatal(err)
	}
	t.Cleanup(release)
	if _, err := db.Operations.BeginOperation(ctx, model.OperationRun{Kind: "download", Service: "torbox", Trigger: "manual", Resource: "book:openlibrary:OL100W"}, name); err != nil {
		t.Fatal(err)
	}
	if err := db.ResetBookInformation(ctx); !errors.Is(err, model.ErrBusy) {
		t.Fatal("reset raced a live download", err)
	}
	var works, reviews, availability int
	if err := db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.aio_works),(SELECT count(*) FROM aiosources.aio_match_reviews),(SELECT count(*) FROM aiosources.aio_availability)`).Scan(&works, &reviews, &availability); err != nil || works != 3 || reviews != 6 || availability != 18 {
		t.Fatal("busy reset partially removed data", works, reviews, availability, err)
	}
	release()
	if err := db.ResetBookInformation(ctx); err != nil {
		t.Fatal("completed download kept reset blocked", err)
	}
}

// An export reads every table until it ends. A reset must give up instead of
// queueing behind it, where it would block all new reads.
func TestResetsGiveUpBehindAnExport(t *testing.T) {
	ctx, db := informationResetFixture(t)
	defer func(previous time.Duration) { resetLockTimeout = previous }(resetLockTimeout)
	resetLockTimeout = 100 * time.Millisecond
	export, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(export)
	if _, err = export.Exec(ctx, `LOCK TABLE aiosources.torrents,aiosources.ol_authors IN ACCESS SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	overview, err := db.StorageOverview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	counts := func() (values [3]int) {
		t.Helper()
		if err := db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.torrents),(SELECT count(*) FROM aiosources.aio_works),(SELECT count(*) FROM aiosources.aio_matches)`).Scan(&values[0], &values[1], &values[2]); err != nil {
			t.Fatal(err)
		}
		return values
	}
	before := counts()
	if err = db.ResetSourceData(ctx, overview.Settings.Revision); !errors.Is(err, model.ErrBusy) {
		t.Fatalf("source reset during an export: %v", err)
	}
	if err = db.ResetBookInformation(ctx); !errors.Is(err, model.ErrBusy) {
		t.Fatalf("information reset during an export: %v", err)
	}
	if after := counts(); after != before {
		t.Fatalf("a refused reset changed data: got %v, want %v", after, before)
	}
}

func TestInformationResetAndAnImportWaitForEachOther(t *testing.T) {
	parent, db := informationResetFixture(t)
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	page, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(page)
	// A new title only queues its torrent. A new detail also changes its match.
	var importer int32
	if err = page.QueryRow(ctx, `UPDATE aiosources.torrents SET fields=fields||'{"title":"Synthetic Series S01E02"}' WHERE source_id='tv' RETURNING pg_backend_pid()`).Scan(&importer); err != nil {
		t.Fatal(err)
	}
	reset := make(chan error, 1)
	go func() { reset <- db.ResetVideoInformation(ctx) }()
	waitForBlockedTransaction(t, ctx, db, importer)
	if _, err = page.Exec(ctx, `UPDATE aiosources.torrents SET fields=fields||'{"resolution":"1080p"}' WHERE source_id='movie'`); err != nil {
		t.Fatal("the reset cancelled the import", err)
	}
	if err = page.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err = <-reset; err != nil {
		t.Fatal("the import cancelled the reset", err)
	}
	var waiting int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.torrents t JOIN aiosources.aio_match_queue USING(provider_id,source_id)
 WHERE (t.fields->>'title'='Synthetic Series S01E02' OR t.fields->>'resolution'='1080p')
 AND NOT EXISTS(SELECT 1 FROM aiosources.aio_matches m WHERE m.provider_id=t.provider_id AND m.source_id=t.source_id)`).Scan(&waiting); err != nil || waiting != 2 {
		t.Fatal("the import or the reset was lost", waiting, err)
	}
}

func TestInformationResetRollsBackEveryDependentDeletion(t *testing.T) {
	ctx, db := informationResetFixture(t)
	if _, err := db.pool.Exec(ctx, `ALTER TABLE aiosources.aio_cache_state ADD CONSTRAINT reset_failure CHECK(cache_generation=1)`); err != nil {
		t.Fatal(err)
	}
	if err := db.ResetBookInformation(ctx); err == nil {
		t.Fatal("injected reset failure was ignored")
	}
	var works, reviews, operations, availability int
	if err := db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.aio_works),(SELECT count(*) FROM aiosources.aio_match_reviews),(SELECT count(*) FROM aiosources.operation_runs),(SELECT count(*) FROM aiosources.aio_availability)`).Scan(&works, &reviews, &operations, &availability); err != nil || works != 3 || reviews != 6 || operations != 8 || availability != 18 {
		t.Fatal("failed reset left partial deletions", works, reviews, operations, availability, err)
	}
}

func TestCacheGenerationFenceRejectsConcurrentPreResetWriters(t *testing.T) {
	ctx, db := sharingDatabaseWithPool(t, 4)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	generation, err := db.Availability.AIOCacheGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The reset transaction and three cache writers occupy the smallest
	// supported pool. Inspect their waits without needing a fifth pooled slot.
	control, err := pgx.ConnectConfig(ctx, db.pool.Config().ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	defer closeConnection(control)
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	if _, err := tx.Exec(ctx, `SELECT cache_generation FROM aiosources.aio_cache_state WHERE singleton FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	item := model.AIOAvailability{Generation: generation, Hash: strings.Repeat("a", 40), Cached: true, CheckedAt: time.Now()}
	results := make(chan error, 3)
	go func() { results <- db.Availability.SaveAIOAvailability(ctx, "torbox", "one", item) }()
	go func() { results <- db.Availability.SaveSharedAvailability(ctx, "torbox", item) }()
	go func() {
		results <- db.Availability.SaveAIOResource(ctx, model.AIOResource{Generation: generation, Service: "torbox", Account: "one", Key: "book:openlibrary:OL100W", Hashes: []string{item.Hash}, CheckedAt: item.CheckedAt, LastAttempt: item.CheckedAt})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var waiting int
		if err := control.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE 'WITH generation AS MATERIALIZED%'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pre-reset cache writes were not fenced", waiting)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := tx.Exec(ctx, `UPDATE aiosources.aio_cache_state SET cache_generation=cache_generation+1 WHERE singleton`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.aio_availability)+(SELECT count(*) FROM aiosources.aio_shared_availability)+(SELECT count(*) FROM aiosources.aio_resources)`).Scan(&count); err != nil || count != 0 {
		t.Fatal("pre-reset writer resurrected an observation", count, err)
	}
}
