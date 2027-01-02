package store

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/store/internal/metadata"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func TestBookResetClearsOnlyBookChangesAndKeepsVideoAndSources(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if err := db.Metadata.Videos.SaveAIOWork(ctx, model.AIOWork{Type: "movie", TMDB: "123", Titles: []string{"Synthetic Movie"}}, []string{"synthetic movie"}); err != nil {
		t.Fatal(err)
	}
	if err := db.Metadata.Books.QueueBookChanges(ctx, []books.ChangeKey{{ID: "OL100W", Revision: 2, At: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.ol_deleted(id,ol_revision) VALUES('OL200W',3);
INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('fixture','one','{"title":"The Amber Orchard EPUB"}');
UPDATE aiosources.ol_changes_state SET anchor_id='100',anchor_at=now(),needs_dump_after=now(),error='Pending recovery';`); err != nil {
		t.Fatal(err)
	}
	if err := db.ResetBookInformation(ctx); err != nil {
		t.Fatal(err)
	}
	var jobs, deleted, videos, torrents int
	err := db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.ol_change_jobs),(SELECT count(*) FROM aiosources.ol_deleted),(SELECT count(*) FROM aiosources.aio_works WHERE media_type='movie'),(SELECT count(*) FROM aiosources.torrents)`).Scan(&jobs, &deleted, &videos, &torrents)
	state, stateErr := db.Metadata.Books.BookChangesState(ctx)
	if err != nil || stateErr != nil || jobs != 0 || deleted != 0 || videos != 1 || torrents != 1 || state.AnchorID != "" || state.NeedsDumpAfter != nil || state.Error != "" {
		t.Fatal("book reset retained stale jobs or touched other data", jobs, deleted, videos, torrents, state, err, stateErr)
	}
}

func TestBookAuthorMergeQueuesOnlyTheBooksOfTheMergedEntry(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,openlibrary_id,display_title,years,book_data,book_normalized,ol_revision) VALUES
 ('book','OL1W','The Amber Orchard','{}','{"author_keys":["OL1A"]}','the amber orchard',1),
 ('book','OL2W','The Azure Almanac','{}','{"author_keys":["OL2A"]}','the azure almanac',1);
 INSERT INTO aiosources.ol_authors(id,name,normalized,ol_revision) VALUES('OL1A','Morgan Vale','morgan vale',1),('OL2A','M Vale','m vale',1);
 INSERT INTO aiosources.torrents(provider_id,source_id,fields) SELECT 'fixture',source,'{"title":"Example"}' FROM unnest(ARRAY['orchard','almanac']) source;
 INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,normalized,status,reason) VALUES
 ('fixture','orchard','fixture','morgan vale the amber orchard','unmatched','fixture'),
 ('fixture','almanac','fixture','morgan vale the azure almanac','unmatched','fixture');
 DELETE FROM aiosources.aio_match_queue;`); err != nil {
		t.Fatal(err)
	}
	merge := books.Record{Revision: 2, Redirect: &books.Redirect{Source: "OL2A", Target: "OL1A"}}
	if err := db.Metadata.Books.ApplyBookChange(ctx, BookChangeJob{ID: "OL2A", Revision: 2, ChangedAt: time.Now()}, merge); err != nil {
		t.Fatal(err)
	}
	var queued []string
	if err := db.pool.QueryRow(ctx, `SELECT ARRAY(SELECT source_id FROM aiosources.aio_match_queue ORDER BY 1)`).Scan(&queued); err != nil || !slices.Equal(queued, []string{"almanac"}) {
		t.Fatal("the merge did not queue exactly the books it changes", queued, err)
	}
}

func TestBookAuthorWithManyTitlesQueuesIdenticalTitlesOnly(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,openlibrary_id,display_title,years,book_data,book_normalized,ol_revision)
 SELECT 'book','OL'||n||'W','Synthetic Almanac '||n,'{}',jsonb_build_object('author_keys',CASE n WHEN 1 THEN ARRAY['OL1A','OL2A'] ELSE ARRAY['OL1A'] END),'synthetic almanac '||n,1 FROM generate_series(1,101) n;
 INSERT INTO aiosources.torrents(provider_id,source_id,fields) SELECT 'fixture',source,'{"title":"Example"}' FROM unnest(ARRAY['identical','resembling']) source;
 INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,normalized,status,reason) VALUES
 ('fixture','identical','fixture','synthetic almanac 1','unmatched','fixture'),
 ('fixture','resembling','fixture','vale synthetic almanac 1','unmatched','fixture');`); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string][]string{"OL1A": {"identical"}, "OL2A": {"identical", "resembling"}} {
		if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.aio_match_queue`); err != nil {
			t.Fatal(err)
		}
		author := books.Record{Revision: 1, Author: &books.Author{ID: id, Name: "Morgan Vale", Aliases: []string{}}}
		if err := db.Metadata.Books.ApplyBookChange(ctx, BookChangeJob{ID: id, Revision: 1, ChangedAt: time.Now()}, author); err != nil {
			t.Fatal(err)
		}
		var queued []string
		if err := db.pool.QueryRow(ctx, `SELECT ARRAY(SELECT source_id FROM aiosources.aio_match_queue ORDER BY 1)`).Scan(&queued); err != nil || !slices.Equal(queued, want) {
			t.Fatal("the number of titles did not decide how they are compared", id, queued, want, err)
		}
	}
}

func TestBookNeverKeptIsSettledDuringAnotherUpdate(t *testing.T) {
	parent, db := sharingDatabase(t)
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	if err := db.Metadata.Books.QueueBookChanges(ctx, []books.ChangeKey{{ID: "OL100M", Revision: 1, At: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	jobs, err := db.Metadata.Books.BookChangeJobs(ctx, 1)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	update, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(update)
	if _, err = update.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	edition := books.Record{Revision: 1, Edition: &books.Edition{ID: "OL100M", Works: []string{"OL100W"}}}
	if err = db.Metadata.Books.ExcludeBookChange(ctx, jobs[0], edition); err != nil {
		t.Fatal("a book that was never kept waited for another update", err)
	}
	if jobs, err = db.Metadata.Books.BookChangeJobs(ctx, 1); err != nil || len(jobs) != 0 {
		t.Fatal("the settled change is still waiting", jobs, err)
	}
}

func TestBookChangeIsSettledWhileANewerOneIsCollected(t *testing.T) {
	parent, db := sharingDatabase(t)
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	at := time.Now()
	if err := db.Metadata.Books.QueueBookChanges(ctx, []books.ChangeKey{{ID: "OL200M", Revision: 1, At: at}}); err != nil {
		t.Fatal(err)
	}
	jobs, err := db.Metadata.Books.BookChangeJobs(ctx, 1)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	// The collector reaches the same document after another one.
	if _, err = db.pool.Exec(ctx, `CREATE FUNCTION aiosources.slow_book_change() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(0.5);RETURN NEW;END $$;
CREATE TRIGGER slow_book_change BEFORE INSERT ON aiosources.ol_change_jobs FOR EACH ROW WHEN (NEW.id='OL200M') EXECUTE FUNCTION aiosources.slow_book_change();`); err != nil {
		t.Fatal(err)
	}
	collected := make(chan error, 1)
	go func() {
		collected <- db.Metadata.Books.QueueBookChanges(ctx, []books.ChangeKey{{ID: "OL100M", Revision: 1, At: at}, {ID: "OL200M", Revision: 2, At: at}})
	}()
	waitForStorageLock(t, ctx, db, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND wait_event='PgSleep')`)
	settled := db.Metadata.Books.ExcludeBookChange(ctx, jobs[0], books.Record{Revision: 1, Edition: &books.Edition{ID: "OL200M"}})
	if err = <-collected; err != nil || settled != nil {
		t.Fatal("the collector and the settled change blocked each other", err, settled)
	}
	if jobs, err = db.Metadata.Books.BookChangeJobs(ctx, 10); err != nil || len(jobs) != 2 {
		t.Fatal("a collected change was lost", jobs, err)
	}
}

func TestBookIdentifierLookupUsesItsIndexAndIgnoresMalformedObjects(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
 ('fixture','one','{"title":"Opaque Filename EPUB","attributes":{"isbn10":["1000000419"]}}'),
 ('fixture','bad','{"title":"Unrelated","attributes":"not JSON"}');`); err != nil {
		t.Fatal(err)
	}
	var keys []string
	if err := db.pool.QueryRow(ctx, `SELECT aiosources.aio_native_book_candidates(fields) FROM aiosources.torrents WHERE source_id='one'`).Scan(&keys); err != nil || len(keys) != 1 || keys[0] != "isbn:978100000041" {
		t.Fatal("native book identifier normalization failed", keys, err)
	}
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SET LOCAL enable_seqscan=off`); err != nil {
		t.Fatal(err)
	}
	var plan string
	if err = tx.QueryRow(ctx, `EXPLAIN(FORMAT JSON) SELECT provider_id,source_id FROM aiosources.torrents WHERE (`+metadata.NativeBookAssertionPredicate+`) AND aiosources.aio_native_book_candidates(fields) && ARRAY['isbn:978100000041']`).Scan(&plan); err != nil || !strings.Contains(plan, "aio_torrents_native_books") {
		t.Fatal("incremental book discovery would scan every source row", plan, err)
	}
}
