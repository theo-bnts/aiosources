package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/catalog"
	"github.com/theo-bnts/aiosources/internal/testutil"
)

type aioFakeRow struct{ fields string }

func (r aioFakeRow) Scan(dest ...any) error {
	*dest[0].(*string) = "source"
	*dest[1].(*string) = "id"
	*dest[2].(*[]byte) = []byte(r.fields)
	*dest[3].(*string) = "fingerprint"
	return nil
}
func TestAIOFieldExtractionAcceptsNativeAndTorznabIDs(t *testing.T) {
	for _, fields := range []string{
		`{"title":"Title","info_hash":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","size":5000000000,"imdb_id":1234567,"tmdb_id":55,"tvdb_id":77,"season":1,"episode":2}`,
		`{"title":"Title","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":"5000000000","attributes":{"imdbid":["1234567"],"tmdbid":["55"],"tvdbid":["77"],"season":["1"],"episode":["2"]}}`,
		`{"title":"Title","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":5000000000,"external_ids":{"imdb":"tt1234567","tmdb":"55","tvdb":"77"},"season":1,"episode":2}`,
	} {
		r, err := catalog.ScanRecord(aioFakeRow{fields})
		if err != nil || r.IMDb != "tt1234567" || r.TMDB != "55" || r.TVDB != "77" || r.Size != 5000000000 || r.Season == nil || *r.Season != 1 || r.Episode == nil || *r.Episode != 2 {
			t.Fatalf("record %+v %v", r, err)
		}
	}
	for _, fields := range []string{`{"imdb_id":"tt1","attributes":{"imdbid":["2"]}}`, `{"attributes":{"imdbid":["1","2"]}}`} {
		r, err := catalog.ScanRecord(aioFakeRow{fields})
		if err != nil || r.IMDb != "invalid conflicting values" {
			t.Fatalf("conflicting IDs not retained as veto: %+v %v", r, err)
		}
	}
	r, err := catalog.ScanRecord(aioFakeRow{`{"season":1.5,"episode":-2}`})
	if err != nil || r.Season == nil || *r.Season != -1 || r.Episode == nil || *r.Episode != -1 {
		t.Fatal("invalid observations were treated as absent")
	}
	r, err = catalog.ScanRecord(aioFakeRow{`{"imdb_id":0,"tmdb_id":"0"}`})
	if err != nil || r.IMDb != "" || r.TMDB != "" {
		t.Fatal("absent zero IDs were treated as assertions")
	}
}
func TestAIOIncidentPersistence(t *testing.T) {
	ctx, dsn := testutil.NewDatabase(t)
	s, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for _, active := range []bool{true, true, false, false, true} {
		if err = s.Availability.AIOIncident(ctx, "torbox", active); err != nil {
			t.Fatal(err)
		}
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	var count int
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM aiosources.activity_logs WHERE kind='aiosources.incident'`).Scan(&count); err != nil || count != 3 {
		t.Fatalf("incident history %d %v", count, err)
	}
	var raw []byte
	if err = conn.QueryRow(ctx, `SELECT data FROM aiosources.activity_logs WHERE kind='aiosources.incident' LIMIT 1`).Scan(&raw); err != nil || !json.Valid(raw) {
		t.Fatal("invalid incident metadata")
	}
}
func TestAIOCacheResetRejectsPreResetWrites(t *testing.T) {
	ctx, dsn := testutil.NewDatabase(t)
	s, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	generation, err := s.Availability.AIOCacheGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Availability.ResetAIOCache(ctx); err != nil {
		t.Fatal(err)
	}
	v := model.AIOAvailability{Generation: generation, Hash: strings.Repeat("a", 40), Cached: true, CheckedAt: time.Now()}
	if err = s.Availability.SaveAIOAvailability(ctx, "torbox", "account", v); err != nil {
		t.Fatal(err)
	}
	out, err := s.Availability.AIOAvailability(ctx, "torbox", "account", []string{v.Hash}, time.Now().Add(-time.Minute))
	if err != nil || len(out) != 0 {
		t.Fatal("pre-reset task repopulated the cache")
	}
	v.Generation, err = s.Availability.AIOCacheGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Availability.SaveAIOAvailability(ctx, "torbox", "account", v); err != nil {
		t.Fatal(err)
	}
	out, err = s.Availability.AIOAvailability(ctx, "torbox", "account", []string{v.Hash}, time.Now().Add(-time.Minute))
	if err != nil || len(out) != 1 {
		t.Fatal("new generation did not publish")
	}
}

func TestAIOInventoryDoesNotErasePostSnapshotMetadata(t *testing.T) {
	ctx, dsn := testutil.NewDatabase(t)
	s, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	for _, id := range []string{"1", "2", "3"} {
		if err = s.Metadata.Videos.SaveAIOWork(ctx, model.AIOWork{Type: "movie", TMDB: id, Titles: []string{"Title"}}, []string{"title"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = conn.Exec(ctx, `UPDATE aiosources.aio_works SET updated_at=now()-interval '3 days' WHERE tmdb_id<>'3'`); err != nil {
		t.Fatal(err)
	}
	date := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	if err = s.Metadata.Videos.QueueAIOInventory(ctx, "movie", []string{"2", "2"}, date); err != nil {
		t.Fatal(err)
	}
	if err = s.Metadata.Videos.ReconcileAIOInventory(ctx, date); err != nil {
		t.Fatal(err)
	}
	var ids []string
	if err = conn.QueryRow(ctx, `SELECT ARRAY(SELECT tmdb_id FROM aiosources.aio_works ORDER BY tmdb_id)`).Scan(&ids); err != nil || strings.Join(ids, ",") != "2,3" {
		t.Fatalf("inventory retained %v: %v", ids, err)
	}
}

func TestAIOCandidateGenerationRejectsStaleDecision(t *testing.T) {
	ctx, dsn := testutil.NewDatabase(t)
	s, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if _, err = conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('source','1','{"title":"Title"}')`); err != nil {
		t.Fatal(err)
	}
	var r model.AIORecord
	r.Provider, r.SourceID, r.Normalized = "source", "1", "title"
	if err = conn.QueryRow(ctx, `SELECT md5(fields::text) FROM aiosources.torrents`).Scan(&r.Fingerprint); err != nil {
		t.Fatal(err)
	}
	r.CandidateGeneration, err = s.AIOCandidateGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Metadata.Videos.SaveAIOWork(ctx, model.AIOWork{Type: "movie", TMDB: "1", Titles: []string{"Title"}}, []string{"title"}); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveAIOMatch(ctx, r, "unmatched", "no candidates", nil); err != nil {
		t.Fatal(err)
	}
	var n int
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_matches`).Scan(&n); err != nil || n != 0 {
		t.Fatal("stale candidate set was published", err)
	}
	r.CandidateGeneration, err = s.AIOCandidateGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SaveAIOMatch(ctx, r, "unmatched", "current decision", nil); err != nil {
		t.Fatal(err)
	}
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_matches`).Scan(&n); err != nil || n != 1 {
		t.Fatal("current generation rejected", err)
	}
}

func TestAIOCandidateSearchUsesIndexesAtCatalogScale(t *testing.T) {
	ctx, dsn := testutil.NewDatabase(t)
	s, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if _, err = conn.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,years) SELECT 'movie',n::text,ARRAY[2021] FROM generate_series(1,50000) n;
INSERT INTO aiosources.aio_titles(work_id,title,normalized) SELECT id,md5(tmdb_id),md5(tmdb_id) FROM aiosources.aio_works;
ANALYZE aiosources.aio_works;ANALYZE aiosources.aio_titles;`); err != nil {
		t.Fatal(err)
	}
	if err = s.Metadata.Videos.SaveAIOWork(ctx, model.AIOWork{Type: "movie", TMDB: "50001", IMDb: "tt8888888", Titles: []string{"Unique Target Film"}, Years: []int{2021}}, []string{"unique target film"}); err != nil {
		t.Fatal(err)
	}
	works, overflow, err := s.AIOCandidates(ctx, "unique target film", "", "tt8888888", "")
	if err != nil || overflow || len(works) != 1 || works[0].TMDB != "50001" {
		t.Fatalf("catalog-scale candidates: %d %v %v", len(works), overflow, err)
	}
	var raw []byte
	if err = conn.QueryRow(ctx, `EXPLAIN (ANALYZE,FORMAT JSON) `+aioCandidatesQuery, "unique target film", "", "tt8888888", "", "", nil, []int{}, nil, false, []string{}).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	type planNode struct {
		NodeType string  `json:"Node Type"`
		Relation string  `json:"Relation Name"`
		Loops    float64 `json:"Actual Loops"`
		Plans    []json.RawMessage
	}
	var roots []struct{ Plan json.RawMessage }
	if err = json.Unmarshal(raw, &roots); err != nil {
		t.Fatal(err)
	}
	var inspect func(json.RawMessage)
	inspect = func(raw json.RawMessage) {
		var p planNode
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		if p.Loops > 0 && strings.Contains(p.NodeType, "Seq Scan") && (p.Relation == "aio_works" || p.Relation == "aio_titles") {
			t.Fatalf("catalog search traversed all %s rows", p.Relation)
		}
		for _, child := range p.Plans {
			inspect(child)
		}
	}
	for _, root := range roots {
		inspect(root.Plan)
	}
	// Long-lived pooled connections can use a generic prepared plan. A single
	// fresh custom-plan check does not cover the worker's steady-state queries.
	if _, err = conn.Exec(ctx, `SET plan_cache_mode=force_generic_plan`); err != nil {
		t.Fatal(err)
	}
	if err = conn.QueryRow(ctx, `EXPLAIN (ANALYZE,FORMAT JSON) `+aioCandidatesQuery, "unique target film", "", "tt8888888", "", "", nil, []int{}, nil, false, []string{}).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &roots); err != nil {
		t.Fatal(err)
	}
	for _, root := range roots {
		inspect(root.Plan)
	}
}

func TestSourceVideoIdentifiersPreserveNamespacesAndConflicts(t *testing.T) {
	for _, tc := range []struct{ fields, imdb, tmdb, kind string }{
		{`{"imdb_id":87123,"tmdb_id":42,"attributes":{"imdbid":["tt0087123"],"tmdbid":["movie/42"]}}`, "tt0087123", "42", "movie"},
		{`{"external_ids":{"tmdb":"tv/42","imdb":"12345678"}}`, "tt12345678", "42", "tv"},
		{`{"imdb_id":"tt12345"}`, "tt12345", "", ""},
		{`{"imdb_id":87123,"tt_id":"tt1087123"}`, "invalid conflicting values", "", ""},
	} {
		r, err := catalog.ScanRecord(aioFakeRow{tc.fields})
		if err != nil || r.IMDb != tc.imdb || r.TMDB != tc.tmdb || r.TMDBType != tc.kind {
			t.Fatalf("%s: got %q %q %q (%v)", tc.fields, r.IMDb, r.TMDB, r.TMDBType, err)
		}
	}
	for _, other := range []string{"tv/42", "movie/43", "show/42", "movie/", "movie/0", "movie/42/2", "movie/+42", "movie/042"} {
		r, err := catalog.ScanRecord(aioFakeRow{`{"tmdb_id":"movie/42","attributes":{"tmdbid":["` + other + `"]}}`})
		if err != nil || r.TMDB != "invalid conflicting values" {
			t.Fatalf("lost contradictory assertion %q: %+v %v", other, r, err)
		}
	}
}

func TestMatchingUpgradeQueuesOnlyUnreviewedMissesOnce(t *testing.T) {
	ctx, dsn := testutil.NewDatabase(t)
	db, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.migrateThrough(ctx, 127); err != nil {
		t.Fatal(err)
	}
	_, err = db.pool.Exec(ctx, `
INSERT INTO aiosources.torrents(provider_id,source_id,fields)
SELECT 'example',id,jsonb_build_object('title','RÃ©cit.2024') FROM unnest(ARRAY['miss','matched','ambiguous','manual','queued']) id;
INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
('example','untyped','{"title":"Synthetic.Duo.Horizon.2024.FLAC","media_type":"music"}'),
('example','unaffected','{"title":"Unknown.2024","media_type":"movie"}'),
('example','album','{"title":"Synthetic Duo - Horizon (2024) [FLAC]","media_type":"music"}'),
('example','weak','{"title":"Synthetic Duo - Horizon [FLAC]","media_type":"music"}');
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,status,reason,media_hint)
SELECT provider_id,source_id,fields_fingerprint,CASE WHEN source_id='ambiguous' THEN 'ambiguous' WHEN source_id IN ('matched','album','weak') THEN 'matched' ELSE 'unmatched' END,
 CASE source_id WHEN 'weak' THEN 'exact artist and album' ELSE 'fixture' END,CASE WHEN source_id IN ('album','weak') THEN 'music' ELSE '' END FROM aiosources.torrents;
INSERT INTO aiosources.aio_match_reviews(provider_id,source_id,fingerprint,evidence_fingerprint,media_type,tmdb_id)
VALUES('example','manual','fixture','fixture','','');
DELETE FROM aiosources.aio_match_queue WHERE source_id<>'queued';`)
	if err != nil {
		t.Fatal(err)
	}
	queued := func(want string) {
		t.Helper()
		var ids string
		var decisions int
		if err := db.pool.QueryRow(ctx, `SELECT string_agg(source_id||':'||version,',' ORDER BY source_id),(SELECT count(*) FROM aiosources.aio_matches) FROM aiosources.aio_match_queue`).Scan(&ids, &decisions); err != nil || ids != want || decisions != 9 {
			t.Fatalf("queue %q, decisions %d: %v", ids, decisions, err)
		}
	}
	for range 2 {
		if err := db.migrateThrough(ctx, 128); err != nil {
			t.Fatal(err)
		}
		queued("miss:1,queued:1,untyped:1")
	}
	for range 2 {
		if err := db.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		queued("ambiguous:1,miss:1,queued:1,unaffected:1,untyped:1,weak:1")
	}
}
