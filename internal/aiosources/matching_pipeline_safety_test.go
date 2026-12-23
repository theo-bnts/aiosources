package aiosources

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestSeriesMatchingPublicationAndPackScopes(t *testing.T) {
	ctx, service, conn := testService(t)
	publicSources(t, ctx, service, "example")
	work := model.AIOWork{Type: "tv", TMDB: "101", IMDb: "tt1234567", Titles: []string{"Example Serial"}, Years: []int{2018}, SeasonYears: map[int]int{2: 2020}, EpisodeYears: map[string]int{"2:1": 2020, "2:3": 2021}}
	if err := service.DB.Metadata.Videos.SaveAIOWork(ctx, work, []string{"example serial"}); err != nil {
		t.Fatal(err)
	}
	other := work
	other.TMDB, other.IMDb, other.Years = "102", "tt2345678", []int{2024}
	other.SeasonYears, other.EpisodeYears = map[int]int{1: 2024}, nil
	if err := service.DB.Metadata.Videos.SaveAIOWork(ctx, other, []string{"example serial"}); err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		source, title, imdb, status string
		season, episode             *int
	}{
		{"native-episode", "Example.Serial.2021.1080p", "", "matched", new(2), new(3)},
		{"native-pack", "Example.Serial.2020.1080p", "", "matched", new(2), nil},
		{"split-year-pack", "Example.Serial.S02.2021.1080p", "", "matched", nil, nil},
		{"identified-pack", "Example.Serial.S01-S03.COMPLETE", "tt1234567", "matched", new(1), nil},
		{"ambiguous-pack", "Example.Serial.S01.COMPLETE", "", "ambiguous", nil, nil},
		{"wrong-season", "Example.Serial.S02E03.2021", "", "unmatched", new(1), new(3)},
		{"wrong-episode-year", "Example.Serial.S02E01.2021", "tt1234567", "unmatched", nil, nil},
	} {
		fields := map[string]any{"title": tc.title, "info_hash": fmt.Sprintf("%040x", i+1)}
		if tc.imdb != "" {
			fields["imdb_id"] = tc.imdb
		}
		if tc.season != nil {
			fields["season"] = *tc.season
		}
		if tc.episode != nil {
			fields["episode"] = *tc.episode
		}
		body, _ := json.Marshal(fields)
		if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('example',$1,$2)`, tc.source, body); err != nil {
			t.Fatal(err)
		}
		if err := service.Identification.Match(ctx); err != nil {
			t.Fatal(err)
		}
		var got string
		if err := conn.QueryRow(ctx, `SELECT status FROM aiosources.aio_matches WHERE source_id=$1`, tc.source).Scan(&got); err != nil || got != tc.status {
			t.Fatalf("%s: %s, want %s (%v)", tc.source, got, tc.status, err)
		}
	}
	token, err := testPrivateInstallation(t, ctx, service)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id       string
		returned int
	}{
		{"tt1234567:2:3", 4}, {"tt1234567:3:4", 1}, {"tt1234567:4:4", 0},
	} {
		streams, err := service.Player.Streams(ctx, "http://localhost", token, "series", tc.id)
		if err != nil || len(streams) != tc.returned {
			t.Fatalf("published %s: %d, want %d (%v)", tc.id, len(streams), tc.returned, err)
		}
	}
}

func TestSplitYearSeasonRequestDoesNotResetDeferredMetadataRetries(t *testing.T) {
	ctx, service, conn := testService(t)
	work := model.AIOWork{Type: "tv", TMDB: "101", IMDb: "tt1234567", Titles: []string{"Example Serial"}, Years: []int{2018}, SeasonYears: map[int]int{2: 2020}}
	// Without this homonym, the title alone would identify the series.
	film := model.AIOWork{Type: "movie", TMDB: "102", Titles: []string{"Example Serial"}, Years: []int{1990}}
	for _, w := range []model.AIOWork{work, film} {
		if err := service.DB.Metadata.Videos.SaveAIOWork(ctx, w, []string{"example serial"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('example','pack','{"title":"Example.Serial.S02.2021","imdb_id":"tt1234567"}')`); err != nil {
		t.Fatal(err)
	}
	if err := service.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}
	jobs, err := service.DB.Metadata.Videos.AIOMetadataJobs(ctx)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("missing season evidence was not requested: %+v %v", jobs, err)
	}
	if err := service.DB.Metadata.Videos.FinishAIOMetadata(ctx, jobs[0], false); err != nil {
		t.Fatal(err)
	}
	var before time.Time
	if err := conn.QueryRow(ctx, `SELECT next_attempt FROM aiosources.aio_metadata_jobs`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := conn.Exec(ctx, `UPDATE aiosources.torrents SET fields=jsonb_set(fields,'{size}',to_jsonb($1::int))`, i); err != nil {
			t.Fatal(err)
		}
		if err := service.Identification.Match(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var after time.Time
	var attempts int
	var version int64
	if err := conn.QueryRow(ctx, `SELECT attempts,version,next_attempt FROM aiosources.aio_metadata_jobs`).Scan(&attempts, &version, &after); err != nil || attempts != 1 || version != jobs[0].Version || !after.Equal(before) {
		t.Fatalf("repeated source updates reset retry: %d %d %v %v (%v)", attempts, version, before, after, err)
	}
	work.EpisodeYears = map[string]int{"2:3": 2021}
	if err := service.DB.Metadata.Videos.SaveAIOWork(ctx, work, []string{"example serial"}); err != nil {
		t.Fatal(err)
	}
	if err := service.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := conn.QueryRow(ctx, `SELECT status FROM aiosources.aio_matches`).Scan(&status); err != nil || status != "matched" {
		t.Fatal("new verified episode date did not recover the pack", status, err)
	}
	if err := service.DB.Metadata.Videos.SaveAIOWork(ctx, work, []string{"example serial"}); err != nil {
		t.Fatal(err)
	}
	state, err := service.DB.Metadata.Automation.AIOAutomationStatus(ctx)
	if err != nil || state.MatchingPending != 0 {
		t.Fatal("identical metadata requeued matching", state, err)
	}
}

func TestSourceVideoIDFormatsRequireCompatibleEvidence(t *testing.T) {
	ctx, service, conn := testService(t)
	for _, kind := range []string{"movie", "tv"} {
		work := model.AIOWork{Type: kind, TMDB: "42", IMDb: "tt0087123", Titles: []string{"Amber Horizon"}, Years: []int{1999}}
		if kind == "tv" {
			work.IMDb = "tt0087124"
		}
		if err := service.DB.Metadata.Videos.SaveAIOWork(ctx, work, []string{"amber horizon"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ id, fields, want string }{
		{"numeric", `{"title":"Amber.Horizon.1999","imdb_id":87123,"tmdb_id":42}`, "movie"},
		{"typed", `{"title":"Amber.Horizon.1999","attributes":{"tmdbid":["tv/42"]}}`, "tv"},
		{"episode", `{"title":"Amber.Horizon.S02E01","tmdb_id":"movie/42"}`, ""},
		{"category", `{"title":"Amber.Horizon.1999","tmdb_id":"tv/42","categories":[2040]}`, ""},
		{"wrong-year", `{"title":"Amber.Horizon.2005","tmdb_id":"tv/42"}`, ""},
		{"sequel", `{"title":"Amber.Horizon.2.1999","tmdb_id":"movie/42"}`, ""},
		{"wrong-id", `{"title":"Amber.Horizon.1999","tmdb_id":"movie/42","imdb_id":87124}`, ""},
		{"homonym", `{"title":"Amber.Horizon.1999","tmdb_id":42}`, ""},
	} {
		if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('example',$1,$2)`, tc.id, tc.fields); err != nil {
			t.Fatal(err)
		}
		if err := service.Identification.Match(ctx); err != nil {
			t.Fatal(err)
		}
		var got string
		if err := conn.QueryRow(ctx, `SELECT coalesce(w.media_type,'') FROM aiosources.aio_matches m LEFT JOIN aiosources.aio_works w ON w.id=m.work_id WHERE m.source_id=$1`, tc.id).Scan(&got); err != nil || got != tc.want {
			t.Fatalf("%s: got %q, want %q (%v)", tc.id, got, tc.want, err)
		}
	}
}
