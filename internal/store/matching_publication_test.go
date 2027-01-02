package store

import (
	"context"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/matching"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func TestAIOMetadataBatchNoOpAndVersionedPublication(t *testing.T) {
	ctx, db := sharingDatabase(t)
	w := model.AIOWork{Type: "movie", TMDB: "101", IMDb: "tt1234567", Titles: []string{"Example Movie", "Other Title"}, Years: []int{2021, 2022}}
	aliases := []string{"example movie", "other title"}
	if err := db.Metadata.Videos.SaveAIOWork(ctx, w, aliases); err != nil {
		t.Fatal(err)
	}
	publishSharingRow(t, ctx, db, "source", "1", `{"title":"Example.Movie.2021","imdb_id":"tt1234567"}`, nil)
	rows, err := db.AIOMatchBatch(ctx, 100)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	works := findVideoWorks(t, ctx, db, "example movie")
	if len(works) != 1 {
		t.Fatal(works)
	}
	if _, err := db.MatchAIOBatch(ctx, rows, func(r model.AIORecord, _ model.CandidateSearch) (model.AIOMatchResult, error) {
		return model.AIOMatchResult{Record: r, Status: "matched", Reason: "verified", Work: &works[0]}, nil
	}); err != nil {
		t.Fatal(err)
	}
	var generation int64
	if err := db.pool.QueryRow(ctx, `SELECT metadata_generation FROM aiosources.aio_state`).Scan(&generation); err != nil {
		t.Fatal(err)
	}
	if err := db.Metadata.Videos.QueueAIOMetadata(ctx, "movie", []string{"101"}, true); err != nil {
		t.Fatal(err)
	}
	jobs, _ := db.Metadata.Videos.AIOMetadataJobs(ctx)
	if err := db.Metadata.Videos.QueueAIOMetadata(ctx, "movie", []string{"101"}, true); err != nil {
		t.Fatal(err)
	}
	w.Titles, w.Years = []string{"Other Title", "Example Movie"}, []int{2022, 2021, 2021}
	if err := db.Metadata.Videos.SaveAIOMetadataBatch(ctx, []AIOMetadataPublication{{Work: w, Normalized: []string{"other title", "example movie"}, Job: &jobs[0]}}); err != nil {
		t.Fatal(err)
	}
	var revision, current int64
	var pending, queued int
	if err := db.pool.QueryRow(ctx, `SELECT revision,(SELECT metadata_generation FROM aiosources.aio_state),(SELECT count(*) FROM aiosources.aio_metadata_jobs),(SELECT count(*) FROM aiosources.aio_match_queue) FROM aiosources.aio_works`).Scan(&revision, &current, &pending, &queued); err != nil || revision != works[0].Revision || current != generation || pending != 1 || queued != 0 {
		t.Fatalf("no-op withdrew streams or acknowledged a newer job: revision=%d generation=%d pending=%d queued=%d err=%v", revision, current, pending, queued, err)
	}
	streams, err := db.Catalog.AIOStreams(ctx, "imdb", "tt1234567", "movie")
	if err != nil || len(streams) != 1 {
		t.Fatalf("routine refresh withdrew a working stream: %+v %v", streams, err)
	}
	w.Adult = true
	if err := db.Metadata.Videos.SaveAIOWork(ctx, w, []string{"other title", "example movie"}); err != nil {
		t.Fatal(err)
	}
	streams, err = db.Catalog.AIOStreams(ctx, "imdb", "tt1234567", "movie")
	if err != nil || len(streams) != 0 {
		t.Fatal("adult metadata remains published", err)
	}
	if works = findVideoWorks(t, ctx, db, "example movie"); len(works) != 0 {
		t.Fatal("adult metadata remains eligible", works)
	}
}

// findVideoWorks runs the candidate search of the identification.
func findVideoWorks(t *testing.T, ctx context.Context, db *Store, title string) []model.AIOWork {
	t.Helper()
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	works, overflow, err := searchAIOCandidates(ctx, tx, model.AIOCandidateFilter{Title: title})
	if err != nil || overflow {
		t.Fatal("search candidates", overflow, err)
	}
	return works
}

func TestAIOMatchingAndMetadataPublicationShareSmallPoolSafely(t *testing.T) {
	ctx, db := sharingDatabaseWithPool(t, 4)
	if db.AIOMatchWorkers() != 1 {
		t.Fatal("small pool did not reserve publication capacity")
	}
	w := model.AIOWork{Type: "movie", TMDB: "101", IMDb: "tt1234567", Titles: []string{"Example Film"}, Years: []int{2021}}
	if err := db.Metadata.Videos.SaveAIOWork(ctx, w, []string{"example film"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields)
SELECT 'source',n::text,jsonb_build_object('title','Example.Film.2021') FROM generate_series(1,30) n`); err != nil {
		t.Fatal(err)
	}
	rows, _ := db.AIOMatchBatch(ctx, 100)
	work, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var group sync.WaitGroup
	for start := 0; start < len(rows); start += 10 {
		picks := rows[start : start+10]
		group.Go(func() {
			_, err := db.MatchAIOBatch(work, picks, func(r model.AIORecord, find model.CandidateSearch) (model.AIOMatchResult, error) {
				works, _, err := find(model.AIOCandidateFilter{Title: "example film", Type: "movie"})
				if err != nil || len(works) != 1 {
					return model.AIOMatchResult{}, model.ErrConflict
				}
				return model.AIOMatchResult{Record: r, Status: "matched", Work: &works[0]}, nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	group.Go(func() {
		for range 10 {
			if err := db.Metadata.Videos.SaveAIOWork(work, w, []string{"example film"}); err != nil {
				t.Error(err)
				return
			}
		}
	})
	group.Wait()
	var matches, queue int
	if err := db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.aio_matches),(SELECT count(*) FROM aiosources.aio_match_queue)`).Scan(&matches, &queue); err != nil || matches != 30 || queue != 0 {
		t.Fatal("pool contention lost matching work", matches, queue, err)
	}
}

func TestAIOMetadataBatchRollsBackDetailsAndAcknowledgements(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if err := db.Metadata.Videos.QueueAIOMetadata(ctx, "movie", []string{"1", "2"}, true); err != nil {
		t.Fatal(err)
	}
	jobs, _ := db.Metadata.Videos.AIOMetadataJobs(ctx)
	inputs := []AIOMetadataPublication{}
	for _, job := range jobs {
		j := job
		inputs = append(inputs, AIOMetadataPublication{Work: model.AIOWork{Type: j.Type, TMDB: j.ID, Titles: []string{"A Film"}, Years: []int{2021}}, Normalized: []string{"a film"}, Job: &j})
	}
	if _, err := db.pool.Exec(ctx, `ALTER TABLE aiosources.aio_titles ADD CONSTRAINT synthetic_publication_failure CHECK(work_id<0)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Metadata.Videos.SaveAIOMetadataBatch(ctx, inputs); err == nil {
		t.Fatal("storage failure was accepted")
	}
	var works, pending int
	if err := db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.aio_works),(SELECT count(*) FROM aiosources.aio_metadata_jobs)`).Scan(&works, &pending); err != nil || works != 0 || pending != 2 {
		t.Fatalf("partially published metadata: %d %d %v", works, pending, err)
	}
	if _, err := db.pool.Exec(ctx, `ALTER TABLE aiosources.aio_titles DROP CONSTRAINT synthetic_publication_failure`); err != nil {
		t.Fatal(err)
	}
	if err := db.Metadata.Videos.SaveAIOMetadataBatch(ctx, inputs); err != nil {
		t.Fatal(err)
	}
	if err := db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.aio_works),(SELECT count(*) FROM aiosources.aio_metadata_jobs)`).Scan(&works, &pending); err != nil || works != 2 || pending != 0 {
		t.Fatalf("publication did not recover: %d %d %v", works, pending, err)
	}
}

func TestAIOMatchBatchSeasonRequestsAreAtomicAndRejectStaleWork(t *testing.T) {
	ctx, db := sharingDatabase(t)
	publishSharingRow(t, ctx, db, "source", "1", `{"title":"Example.Series.S01E02.2021"}`, nil)
	if err := db.Metadata.Videos.SaveAIOWork(ctx, model.AIOWork{Type: "tv", TMDB: "202", Titles: []string{"Example Series"}, Years: []int{2018}}, []string{"example series"}); err != nil {
		t.Fatal(err)
	}
	rows, _ := db.AIOMatchBatch(ctx, 100)
	decide := func(r model.AIORecord, find model.CandidateSearch) (model.AIOMatchResult, error) {
		return model.AIOMatchResult{Record: r, Status: "unmatched", Reason: "pending episode year", Seasons: []model.AIOSeasonRequest{{TMDB: "202", Season: 1}}}, nil
	}
	if _, err := db.pool.Exec(ctx, `ALTER TABLE aiosources.aio_metadata_jobs ADD CONSTRAINT synthetic_request_failure CHECK(false)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.MatchAIOBatch(ctx, rows, decide); err == nil {
		t.Fatal("season queue failure was accepted")
	}
	var matches, requests, queue int
	if err := db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.aio_matches),(SELECT count(*) FROM aiosources.aio_season_requests),(SELECT count(*) FROM aiosources.aio_match_queue)`).Scan(&matches, &requests, &queue); err != nil || matches != 0 || requests != 0 || queue != 1 {
		t.Fatalf("partial matching publication: %d %d %d %v", matches, requests, queue, err)
	}
	if _, err := db.pool.Exec(ctx, `ALTER TABLE aiosources.aio_metadata_jobs DROP CONSTRAINT synthetic_request_failure`); err != nil {
		t.Fatal(err)
	}
	stale := findVideoWorks(t, ctx, db, "example series")[0]
	stale.Revision++
	if results, err := db.MatchAIOBatch(ctx, rows, func(r model.AIORecord, _ model.CandidateSearch) (model.AIOMatchResult, error) {
		return model.AIOMatchResult{Record: r, Status: "matched", Work: &stale}, nil
	}); err != nil || len(results) != 0 {
		t.Fatal("stale metadata was published", results, err)
	}
	if _, err := db.MatchAIOBatch(ctx, rows, decide); err != nil {
		t.Fatal(err)
	}
	jobs, err := db.Metadata.Videos.AIOMetadataJobs(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].ID != "202" {
		t.Fatal("required episode fetch was lost", jobs, err)
	}
}

// identifyDuring identifies the queued torrents and makes a change while their
// search is in progress. It returns the work of each torrent that left the queue.
func identifyDuring(t *testing.T, ctx context.Context, db *Store, change func()) map[string]string {
	t.Helper()
	rows, err := db.AIOMatchBatch(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	searching := false
	results, err := db.MatchAIOBatch(ctx, rows, func(r model.AIORecord, find model.CandidateSearch) (model.AIOMatchResult, error) {
		if !searching {
			searching = true
			change()
		}
		return matching.Decide(r, find)
	})
	if err != nil {
		t.Fatal(err)
	}
	settled := map[string]string{}
	for _, result := range results {
		settled[result.Record.SourceID] = ""
		if result.Work != nil {
			settled[result.Record.SourceID] = result.Work.TMDB + result.Work.OpenLibrary + result.Work.MusicBrainz + result.Work.SoftwareKey
		}
	}
	return settled
}

func saveFilm(t *testing.T, ctx context.Context, db *Store, id string, titles ...string) {
	t.Helper()
	normalized := []string{}
	for _, title := range titles {
		normalized = append(normalized, model.NormalizeTitle(title))
	}
	if err := db.Metadata.Videos.SaveAIOWork(ctx, model.AIOWork{Type: "movie", TMDB: id, Titles: titles, Years: []int{2021}}, normalized); err != nil {
		t.Fatal(err)
	}
}

func TestIdentificationNeverDelaysACatalogNorMissesIt(t *testing.T) {
	parent, db := sharingDatabase(t)
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	publishSharingRow(t, ctx, db, "source", "orchard", `{"title":"Amber.Orchard.2021.1080p"}`, nil)
	publishSharingRow(t, ctx, db, "source", "almanac", `{"title":"Azure.Almanac.2021.1080p"}`, nil)
	for _, pass := range []struct {
		name, id, title string
		want            map[string]string
	}{
		{"no torrent had a match that the catalog could see", "101", "Amber Orchard", map[string]string{}},
		{"the catalog queued again the torrent of its film", "102", "Azure Almanac", map[string]string{"orchard": "101"}},
		{"another film concerns no torrent", "103", "Unrelated Story", map[string]string{"almanac": "102"}},
	} {
		if settled := identifyDuring(t, ctx, db, func() { saveFilm(t, ctx, db, pass.id, pass.title) }); !maps.Equal(settled, pass.want) {
			t.Fatalf("%s: %v left the queue, want %v", pass.name, settled, pass.want)
		}
	}
	if rows, err := db.AIOMatchBatch(ctx, 100); err != nil || len(rows) != 0 {
		t.Fatal("torrents are still queued", rows, err)
	}
}

func exportBooks(t *testing.T, ctx context.Context, db *Store, snapshot string, records ...books.Record) {
	t.Helper()
	if _, err := db.Metadata.Books.BeginOpenLibrary(ctx, snapshot, "fixture"); err != nil {
		t.Fatal(err)
	}
	if err := db.Metadata.Books.SaveOpenLibraryBatch(ctx, snapshot, 0, 1, records); err != nil {
		t.Fatal(err)
	}
}

// amberOrchard is a book and its author.
func amberOrchard() []books.Record {
	return []books.Record{
		{Revision: 1, Author: &books.Author{ID: "OL1A", Name: "Morgan Vale", Aliases: []string{}}},
		{Revision: 1, Work: &model.AIOWork{Type: "book", OpenLibrary: "OL1W", DisplayTitle: "The Amber Orchard", Years: []int{2021}, Book: model.BookInformation{AuthorKeys: []string{"OL1A"}}}},
	}
}

func TestBookExportIsNotMissedByTorrentsBeingIdentified(t *testing.T) {
	parent, db := sharingDatabase(t)
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	exportBooks(t, ctx, db, "https://archive.example/first.gz")
	if err := db.Metadata.Books.FinishOpenLibrary(ctx); err != nil {
		t.Fatal(err)
	}
	publishSharingRow(t, ctx, db, "source", "orchard", `{"title":"Morgan Vale - The Amber Orchard.epub","media_type":"book"}`, nil)
	settled := identifyDuring(t, ctx, db, func() {
		exportBooks(t, ctx, db, "https://archive.example/second.gz", amberOrchard()...)
	})
	if len(settled) != 0 {
		t.Fatal("the torrent left the queue without the book saved meanwhile", settled)
	}
	if settled = identifyDuring(t, ctx, db, func() {}); settled["orchard"] != "OL1W" {
		t.Fatal("the saved book was not found", settled)
	}
}

func TestEndOfAFirstImportIdentifiesTheTorrentsThatWaitedForIt(t *testing.T) {
	for _, catalog := range []struct {
		name, state, usual, unusual, work string
		// project saves the information, and returns the last step of the import.
		project func(t *testing.T, ctx context.Context, db *Store) func() error
	}{
		{"books", "ol_import_state", `{"title":"Morgan Vale - The Amber Orchard.epub"}`, `{"title":"Morgan Vale - The Amber Orchard","category_name":"Romans"}`, "OL1W",
			func(t *testing.T, ctx context.Context, db *Store) func() error {
				exportBooks(t, ctx, db, "https://archive.example/books.gz", amberOrchard()...)
				return func() error { return db.Metadata.Books.FinishOpenLibrary(ctx) }
			}},
		{"music", "mb_state", `{"title":"Synthetic Duo - Neon Horizon [FLAC]"}`, `{"title":"Synthetic Duo - Neon Horizon [WAV]"}`, "11111111-2222-3333-4444-555555555555",
			func(t *testing.T, ctx context.Context, db *Store) func() error {
				generation, selection := stageAlbum(t, ctx, db, "Neon Horizon")
				if _, _, _, err := db.Metadata.Music.ProjectMusicCatalog(ctx, generation, selection, nil); err != nil {
					t.Fatal(err)
				}
				return func() error {
					return db.Metadata.Music.FinishMusicDump(ctx, generation, music.DumpHeader{}, "20261114-002230", nil, selection)
				}
			}},
		{"software", "sw_sync_state", `{"title":"Example Editor v9.1.2 Win64"}`, `{"title":"Example Editor v9.1.2 x64"}`, "winget:example.app",
			func(t *testing.T, ctx context.Context, db *Store) func() error {
				generation, selection := stageSoftware(t, ctx, db, "Example Editor")
				if err := db.Metadata.Software.ProjectSoftwareCatalog(ctx, generation, nil); err != nil {
					t.Fatal(err)
				}
				return func() error { return db.Metadata.Software.FinishSoftwareSync(ctx, generation, generation, selection) }
			}},
	} {
		t.Run(catalog.name, func(t *testing.T) {
			parent, db := sharingDatabase(t)
			ctx, cancel := context.WithTimeout(parent, 20*time.Second)
			defer cancel()
			finish := catalog.project(t, ctx, db)
			publishSharingRow(t, ctx, db, "source", "usual", catalog.usual, nil)
			publishSharingRow(t, ctx, db, "source", "unusual", catalog.unusual, nil)
			if settled := identifyDuring(t, ctx, db, func() {}); !maps.Equal(settled, map[string]string{"usual": "", "unusual": ""}) {
				t.Fatal("torrents did not wait for the import", settled)
			}
			// Stop the import once it queued the usual titles, right before its end.
			end, err := db.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer postgres.Rollback(end)
			var blocker int32
			if err = end.QueryRow(ctx, `SELECT pg_backend_pid() FROM aiosources.`+catalog.state+` FOR UPDATE`).Scan(&blocker); err != nil {
				t.Fatal(err)
			}
			finished := make(chan error, 1)
			go func() { finished <- finish() }()
			waitForBlockedTransaction(t, ctx, db, blocker)
			identifyDuring(t, ctx, db, func() {})
			publishSharingRow(t, ctx, db, "source", "late", catalog.unusual, nil)
			identifyDuring(t, ctx, db, func() {
				postgres.Rollback(end)
				if err := <-finished; err != nil {
					t.Fatal(err)
				}
			})
			want := map[string]string{"usual": catalog.work, "unusual": catalog.work, "late": catalog.work}
			if settled := identifyDuring(t, ctx, db, func() {}); !maps.Equal(settled, want) {
				t.Fatalf("identified after the import: %v, want %v", settled, want)
			}
		})
	}
}

func TestChangesMadeDuringIdentificationWin(t *testing.T) {
	parent, db := sharingDatabase(t)
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	saveFilm(t, ctx, db, "101", "Amber Orchard")
	saveFilm(t, ctx, db, "102", "Azure Almanac")
	publishSharingRow(t, ctx, db, "source", "1", `{"title":"Amber.Orchard.2021.1080p"}`, nil)
	if settled := identifyDuring(t, ctx, db, func() {
		publishSharingRow(t, ctx, db, "source", "1", `{"title":"Azure.Almanac.2021.1080p"}`, nil)
	}); len(settled) != 0 {
		t.Fatal("the match of the former title was saved", settled)
	}
	if settled := identifyDuring(t, ctx, db, func() {}); settled["1"] != "102" {
		t.Fatal("the new title was not identified", settled)
	}
	items, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{})
	if err != nil || len(items.Items) != 1 {
		t.Fatal(items, err)
	}
	occurrence := items.Items[0].OccurrenceID
	detail, err := db.AIOReviewDetail(ctx, occurrence)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_match_queue(provider_id,source_id) VALUES('source','1')`); err != nil {
		t.Fatal(err)
	}
	if settled := identifyDuring(t, ctx, db, func() {
		choice := findVideoWorks(t, ctx, db, "amber orchard")[0]
		if err := db.SaveAIOReview(ctx, occurrence, model.AIOReviewInput{Fingerprint: detail.Record.Fingerprint, WorkID: choice.ID, WorkRevision: choice.Revision}); err != nil {
			t.Fatal(err)
		}
		// The torrent left the queue, and the update of its film queues it again.
		saveFilm(t, ctx, db, "101", "Amber Orchard", "Second Title")
	}); len(settled) != 0 {
		t.Fatal("an automatic match replaced the manual one", settled)
	}
	if settled := identifyDuring(t, ctx, db, func() {}); settled["1"] != "101" {
		t.Fatal("the manual match was lost", settled)
	}
}

func TestIdentificationLeavesTheQueueRowOfATorrentInUse(t *testing.T) {
	ctx, db := sharingDatabase(t)
	publishSharingRow(t, ctx, db, "source", "1", `{"title":"Example Film"}`, nil)
	rows, err := db.AIOMatchBatch(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	found, generation, err := db.searchAIOMatches(ctx, rows, matching.Decide)
	if err != nil || len(found) != 1 {
		t.Fatal(found, err)
	}
	review, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(review)
	if _, err = review.Exec(ctx, `SET LOCAL lock_timeout='1s'; SELECT 1 FROM aiosources.torrents FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	batch, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(batch)
	if settled, err := saveAIOMatches(ctx, batch, found, generation); err != nil || len(settled) != 0 {
		t.Fatal("a torrent in use was identified", settled, err)
	}
	if _, err = review.Exec(ctx, `DELETE FROM aiosources.aio_match_queue`); err != nil {
		t.Fatal("the batch kept the queue row of the torrent that it left", err)
	}
}

func TestAIOMatchCandidateEligibilityPrecedesOverflowLimit(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,years)
SELECT 'movie',n::text,ARRAY[2021] FROM generate_series(1,150) n;
INSERT INTO aiosources.aio_works(media_type,tmdb_id,years)
SELECT 'tv',n::text,ARRAY[1990] FROM generate_series(151,300) n;
INSERT INTO aiosources.aio_titles(work_id,title,normalized) SELECT id,'Example Serial','example serial' FROM aiosources.aio_works;`); err != nil {
		t.Fatal(err)
	}
	w := model.AIOWork{Type: "tv", TMDB: "301", IMDb: "tt1234567", Titles: []string{"Example Serial"}, Years: []int{2018}, SeasonYears: map[int]int{1: 2019}, EpisodeYears: map[string]int{"1:2": 2021}}
	if err := db.Metadata.Videos.SaveAIOWork(ctx, w, []string{"example serial"}); err != nil {
		t.Fatal(err)
	}
	publishSharingRow(t, ctx, db, "source", "1", `{"title":"Example.Serial.S01E02.2021"}`, nil)
	rows, _ := db.AIOMatchBatch(ctx, 100)
	year, episode := 2021, 2
	filter := model.AIOCandidateFilter{Title: "example serial", Type: "tv", Year: &year, Seasons: []int{1}, Episode: &episode}
	results, err := db.MatchAIOBatch(ctx, rows, func(r model.AIORecord, find model.CandidateSearch) (model.AIOMatchResult, error) {
		works, overflow, err := find(filter)
		if err != nil || overflow || len(works) != 1 || works[0].TMDB != "301" {
			t.Fatalf("impossible homonyms hid the valid episode candidate: %+v overflow=%v %v", works, overflow, err)
		}
		return model.AIOMatchResult{Record: r, Status: "matched", Work: &works[0]}, nil
	})
	if err != nil || len(results) != 1 {
		t.Fatal(results, err)
	}
	// The safety cap still rejects a genuinely crowded eligible candidate set.
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,years)
SELECT 'tv',n::text,ARRAY[2021] FROM generate_series(302,411) n;
INSERT INTO aiosources.aio_titles(work_id,title,normalized) SELECT id,'Example Serial','example serial' FROM aiosources.aio_works WHERE tmdb_id::int>=302;
INSERT INTO aiosources.aio_match_queue(provider_id,source_id) VALUES('source','1')`); err != nil {
		t.Fatal(err)
	}
	_, err = db.MatchAIOBatch(ctx, rows, func(r model.AIORecord, find model.CandidateSearch) (model.AIOMatchResult, error) {
		works, overflow, err := find(filter)
		if err != nil || !overflow || len(works) != 101 {
			t.Fatalf("real candidate overflow was suppressed: count=%d %v %v", len(works), overflow, err)
		}
		return model.AIOMatchResult{Record: r, Status: "ambiguous", Reason: "candidate safety cap"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAIOMetadataDeletionKeepsNewerJobsAndNoOpRefresh(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if err := db.Metadata.Videos.QueueAIOMetadata(ctx, "movie", []string{"101"}, true); err != nil {
		t.Fatal(err)
	}
	jobs, _ := db.Metadata.Videos.AIOMetadataJobs(ctx)
	if err := db.Metadata.Videos.QueueAIOMetadata(ctx, "movie", []string{"101"}, true); err != nil {
		t.Fatal(err)
	}
	if err := db.Metadata.Videos.DeleteAIOMetadataJob(ctx, jobs[0]); err != nil {
		t.Fatal(err)
	}
	jobs, _ = db.Metadata.Videos.AIOMetadataJobs(ctx)
	if len(jobs) != 1 || jobs[0].Version != 2 {
		t.Fatal("older 404 acknowledged a later notification", jobs)
	}
	if err := db.Metadata.Videos.DeleteAIOMetadataJob(ctx, jobs[0]); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"101", "102"} {
		if err := db.Metadata.Videos.SaveAIOWork(ctx, model.AIOWork{Type: "movie", TMDB: id, Titles: []string{"A Title"}, Years: []int{2021}}, []string{"a title"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.aio_works SET updated_at=now()-interval '31 days' WHERE tmdb_id='101'`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Metadata.Videos.QueueAIORefresh(ctx); err != nil {
			t.Fatal(err)
		}
	}
	jobs, _ = db.Metadata.Videos.AIOMetadataJobs(ctx)
	if len(jobs) != 1 || jobs[0].ID != "101" || jobs[0].Version != 1 {
		t.Fatal("freshness audit requeued recent data or reset a durable job", jobs)
	}
}
