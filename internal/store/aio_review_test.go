package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestManualIdentificationSurvivesMetadataUpdatesButRequiresReviewOfChangedSources(t *testing.T) {
	ctx, db := sharingDatabase(t)
	for _, source := range []string{"one", "two"} {
		publishSharingRow(t, ctx, db, source, "item", `{"title":"Source release","info_hash":"`+strings.Repeat("a", 40)+`","download_url":"https://source.example/synthetic-private-value"}`, nil)
	}
	work := model.AIOWork{Type: "movie", TMDB: "101", IMDb: "tt1234567", Titles: []string{"Example Film"}, Years: []int{2021}}
	if err := db.Metadata.Videos.SaveAIOWork(ctx, work, []string{"example film"}); err != nil {
		t.Fatal(err)
	}
	items, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{ProviderID: "one"})
	if err != nil || len(items.Items) != 1 {
		t.Fatal(err)
	}
	occurrence := items.Items[0].OccurrenceID
	detail, err := db.AIOReviewDetail(ctx, occurrence)
	if err != nil {
		t.Fatal(err)
	}
	candidates, err := db.AIOReviewCandidates(ctx, "tt1234567", "tt1234567", "")
	if err != nil || len(candidates) != 1 {
		t.Fatal(err)
	}
	w := candidates[0]
	input := model.AIOReviewInput{Fingerprint: detail.Record.Fingerprint, WorkID: w.ID, WorkRevision: w.Revision}
	if err = db.SaveAIOReview(ctx, occurrence, input); err != nil {
		t.Fatal(err)
	}
	if err = db.SaveAIOReview(ctx, occurrence, input); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("concurrent review was accepted: %v", err)
	}
	if detail, err = db.AIOReviewDetail(ctx, occurrence); err != nil || detail.Work == nil || detail.PreviousWork != nil {
		t.Fatalf("the current choice is missing: %+v %v", detail, err)
	}
	streams, err := db.Catalog.AIOStreams(ctx, "imdb", "tt1234567", "movie")
	if err != nil || len(streams) != 1 || streams[0].Provider != "one" {
		t.Fatalf("review crossed source identities: %+v %v", streams, err)
	}
	var native string
	if err = db.pool.QueryRow(ctx, `SELECT fields->>'download_url' FROM aiosources.torrents WHERE provider_id='one'`).Scan(&native); err != nil || native != "https://source.example/synthetic-private-value" {
		t.Fatal("review rewrote source data", err)
	}
	work.Titles = append(work.Titles, "Example Alternative")
	if err = db.Metadata.Videos.SaveAIOWork(ctx, work, []string{"example film", "example alternative"}); err != nil {
		t.Fatal(err)
	}
	decide := func(record model.AIORecord, _ model.CandidateSearch) (model.AIOMatchResult, error) {
		return model.AIOMatchResult{Record: record, Status: "unmatched", Reason: "automatic test"}, nil
	}
	picks, err := db.AIOMatchBatch(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	results, err := db.MatchAIOBatch(ctx, picks, decide)
	if err != nil {
		t.Fatal(err)
	}
	for _, result := range results {
		if result.Record.Provider == "one" && (result.Status != "matched" || result.Reason != "manually reviewed" || result.Work.Revision <= w.Revision) {
			t.Fatalf("automatic update replaced review: %+v", result)
		}
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.torrents SET fields=jsonb_set(fields,'{size}','1000') WHERE provider_id='one'`); err != nil {
		t.Fatal(err)
	}
	picks, _ = db.AIOMatchBatch(ctx, 10)
	results, err = db.MatchAIOBatch(ctx, picks, decide)
	if err != nil || len(results) != 1 || results[0].Status != "matched" || results[0].Reason != "manually reviewed" {
		t.Fatal("annex updates invalidated a reviewed identity", err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.torrents SET fields=jsonb_set(fields,'{title}','"Changed release"') WHERE provider_id='one'`); err != nil {
		t.Fatal(err)
	}
	if err = db.SaveAIOReview(ctx, occurrence, model.AIOReviewInput{Fingerprint: input.Fingerprint, Revision: 1, WorkID: w.ID, WorkRevision: w.Revision}); !errors.Is(err, model.ErrConflict) {
		t.Fatal("stale source was reviewed", err)
	}
	picks, _ = db.AIOMatchBatch(ctx, 10)
	results, err = db.MatchAIOBatch(ctx, picks, decide)
	if err != nil || len(results) != 1 || results[0].Reason != "reviewed source changed" {
		t.Fatalf("changed source silently reused review: %+v %v", results, err)
	}
	streams, err = db.Catalog.AIOStreams(ctx, "imdb", "tt1234567", "movie")
	if err != nil || len(streams) != 0 {
		t.Fatal("obsolete manual correspondence published", err)
	}
	detail, err = db.AIOReviewDetail(ctx, occurrence)
	if err != nil || detail.Work != nil || detail.PreviousWork == nil || detail.PreviousWork.TMDB != "101" {
		t.Fatalf("the suspended choice is current or unknown: %+v %v", detail, err)
	}
	if err = db.SaveAIOReview(ctx, occurrence, model.AIOReviewInput{Fingerprint: detail.Record.Fingerprint, Revision: detail.Review.Revision, Automatic: true}); err != nil {
		t.Fatal(err)
	}
	picks, _ = db.AIOMatchBatch(ctx, 10)
	results, err = db.MatchAIOBatch(ctx, picks, decide)
	if err != nil || len(results) != 1 || results[0].Reason != "automatic test" {
		t.Fatal("automatic matching was not restored", err)
	}
}

func TestReviewedMetadataDeletionAndRestorationRemainSafe(t *testing.T) {
	ctx, db := sharingDatabase(t)
	publishSharingRow(t, ctx, db, "one", "item", `{"title":"Example series","season":1,"episode":2}`, nil)
	work := model.AIOWork{Type: "tv", TMDB: "201", IMDb: "tt2345678", Titles: []string{"Example Series"}, Years: []int{2022}}
	if err := db.Metadata.Videos.SaveAIOWork(ctx, work, []string{"example series"}); err != nil {
		t.Fatal(err)
	}
	items, _ := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{})
	id := items.Items[0].OccurrenceID
	detail, _ := db.AIOReviewDetail(ctx, id)
	works, _ := db.AIOReviewCandidates(ctx, "tt2345678", "tt2345678", "")
	season, episode := 3, 4
	input := model.AIOReviewInput{Fingerprint: detail.Record.Fingerprint, WorkID: works[0].ID, WorkRevision: works[0].Revision, OverrideEpisode: true, Season: &season, Episode: &episode}
	if err := db.SaveAIOReview(ctx, id, input); err != nil {
		t.Fatal(err)
	}
	record, err := db.Catalog.AIOTorrent(ctx, "one", "item")
	if err != nil || !record.ReviewedEpisode || *record.Season != 3 || *record.Episode != 4 {
		t.Fatal("reviewed episode not applied to playback", err)
	}
	if err = db.Metadata.Videos.DeleteAIOWork(ctx, "tv", "201"); err != nil {
		t.Fatal(err)
	}
	decide := func(record model.AIORecord, _ model.CandidateSearch) (model.AIOMatchResult, error) {
		t.Fatal("active review reached automatic matcher")
		return model.AIOMatchResult{}, nil
	}
	picks, _ := db.AIOMatchBatch(ctx, 10)
	results, err := db.MatchAIOBatch(ctx, picks, decide)
	if err != nil || len(results) != 1 || results[0].Reason != "reviewed information unavailable" {
		t.Fatalf("deleted reviewed work: %+v %v", results, err)
	}
	if err = db.Metadata.Videos.SaveAIOWork(ctx, work, []string{"example series"}); err != nil {
		t.Fatal(err)
	}
	picks, _ = db.AIOMatchBatch(ctx, 10)
	results, err = db.MatchAIOBatch(ctx, picks, decide)
	if err != nil || len(results) != 1 || results[0].Status != "matched" {
		t.Fatalf("restored information did not preserve review: %+v %v", results, err)
	}
	var validation *model.ValidationError
	if _, err = db.AIOReviewCandidates(ctx, "ex", "ex", ""); !errors.As(err, &validation) {
		t.Fatal("a short search is not explained", err)
	}
	// The limit counts characters: two hundred Cyrillic letters take twice as many bytes.
	long := strings.Repeat("д", model.ReviewQueryLimit)
	if _, err = db.AIOReviewCandidates(ctx, long, long, ""); err != nil {
		t.Fatal("a long title in another alphabet was refused", err)
	}
	if _, err = db.AIOReviewCandidates(ctx, long+"д", long+"д", ""); !errors.As(err, &validation) {
		t.Fatal("an oversized search is not explained", err)
	}
}

func TestReviewCandidatesUseCatalogLocaleYearAndNormalizedWordRules(t *testing.T) {
	ctx, db := sharingDatabase(t)
	for _, work := range []model.AIOWork{
		{Type: "movie", TMDB: "501", Years: []int{2021, 2024}, DisplayTitle: "Example Feature", LocalizedTitles: map[string]string{"fr": "Long Métrage Exemple", "en": "Example Feature"}, Titles: []string{"Example Feature", "Long Métrage Exemple"}},
		{Type: "tv", TMDB: "502", Years: []int{2010}, SeasonYears: map[int]int{2: 2020}, DisplayTitle: "Example Series", LocalizedTitles: map[string]string{"en": "Example Series"}, Titles: []string{"Example Series"}},
	} {
		if err := db.Metadata.Videos.SaveAIOWork(ctx, work, func() []string {
			titles := []string{}
			for _, title := range work.Titles {
				titles = append(titles, strings.ToLower(title))
			}
			return titles
		}()); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		query, normalized, kind, locale string
		year                            int
		want                            string
	}{
		{"Example.Feature", "example feature", "movie", "fr", 2024, "Long Métrage Exemple"},
		{"Example Feature", "example feature", "movie", "de", 2021, "Example Feature"},
		{"Example Series", "example series", "tv", "fr", 2015, "Example Series"},
	} {
		works, err := db.AIOReviewCandidates(ctx, tc.query, tc.normalized, tc.kind, model.CatalogSearchFilters{Year: tc.year, Language: tc.locale})
		if err != nil || len(works) != 1 || works[0].DisplayTitle != tc.want {
			t.Fatalf("inconsistent review candidate: %+v %v", works, err)
		}
	}
	works, err := db.AIOReviewCandidates(ctx, "Example Feature", "example feature", "movie", model.CatalogSearchFilters{Year: 2022})
	if err != nil || len(works) != 0 {
		t.Fatal("movie years became a continuous span", works, err)
	}
}
