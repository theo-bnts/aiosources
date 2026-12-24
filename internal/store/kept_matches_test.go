package store

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/catalog"
)

func TestTorrentsLeaveTheSearchOnlyWhenTheirIdentificationCanChange(t *testing.T) {
	ctx, db := sharingDatabase(t)
	catalogEntityFixture(t, ctx, db)
	const add = `UPDATE aiosources.torrents SET fields=fields || $1::jsonb WHERE provider_id='allowed'`
	const refresh = `INSERT INTO aiosources.aio_match_queue(provider_id,source_id) SELECT provider_id,source_id FROM aiosources.torrents
WHERE provider_id='allowed' ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`
	change := func(query string, args ...any) {
		t.Helper()
		if _, err := db.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	published := func() (streams []model.AIORecord, pending int64) {
		t.Helper()
		if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.torrents t `+aioDiagnosticJoins+` WHERE t.provider_id='allowed' AND `+aioDiagnosticStatus+`='pending'`).Scan(&pending); err != nil {
			t.Fatal(err)
		}
		streams, err := db.Catalog.AIOStreams(ctx, "imdb", "tt0000101", "movie")
		if err != nil {
			t.Fatal(err)
		}
		return streams, pending
	}
	entityVersion := func() (version int64) {
		t.Helper()
		if err := db.pool.QueryRow(ctx, `SELECT changed_tx FROM aiosources.catalog_entity_changes WHERE kind='metadata'`).Scan(&version); err != nil {
			t.Fatal(err)
		}
		return version
	}
	identifyAgain := func() {
		t.Helper()
		rows, err := db.AIOMatchBatch(ctx, 100)
		if err != nil || len(rows) != 2 {
			t.Fatal("the change is not queued", rows, err)
		}
		if _, err = db.MatchAIOBatch(ctx, rows, func(r model.AIORecord, find model.CandidateSearch) (model.AIOMatchResult, error) {
			works, _, err := find(model.AIOCandidateFilter{IMDb: "tt0000101", Type: "movie"})
			if err != nil || len(works) != 1 {
				return model.AIOMatchResult{}, model.ErrConflict
			}
			return model.AIOMatchResult{Record: r, Status: "matched", Work: &works[0]}, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	change(`WITH release AS (
 INSERT INTO aiosources.aio_release_groups(scope,scope_key,match_rule,match_key,confidence,member_count,provider_count)
 VALUES('hash',$1,'exact_info_hash','hash:'||$1,'exact',2,2) RETURNING id
) INSERT INTO aiosources.aio_release_group_members(group_id,provider_id,source_id,fingerprint,match_rule,contributed_audio)
SELECT release.id,provider_id,source_id,fields_fingerprint,'exact_info_hash',ARRAY['de'] FROM release CROSS JOIN aiosources.torrents WHERE provider_id='allowed'`, catalogTestHash)
	if streams, pending := published(); len(streams) != 2 || pending != 0 || !slices.Contains(streams[0].PropagatedLanguages, "de") {
		t.Fatal("the torrents are not published", streams, pending)
	}

	before := entityVersion()
	change(add, `{"audiolangs":["fr"],"resolution":"1080p","attributes":{"video_codec":"h264"}}`)
	change(add, `{"duration":5400}`)
	if streams, pending := published(); len(streams) != 2 || pending != 0 || !slices.Contains(streams[0].Languages, "fr") || streams[0].DurationSeconds != 5400 ||
		!slices.Contains(streams[0].PropagatedLanguages, "de") {
		t.Fatal("details withdrew the torrents or the languages of the same release elsewhere", streams, pending)
	}
	if entityVersion() != before {
		t.Error("details of a torrent marked its work as changed for shares")
	}
	change(`DELETE FROM aiosources.catalog_entity_changes`)
	change(`UPDATE aiosources.public_catalog_policy SET catalog_entities='{"metadata":true}'; UPDATE aiosources.aio_public_access SET enabled=TRUE,catalog_enabled=TRUE`)
	entityVersion() // A new share policy lists the work of these torrents.
	// Its queue row still refreshes the languages exchanged with other sources.
	identifyAgain()

	for name, withdraw := range map[string]func(){
		"identifier": func() { change(add, `{"tmdb_id":"101"}`) },
		"attribute":  func() { change(add, `{"attributes":{"imdbid":["tt0000101"]}}`) },
		"other reason after a detail": func() {
			change(add, `{"resolution":"720p"}`)
			change(refresh)
		},
		"detail after another reason": func() {
			change(refresh)
			change(add, `{"resolution":"2160p"}`)
		},
	} {
		withdraw()
		if streams, pending := published(); len(streams) != 0 || pending != 2 {
			t.Error(name, "kept a match that may have changed", streams, pending)
		}
		identifyAgain()
		if streams, pending := published(); len(streams) != 2 || pending != 0 {
			t.Fatal(name, "the torrents did not come back", streams, pending)
		}
	}
}

// The migration names the fields that no identification rule reads. A new rule
// that reads one of them needs a migration that takes it off that list.
func TestKeptMatchesIgnoreOnlyFieldsThatIdentificationNeverReads(t *testing.T) {
	ctx, db := sharingDatabase(t)
	read := func(ctx context.Context, sql string, args ...any) (record model.AIORecord, kept bool) {
		t.Helper()
		var fields string
		if err := db.pool.QueryRow(ctx, `SELECT f::text,aiosources.aio_identification_fields(f)=jsonb_build_object('title','Example') FROM (SELECT `+sql+` AS f) AS sample`, args...).Scan(&fields, &kept); err != nil {
			t.Fatal(err)
		}
		record, err := catalog.ScanRecordQueue(aioFakeQueueRow{aioFakeRow{fields}}, true)
		if err != nil {
			t.Fatal(err)
		}
		// Only the release groups read these three.
		record.Languages, record.PublishedAt, record.DurationSeconds = nil, nil, 0
		return record, kept
	}
	base, _ := read(ctx, `jsonb_build_object('title','Example')`)
	var ignored int
	for _, field := range model.CompactTorrentFields() {
		for _, sample := range []string{`"7"`, `"Other"`, `["2000"]`, `"movie"`, `"windows"`, `{"imdb":"tt1234567"}`} {
			for _, sql := range []string{
				`jsonb_build_object('title','Example')||jsonb_build_object($1::text,$2::jsonb)`,
				`jsonb_build_object('title','Example','attributes',jsonb_build_object($1::text,$2::jsonb))`,
			} {
				record, kept := read(ctx, sql, field, sample)
				if !kept {
					continue
				}
				if ignored++; !reflect.DeepEqual(record, base) {
					t.Errorf("identification reads %s, but its changes keep the match", field)
				}
			}
		}
	}
	if ignored == 0 {
		t.Fatal("no field keeps a match")
	}
}
