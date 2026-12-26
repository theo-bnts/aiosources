package store

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestCatalogCategoryPagesKeepGlobalRankingAndTotals(t *testing.T) {
	ctx, db := sharingDatabase(t)
	// Repeated ranking keys exercise the identifier tie-breaker across categories.
	for i := range 90 {
		kind := []string{"movie", "tv", "game", "book"}[i%4]
		var id int64
		var tmdb any
		igdb, openlibrary := "", ""
		switch kind {
		case "movie", "tv":
			tmdb = fmt.Sprint(1000 + i)
		case "game":
			igdb = fmt.Sprint(2000 + i)
		case "book":
			openlibrary = fmt.Sprintf("OL%dW", 3000+i)
		}
		if err := db.pool.QueryRow(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,igdb_id,openlibrary_id,display_title,book_normalized,years)
VALUES($1,$2,$3,$4,'Example Journey','example journey',$5) RETURNING id`, kind, tmdb, igdb, openlibrary, []int{2000 + i%7}).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_titles(work_id,title,normalized) VALUES($1,'Example Journey',$2)`, id, []string{"example journey", "example journey home", "example journey"}[i%3]); err != nil {
			t.Fatal(err)
		}
		source := fmt.Sprint(id)
		publishSharingRow(t, ctx, db, "fixture", source, `{"title":"Example.Journey","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`, nil)
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason,book_kind)
SELECT provider_id,source_id,fields_fingerprint,$1,1,'matched','fixture',$3 FROM aiosources.torrents WHERE source_id=$2`, id, source, []string{"ebook", "audiobook", "book"}[i%3]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.aio_match_queue`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query               string
		year, limit, offset int
		families            []string
	}{
		{"example journey", 0, 25, 0, []string{"movie,tv", "game", "ebook,audiobook,book"}},
		{"example journey", 0, 25, 25, []string{"movie,tv", "game", "ebook,audiobook,book"}},
		{"example journey", 0, 50, 50, []string{"movie,tv", "game", "ebook,audiobook,book"}},
		{"example journey", 2004, 25, 0, []string{"movie", "ebook,audiobook"}},
		{"example journey", 0, 25, 100, []string{"movie,tv", "game", "ebook,audiobook,book"}},
		{"1000", 0, 25, 0, []string{"movie,tv", "game", "ebook,audiobook,book"}},
		{"no result", 0, 25, 0, []string{"movie,tv", "game", "ebook,audiobook,book"}},
	} {
		selection := strings.Join(tc.families, ",")
		global, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: tc.query, Limit: tc.limit, Offset: tc.offset}, tc.query, model.CatalogSearchFilters{Type: selection, Year: tc.year, Language: "fr"})
		if err != nil {
			t.Fatal(err)
		}
		var items []model.CatalogTitle
		var total int64
		for _, family := range tc.families {
			page, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: tc.query, Limit: tc.limit + tc.offset}, tc.query, model.CatalogSearchFilters{Type: family, Year: tc.year, Language: "fr"})
			if err != nil {
				t.Fatal(err)
			}
			items = append(items, page.Items...)
			total += page.Total
		}
		slices.SortFunc(items, func(a, b model.CatalogTitle) int {
			if a.Ranking == nil || b.Ranking == nil {
				t.Fatal("search omitted ranking")
			}
			if d := b.Ranking.Precision - a.Ranking.Precision; d != 0 {
				return d
			}
			if a.Ranking.Relevance != b.Ranking.Relevance {
				if a.Ranking.Relevance > b.Ranking.Relevance {
					return -1
				}
				return 1
			}
			if d := b.Ranking.Year - a.Ranking.Year; d != 0 {
				return d
			}
			if a.ID < b.ID {
				return -1
			}
			if a.ID > b.ID {
				return 1
			}
			return 0
		})
		items = items[min(tc.offset, len(items)):min(tc.offset+tc.limit, len(items))]
		if total != global.Total || len(items) != len(global.Items) {
			t.Fatal("category totals or page length differ", tc, total, global.Total)
		}
		for i, item := range items {
			if item.ID != global.Items[i].ID || *item.Ranking != *global.Items[i].Ranking {
				t.Fatal("category ordering differs from global query", tc, i)
			}
		}
	}
	var id int64
	if err := db.pool.QueryRow(ctx, `SELECT id FROM aiosources.aio_works WHERE media_type='book' ORDER BY id LIMIT 1`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.aio_works SET years='{}' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.ol_editions(id,work_keys,title,normalized,year) SELECT 'OL9999M',ARRAY[openlibrary_id],'Example Journey','example journey',2099 FROM aiosources.aio_works WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	page, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "example journey"}, "example journey", model.CatalogSearchFilters{Type: "ebook,audiobook,book"})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range page.Items {
		if item.ID == id && (item.Ranking == nil || item.Ranking.Year != 0 || !slices.Equal(item.Years, []int{2099})) {
			t.Fatal("displayed edition year changed the global rank", item)
		}
	}
	detail, err := db.Catalog.CatalogTitle(ctx, id)
	if err != nil || detail.Ranking != nil {
		t.Fatal("detail should not include search-only ordering keys", err)
	}
}

func TestBookFormatFiltersAreDisjointAndCombineWithoutLosingTitles(t *testing.T) {
	ctx, db := sharingDatabase(t)
	for index, kind := range []string{"book", "ebook", "audiobook"} {
		id := []string{"OL100W", "OL200W", "OL300W"}[index]
		var workID int64
		if err := db.pool.QueryRow(ctx, `INSERT INTO aiosources.aio_works(media_type,openlibrary_id,display_title,book_normalized,years) VALUES('book',$1,'Example format','example format','{}') RETURNING id`, id).Scan(&workID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_titles(work_id,title,normalized) VALUES($1,'Example format','example format')`, workID); err != nil {
			t.Fatal(err)
		}
		publishSharingRow(t, ctx, db, "fixture", kind, `{"title":"Example format","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`, nil)
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason,book_kind) SELECT provider_id,source_id,fields_fingerprint,$1,1,'matched','fixture',$2 FROM aiosources.torrents WHERE source_id=$2`, workID, kind); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.aio_match_queue`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		selection string
		count     int64
	}{{"", 3}, {"book", 1}, {"ebook", 1}, {"audiobook", 1}, {"ebook,audiobook", 2}, {"book,ebook,audiobook", 3}} {
		page, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "example"}, "example", model.CatalogSearchFilters{Type: tc.selection})
		if err != nil || page.Total != tc.count {
			t.Fatalf("format %q: total=%d: %v", tc.selection, page.Total, err)
		}
		if tc.selection == "book" && page.Items[0].OpenLibrary != "OL100W" {
			t.Fatal("Other books included a known digital or audio format")
		}
		var media []string
		if tc.selection != "" {
			media = strings.Split(tc.selection, ",")
		}
		feed, err := db.PublicTorznabCatalog(ctx, model.TorznabQuery{Limit: 50}, nil, media, TorznabVisibility{Public: true, UncachedSources: []string{"fixture"}, CacheAfter: time.Now().Add(-time.Hour)}, nil)
		if err != nil || feed.Total != tc.count || int64(len(feed.Items)) != tc.count {
			t.Fatalf("Torznab formats %q: %+v %v", tc.selection, feed, err)
		}
	}
}

func TestCatalogSearchOnlyPublishesCurrentIdentifications(t *testing.T) {
	ctx, db := sharingDatabase(t)
	work := model.AIOWork{Type: "movie", TMDB: "101", IMDb: "tt1234567", Titles: []string{"Example Movie: New Day", "Un autre titre"}, Years: []int{2026}}
	if err := db.Metadata.Videos.SaveAIOWork(ctx, work, []string{"example movie new day", "un autre titre"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"one", "two", "changed", "revision", "queued"} {
		publishSharingRow(t, ctx, db, "source", id, `{"title":"Example.Movie.New.Day.2026","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","private_note":"synthetic-private-value"}`, nil)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
SELECT provider_id,source_id,CASE WHEN source_id='changed' THEN 'old' ELSE fields_fingerprint END,(SELECT id FROM aiosources.aio_works),CASE WHEN source_id='revision' THEN 99 ELSE 1 END,'matched','fixture' FROM aiosources.torrents;
DELETE FROM aiosources.aio_match_queue WHERE source_id<>'queued';`); err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct{ raw, normalized string }{{"Example Movie New Day", "example movie new day"}, {"Movie", "movie"}, {"autre", "autre"}, {"tt1234567", "tt1234567"}, {"101", "101"}} {
		page, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: q.raw}, q.normalized, model.CatalogSearchFilters{})
		if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].Title != func() string {
			if q.raw == "autre" {
				return "Un autre titre"
			}
			return work.Titles[0]
		}() || page.Items[0].Releases != 2 || !slices.Equal(page.Items[0].Providers, []string{"source"}) {
			t.Fatalf("search %q: %+v %v", q.raw, page, err)
		}
		rows, err := db.Catalog.CatalogRecords(ctx, page.Items[0].ID)
		if err != nil || len(rows) != 2 {
			t.Fatalf("current releases: %+v %v", rows, err)
		}
		for _, row := range rows {
			if !ValidOccurrenceID(row.OccurrenceID) || (row.SourceID != "one" && row.SourceID != "two") {
				t.Fatal("stale or unaddressable release published")
			}
		}
	}
	page, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "example", Limit: 1, Offset: 1}, "example", model.CatalogSearchFilters{})
	if err != nil || page.Total != 1 || len(page.Items) != 0 {
		t.Fatalf("offset changed total: %+v %v", page, err)
	}
	page, err = db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "example"}, "example", model.CatalogSearchFilters{Type: "tv"})
	if err != nil || page.Total != 0 {
		t.Fatal("media filter bypassed", err)
	}
	for _, kinds := range []string{"movie,tv", "movie,ebook", "movie,book", "movie,movie"} {
		page, err = db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "example"}, "example", model.CatalogSearchFilters{Type: kinds})
		if err != nil || page.Total != 1 || len(page.Items) != 1 {
			t.Fatal("combined media selection lost or duplicated a title", kinds, err)
		}
	}
	page, err = db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "private value"}, "private value", model.CatalogSearchFilters{})
	if err != nil || page.Total != 0 {
		t.Fatal("private fields were searchable", err)
	}
	for _, q := range []string{"", "x"} {
		if _, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: q}, q, model.CatalogSearchFilters{}); !errors.Is(err, model.ErrInvalid) {
			t.Fatal("short query accepted", err)
		}
	}
	var id int64
	if err := db.pool.QueryRow(ctx, `UPDATE aiosources.aio_works SET adult=true RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Catalog.CatalogTitle(ctx, id); !errors.Is(err, model.ErrNotFound) {
		t.Fatal("excluded work published", err)
	}
}

func TestCatalogWorkWithoutReleasesKeepsAnEmptySourceList(t *testing.T) {
	ctx, db := sharingDatabase(t)
	var id int64
	if err := db.pool.QueryRow(ctx, `WITH work AS (
 INSERT INTO aiosources.aio_works(media_type,tmdb_id,years) VALUES('movie','123','{2020}') RETURNING id
)
INSERT INTO aiosources.aio_titles(work_id,title,normalized)
 SELECT id,'Example Film','example film' FROM work RETURNING work_id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	unavailable, err := db.Catalog.CatalogWork(ctx, id)
	if err != nil || unavailable.Releases != 0 || unavailable.Providers == nil || len(unavailable.Providers) != 0 {
		t.Fatalf("unavailable title must have an empty source list: %+v %v", unavailable, err)
	}
	if _, err := db.Catalog.CatalogTitle(ctx, id); !errors.Is(err, model.ErrNotFound) {
		t.Fatal("unavailable work was published", err)
	}
	filter := model.CatalogSearchFilters{Type: "movie,ebook", Year: 2020, IncludeUnavailable: true}
	opts := model.ListOptions{Query: "example", Limit: 1}
	page, err := db.Catalog.CatalogTitles(ctx, opts, opts.Query, filter)
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != id || page.Items[0].Releases != 0 || page.Items[0].Providers == nil {
		t.Fatalf("full catalog result: %+v, %v", page, err)
	}
	opts.Offset = 1
	page, err = db.Catalog.CatalogTitles(ctx, opts, opts.Query, filter)
	if err != nil || page.Total != 1 || len(page.Items) != 0 {
		t.Fatalf("full catalog offset changed total: %+v, %v", page, err)
	}
}

func TestDisplayTitleDoesNotInvalidateMatching(t *testing.T) {
	ctx, db := sharingDatabase(t)
	w := model.AIOWork{Type: "movie", TMDB: "101", Titles: []string{"Original title", "Alternative title"}, Years: []int{2021}}
	if err := db.Metadata.Videos.SaveAIOWork(ctx, w, []string{"original title", "alternative title"}); err != nil {
		t.Fatal(err)
	}
	w.DisplayTitle = "Alternative title"
	if err := db.Metadata.Videos.SaveAIOWork(ctx, w, []string{"original title", "alternative title"}); err != nil {
		t.Fatal(err)
	}
	var title string
	var revision int
	if err := db.pool.QueryRow(ctx, `SELECT display_title,revision FROM aiosources.aio_works`).Scan(&title, &revision); err != nil || title != "Alternative title" || revision != 1 {
		t.Fatalf("presentation change invalidated matching: %q %d %v", title, revision, err)
	}
}

func TestCatalogSearchYearUsesKnownFilmDatesAndSeriesSpan(t *testing.T) {
	ctx, db := sharingDatabase(t)
	for _, work := range []model.AIOWork{
		{Type: "movie", TMDB: "101", Titles: []string{"Example Film"}, Years: []int{2020, 2022}},
		{Type: "tv", TMDB: "202", Titles: []string{"Example Series"}, Years: []int{2018}, SeasonYears: map[int]int{2: 2020}, EpisodeYears: map[string]int{"2:8": 2022}},
		{Type: "movie", TMDB: "303", Titles: []string{"Example Undated"}, Years: []int{}},
	} {
		if err := db.Metadata.Videos.SaveAIOWork(ctx, work, []string{"example " + work.Type}); err != nil {
			t.Fatal(err)
		}
		publishSharingRow(t, ctx, db, "source", work.TMDB, `{"title":"Example","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`, nil)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
 SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture' FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.tmdb_id=t.source_id;DELETE FROM aiosources.aio_match_queue;`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		year int
		kind string
		want int64
	}{
		{0, "", 3}, {2020, "", 2}, {2021, "", 1}, {2022, "", 2},
		{2019, "tv", 1}, {2021, "movie", 0}, {2022, "tv", 1}, {2023, "", 0},
	} {
		page, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "example", Limit: 1}, "example", model.CatalogSearchFilters{Type: tc.kind, Year: tc.year})
		if err != nil || page.Total != tc.want || len(page.Items) != min(1, int(tc.want)) {
			t.Fatalf("year %d type %q: %+v %v", tc.year, tc.kind, page, err)
		}
	}
	for _, year := range []int{-1, 999, 10000} {
		if _, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "example"}, "example", model.CatalogSearchFilters{Year: year}); !errors.Is(err, model.ErrInvalid) {
			t.Fatal("invalid year accepted", year, err)
		}
	}
}

func TestCatalogLocalTitlesUseBrowserQueryEnglishFallbackAndRelevance(t *testing.T) {
	ctx, db := sharingDatabase(t)
	for i, w := range []model.AIOWork{
		{Type: "movie", TMDB: "101", Titles: []string{"Example Ocean", "Océan Exemple"}, Years: []int{2000}, LocalizedTitles: map[string]string{"en": "Example Ocean", "fr": "Océan Exemple"}},
		{Type: "movie", TMDB: "102", Titles: []string{"Example Ocean", "Océan Exemple"}, Years: []int{2026}, LocalizedTitles: map[string]string{"en": "Example Ocean", "fr": "Océan Exemple"}},
		{Type: "movie", TMDB: "103", Titles: []string{"Example Oceanic Adventure"}, Years: []int{2030}, LocalizedTitles: map[string]string{"en": "Example Oceanic Adventure"}},
		{Type: "movie", TMDB: "104", Titles: []string{"The Example Ocean"}, Years: []int{2040}, LocalizedTitles: map[string]string{"en": "The Example Ocean"}},
	} {
		normalized := []string{"example ocean", "ocean exemple"}
		if i == 2 {
			normalized = []string{"example oceanic adventure"}
		}
		if i == 3 {
			normalized = []string{"the example ocean"}
		}
		if err := db.Metadata.Videos.SaveAIOWork(ctx, w, normalized); err != nil {
			t.Fatal(err)
		}
		publishSharingRow(t, ctx, db, "source", w.TMDB, `{"title":"Example","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`, nil)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
 SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture' FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.tmdb_id=t.source_id;DELETE FROM aiosources.aio_match_queue;`); err != nil {
		t.Fatal(err)
	}
	page, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "example ocean"}, "example ocean", model.CatalogSearchFilters{Language: "fr"})
	if err != nil || page.Total != 4 {
		t.Fatal(page, err)
	}
	if page.Items[0].TMDB != "102" || page.Items[1].TMDB != "101" || page.Items[2].TMDB != "104" || page.Items[3].TMDB != "103" || page.Items[0].Title != "Océan Exemple" {
		t.Fatal("relevance, year or browser title incorrect", page)
	}
	fallback, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "océan exemple"}, "ocean exemple", model.CatalogSearchFilters{Language: "ja"})
	if err != nil || fallback.Total != 2 || fallback.Items[0].Title != "Océan Exemple" {
		t.Fatal("query-language alias fallback lost", fallback, err)
	}
	detail, err := db.Catalog.CatalogTitle(ctx, page.Items[0].ID, "ja")
	if err != nil || detail.Title != "Example Ocean" {
		t.Fatal("English fallback lost", detail, err)
	}
}

func TestCatalogSearchRelevanceRanksExactArticlePrefixWholeWordPopularityAndMultiWord(t *testing.T) {
	ctx, db := sharingDatabase(t)
	type fixture struct {
		tmdb       string
		title      string
		normalized string
		year       int
		torrents   int
	}
	works := []fixture{
		// Single-word "star" relevance ladder:
		{"501", "Star", "star", 2005, 1},
		{"502", "The Star", "the star", 2021, 1},
		{"503", "Star Loom", "star loom", 1977, 25},
		{"504", "Star X", "star x", 2025, 1},
		{"505", "A Star Drifts West", "a star drifts west", 2018, 10},
		{"506", "Starlattice", "starlattice", 2010, 5},
		{"507", "Mistarch", "mistarch", 2025, 50},
		// Exact homonym popularity:
		{"601", "Lunavell", "lunavell", 2009, 25},
		{"602", "Lunavell", "lunavell", 2024, 1},
		// French article-stripped exact match:
		{"701", "Le Brumelier", "le brumelier", 1972, 10},
		{"702", "Le Brumelier 2", "le brumelier 2", 1974, 10},
		// Multi-word boundary vs mid-word accidental substring:
		{"801", "The Mill of the Clouds", "the mill of the clouds", 2001, 2},
		{"802", "Windmill Skyclouds", "windmill skyclouds", 2025, 20},
	}
	for _, w := range works {
		if err := db.Metadata.Videos.SaveAIOWork(ctx, model.AIOWork{
			Type:            "movie",
			TMDB:            w.tmdb,
			Titles:          []string{w.title},
			Years:           []int{w.year},
			LocalizedTitles: map[string]string{"en": w.title},
		}, []string{w.normalized}); err != nil {
			t.Fatal(err)
		}
		for i := range w.torrents {
			sourceID := fmt.Sprintf("%s-%d", w.tmdb, i)
			publishSharingRow(t, ctx, db, "fixture", sourceID, `{"title":"Release","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`, nil)
			if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture'
FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.tmdb_id=$1
WHERE t.provider_id='fixture' AND t.source_id=$2`, w.tmdb, sourceID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.aio_match_queue`); err != nil {
		t.Fatal(err)
	}

	starPage, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "star", Limit: 20}, "star", model.CatalogSearchFilters{Type: "movie,tv"})
	if err != nil {
		t.Fatal(err)
	}
	gotStar := make([]string, 0, len(starPage.Items))
	for _, item := range starPage.Items {
		gotStar = append(gotStar, item.TMDB)
	}
	wantStar := []string{"501", "502", "503", "504", "505", "506", "507"}
	if !slices.Equal(gotStar, wantStar) {
		t.Fatalf("star ranking = %v, want %v (items=%+v)", gotStar, wantStar, starPage.Items)
	}

	lunavellPage, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "lunavell", Limit: 10}, "lunavell", model.CatalogSearchFilters{Type: "movie,tv"})
	if err != nil {
		t.Fatal(err)
	}
	if len(lunavellPage.Items) != 2 || lunavellPage.Items[0].TMDB != "601" || lunavellPage.Items[1].TMDB != "602" {
		t.Fatalf("popular exact homonym should rank first: %+v", lunavellPage.Items)
	}

	brumelierPage, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "brumelier", Limit: 10}, "brumelier", model.CatalogSearchFilters{Type: "movie,tv"})
	if err != nil {
		t.Fatal(err)
	}
	if len(brumelierPage.Items) != 2 || brumelierPage.Items[0].TMDB != "701" || brumelierPage.Items[1].TMDB != "702" {
		t.Fatalf("article-stripped exact title should beat prefix sequel: %+v", brumelierPage.Items)
	}

	millPage, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "mill clouds", Limit: 10}, "mill clouds", model.CatalogSearchFilters{Type: "movie,tv"})
	if err != nil {
		t.Fatal(err)
	}
	if len(millPage.Items) != 2 || millPage.Items[0].TMDB != "801" || millPage.Items[1].TMDB != "802" {
		t.Fatalf("multi-word boundary match should beat mid-word substring despite higher torrents: %+v", millPage.Items)
	}
}

func TestBookSearchRanksWordStartsBeforePartsOfWords(t *testing.T) {
	ctx, db := sharingDatabase(t)
	// The accidental match is closer in length, so only the word starts put it second.
	if _, err := db.pool.Exec(ctx, `
 INSERT INTO aiosources.aio_works(media_type,openlibrary_id,display_title,book_normalized,years) VALUES
 ('book','OL1W','Mill of the Synthetic Clouds','mill of the synthetic clouds','{2020}'),('book','OL2W','Windmill Clouds','windmill clouds','{2020}'),
 ('book','OL3W','First Work','first work','{2020}'),('book','OL4W','Second Work','second work','{2020}'),('book','OL5W','Cloudstewardry','cloudstewardry','{2020}');
 INSERT INTO aiosources.ol_authors(id,name,normalized) VALUES('OL1A','Ward Example','ward example');
 UPDATE aiosources.aio_works SET book_data='{"author_keys":["OL1A"]}' WHERE openlibrary_id='OL1W';
 INSERT INTO aiosources.ol_editions(id,work_keys,title,normalized) VALUES
 ('OL3M','{OL3W}','Lamp of the Synthetic Rivers','lamp of the synthetic rivers'),('OL4M','{OL4W}','Headlamp Rivers','headlamp rivers');
 INSERT INTO aiosources.torrents(provider_id,source_id,fields) SELECT 'source',openlibrary_id,'{"title":"Sample"}' FROM aiosources.aio_works;
 INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
 SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture' FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.openlibrary_id=t.source_id;
 DELETE FROM aiosources.aio_match_queue;`); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{"mill clouds": "OL1W", "lamp rivers": "OL3W", "clouds ward": "OL1W"} {
		works, err := db.AIOReviewCandidates(ctx, query, query, "book")
		if err != nil || len(works) != 2 || works[0].OpenLibrary != want {
			t.Errorf("review of %q: %+v %v", query, works, err)
		}
		for _, unavailable := range []bool{false, true} {
			page, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: query}, query, model.CatalogSearchFilters{Type: "book", IncludeUnavailable: unavailable})
			if err != nil || len(page.Items) != 2 || page.Items[0].OpenLibrary != want {
				t.Errorf("%q with unavailable=%v: %+v %v", query, unavailable, page.Items, err)
			}
		}
	}
}

func TestMusicSearchKeepsArtistAliasAndLabelRanking(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `
 INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('source','one','{"title":"Sample"}');
 INSERT INTO aiosources.aio_works(media_type,musicbrainz_id,display_title,music_data,years)
 VALUES('music','11111111-2222-3333-4444-555555555555','Sample',
 '{"artists":["Sample.Name"],"artist_credit":"Amber—Quay","artist_aliases":["Hidden-Credit"],"labels":["Test Records"]}','{}');
 INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason,music_kind)
 SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture','music'
 FROM aiosources.torrents t CROSS JOIN aiosources.aio_works w;
 DELETE FROM aiosources.aio_match_queue;`); err != nil {
		t.Fatal(err)
	}
	for q, precision := range map[string]int{"sample name": 5, "amber quay": 5, "hidden credit": 4, "test records": 2, "cred": 2, "amber records": 0} {
		page, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: q}, q, model.CatalogSearchFilters{Type: "music"})
		if err != nil || (precision == 0 && page.Total != 0) || (precision != 0 && (page.Total != 1 || len(page.Items) != 1 || page.Items[0].Ranking == nil || page.Items[0].Ranking.Precision != precision)) {
			t.Fatalf("music search %q: %+v, %v", q, page, err)
		}
	}
}

func TestMusicSearchFindsPartOfANameInAnyScript(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `
 INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('source','one','{"title":"Sample"}');
 INSERT INTO aiosources.aio_works(media_type,musicbrainz_id,display_title,music_data,years)
 VALUES('music','11111111-2222-3333-4444-555555555555','Sample',
 '{"artists":["Éloïse Dumontière","ドラゴンの森","하늘나무","Йолкин Хор","Plain Singer"]}','{}');
 INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason,music_kind)
 SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture','music'
 FROM aiosources.torrents t CROSS JOIN aiosources.aio_works w;
 DELETE FROM aiosources.aio_match_queue;`); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"Dumontière", "dumontiere", "eloise", "ドラゴン", "하늘", "Йолкин", "plain"} {
		page, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: q}, model.NormalizeTitle(q), model.CatalogSearchFilters{Type: "music"})
		if err != nil || page.Total != 1 {
			t.Errorf("music search %q: %+v, %v", q, page, err)
		}
	}
	for _, name := range []string{"Éloïse Dumontière", "ドラゴンの森", "하늘나무", "Йолкин Хор", "Sample.Name", "Amber—Quay"} {
		var normalized string
		if err := db.pool.QueryRow(ctx, `SELECT aiosources.music_term_norm($1)`, name).Scan(&normalized); err != nil || normalized != model.NormalizeTitle(name) {
			t.Errorf("%q is normalized as %q, not %q: %v", name, normalized, model.NormalizeTitle(name), err)
		}
	}
}

func TestSearchRanksIdentifiersAndCatalogNumbers(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `
 INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('source','one','{"title":"Sample"}'),('source','two','{"title":"Sample"}'),('source','three','{"title":"Sample"}');
 INSERT INTO aiosources.aio_works(media_type,tmdb_id,musicbrainz_id,display_title,years) VALUES
 ('movie','4711','','Unrelated Story','{2020}'),('movie','8123','','4711','{2021}'),
 ('music',NULL,'11111111-2222-3333-4444-555555555555','Sample Album','{2022}');
 INSERT INTO aiosources.aio_titles(work_id,title,normalized) SELECT id,display_title,lower(display_title) FROM aiosources.aio_works;
 INSERT INTO aiosources.mb_release_groups(id,gid,name,artist_credit) VALUES(1,'11111111-2222-3333-4444-555555555555','Sample Album',1);
 INSERT INTO aiosources.mb_releases(id,gid,release_group_id,name) VALUES(1,'11111111-2222-3333-4444-555555555556',1,'Sample Album');
 INSERT INTO aiosources.mb_release_labels(id,release_id,label_id,catalog_number,catalog_normalized) VALUES(1,1,1,'EXA CD-92','exacd92'),(2,1,2,'4711','4711');
 INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
 SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture'
 FROM (SELECT *,row_number() OVER (ORDER BY source_id) n FROM aiosources.torrents) t JOIN (SELECT *,row_number() OVER (ORDER BY id) n FROM aiosources.aio_works) w USING(n);
 DELETE FROM aiosources.aio_match_queue;`); err != nil {
		t.Fatal(err)
	}
	titles := func(q string, unavailable bool) (out []string) {
		t.Helper()
		page, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: q}, model.NormalizeTitle(q), model.CatalogSearchFilters{IncludeUnavailable: unavailable})
		if err != nil {
			t.Fatal(q, err)
		}
		for _, item := range page.Items {
			out = append(out, item.Title)
		}
		return out
	}
	for _, unavailable := range []bool{false, true} {
		if got := titles("4711", unavailable); len(got) != 3 || got[0] != "4711" {
			t.Errorf("an identifier came before the title itself: %q", got)
		}
		if got := titles("8123", unavailable); len(got) != 1 || got[0] != "4711" {
			t.Errorf("a number no longer finds its identifier: %q", got)
		}
		for _, q := range []string{"EXA CD-92", "EXA CD 92", "EXACD92", "exacd92"} {
			if got := titles(q, unavailable); len(got) != 1 || got[0] != "Sample Album" {
				t.Errorf("catalog number %q: %q", q, got)
			}
		}
	}
	works, err := db.AIOReviewCandidates(ctx, "4711", "4711", "")
	if err != nil || len(works) != 3 || works[0].DisplayTitle != "4711" {
		t.Error("the review ranks an identifier before the title itself", works, err)
	}
	if works, err = db.AIOReviewCandidates(ctx, "EXA CD-92", "exa cd 92", "music"); err != nil || len(works) != 1 {
		t.Error("the review does not find a catalog number", works, err)
	}
}

func TestCatalogSearchRanksTVSeriesByAverageTorrentsPerEpisodeAndFormatsRates(t *testing.T) {
	ctx, db := sharingDatabase(t)
	insertWork := func(kind, tmdb, title string) int64 {
		var id int64
		if err := db.pool.QueryRow(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,display_title,years) VALUES($1,$2,$3,'{2026}') RETURNING id`, kind, tmdb, title).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_titles(work_id,title,normalized) VALUES($1,$2,'example tv')`, id, title); err != nil {
			t.Fatal(err)
		}
		return id
	}
	seq := 0
	addTorrent := func(workID int64, title string, queued, stale bool) string {
		seq++
		sourceID := fmt.Sprintf("tv-%d", seq)
		publishSharingRow(t, ctx, db, "fixture", sourceID, fmt.Sprintf(`{"title":%q,"info_hash":"%040x"}`, title, seq), nil)
		fpMatch := "t.fields_fingerprint"
		if stale {
			fpMatch = "'stale'"
		}
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
 SELECT t.provider_id,t.source_id,`+fpMatch+`,$2,w.revision,'matched','fixture'
 FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.id=$2
 WHERE t.provider_id='fixture' AND t.source_id=$1`, sourceID, workID); err != nil {
			t.Fatal(err)
		}
		if !queued {
			if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.aio_match_queue WHERE provider_id='fixture' AND source_id=$1`, sourceID); err != nil {
				t.Fatal(err)
			}
		}
		return sourceID
	}

	movie := insertWork("movie", "9101", "Example TV")
	weekly := insertWork("tv", "9102", "Example TV")
	singleSeason := insertWork("tv", "9103", "Example TV")
	seasonPack := insertWork("tv", "9104", "Example TV")
	dailySoap := insertWork("tv", "9105", "Example TV")
	reviewed := insertWork("tv", "9106", "Example TV")

	for i := range 10 {
		addTorrent(movie, fmt.Sprintf("Example.TV.Movie.%d.1080p", i), false, false)
	}
	// Weekly: 2 eps x 6 = 12 -> 6/ep (plus 1 queued and 1 stale ignored).
	for ep := 1; ep <= 2; ep++ {
		for r := range 6 {
			addTorrent(weekly, fmt.Sprintf("Example.TV.S01E%02d.R%d.1080p", ep, r), false, false)
		}
	}
	addTorrent(weekly, "Example.TV.S01E03.Queued.1080p", true, false)
	addTorrent(weekly, "Example.TV.S01E04.Stale.1080p", false, true)

	// Single-season pack show: 5 torrents on S01 -> 5 score, no per-season rate shown.
	for r := range 5 {
		addTorrent(singleSeason, fmt.Sprintf("Example.TV.S01.R%d.COMPLETE.1080p", r), false, false)
	}
	// Multi-season pack show: 4 seasons x 2 = 8 -> 2/season.
	for s := 1; s <= 4; s++ {
		for r := range 2 {
			addTorrent(seasonPack, fmt.Sprintf("Example.TV.S%02d.R%d.1080p", s, r), false, false)
		}
	}
	// Daily soap: 20 episodes x 1 = 20 total, yet only 1/ep so ranked below Weekly (6/ep) and SeasonPack (2/season).
	for ep := 1; ep <= 20; ep++ {
		addTorrent(dailySoap, fmt.Sprintf("Example.TV.S01E%02d.1080p", ep), false, false)
	}
	// Reviewed show: 2 unnumbered releases mapped to S01E01 and S01E02 -> 2 total, 2 episodes -> 1/ep.
	rev1 := addTorrent(reviewed, "Example TV Broadcast One", false, false)
	rev2 := addTorrent(reviewed, "Example TV Broadcast Two", false, false)
	for i, sid := range []string{rev1, rev2} {
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_match_reviews(
 provider_id,source_id,fingerprint,evidence_fingerprint,media_type,tmdb_id,override_episode,season,episode
) SELECT t.provider_id,t.source_id,t.fields_fingerprint,md5(aiosources.aio_review_evidence(t.fields)::text),'tv','9106',TRUE,1,$2
 FROM aiosources.torrents t WHERE t.provider_id='fixture' AND t.source_id=$1`, sid, i+1); err != nil {
			t.Fatal(err)
		}
	}

	// The source has described this torrent differently since its correction.
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_match_reviews(
 provider_id,source_id,fingerprint,evidence_fingerprint,media_type,tmdb_id,override_episode,season,episode
) SELECT m.provider_id,m.source_id,m.fingerprint,'outdated','tv',w.tmdb_id,TRUE,9,9
 FROM aiosources.aio_matches m JOIN aiosources.aio_works w ON w.id=m.work_id WHERE w.id=$1 ORDER BY m.source_id LIMIT 1`, weekly); err != nil {
		t.Fatal(err)
	}

	filtered, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "example tv", Limit: 20}, "example tv", model.CatalogSearchFilters{Type: "movie,tv"})
	if err != nil {
		t.Fatal(err)
	}
	global, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "example tv", Limit: 20}, "example tv", model.CatalogSearchFilters{})
	if err != nil {
		t.Fatal(err)
	}
	wantOrder := []int64{movie, weekly, singleSeason, seasonPack, dailySoap, reviewed}
	if len(filtered.Items) != len(wantOrder) || len(global.Items) != len(wantOrder) {
		t.Fatalf("unexpected counts filtered=%d global=%d", len(filtered.Items), len(global.Items))
	}
	for i, wantID := range wantOrder {
		if filtered.Items[i].ID != wantID || global.Items[i].ID != wantID {
			t.Fatalf("pos %d: filtered=%d global=%d want=%d", i, filtered.Items[i].ID, global.Items[i].ID, wantID)
		}
		if *filtered.Items[i].Ranking != *global.Items[i].Ranking {
			t.Fatalf("pos %d ranking diverged between filtered and global: %+v vs %+v", i, filtered.Items[i].Ranking, global.Items[i].Ranking)
		}
	}
	if got := filtered.Items[1]; got.Releases != 12 || got.Episodes != 2 || got.TorrentsPerEpisode != 6 || got.TorrentsPerSeason != 0 {
		t.Fatalf("weekly TV metrics = %+v", got)
	}
	if got := filtered.Items[2]; got.Releases != 5 || got.SeasonCount != 1 || got.TorrentsPerEpisode != 0 || got.TorrentsPerSeason != 0 {
		t.Fatalf("single-season TV metrics = %+v", got)
	}
	if got := filtered.Items[3]; got.Releases != 8 || got.SeasonCount != 4 || got.TorrentsPerSeason != 2 || got.TorrentsPerEpisode != 0 {
		t.Fatalf("season-pack TV metrics = %+v", got)
	}
	if got := filtered.Items[4]; got.Releases != 20 || got.Episodes != 20 || got.TorrentsPerEpisode != 1 {
		t.Fatalf("daily soap TV metrics = %+v", got)
	}
	if got := filtered.Items[5]; got.Releases != 2 || got.Episodes != 2 || got.TorrentsPerEpisode != 1 {
		t.Fatalf("reviewed TV metrics = %+v", got)
	}
}

func TestCatalogSearchPrecisionTierPaginationWithTVAndUnavailable(t *testing.T) {
	ctx, db := sharingDatabase(t)
	insertWork := func(kind, tmdb, title, norm string) int64 {
		var id int64
		if err := db.pool.QueryRow(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,display_title,years) VALUES($1,$2,$3,'{2026}') RETURNING id`, kind, tmdb, title).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_titles(work_id,title,normalized) VALUES($1,$2,$3)`, id, title, norm); err != nil {
			t.Fatal(err)
		}
		return id
	}
	seq := 0
	addTorrents := func(workID int64, prefix string, count int) {
		for range count {
			seq++
			sid := fmt.Sprintf("tier-%d", seq)
			publishSharingRow(t, ctx, db, "fixture", sid, fmt.Sprintf(`{"title":"%s.%d.1080p","info_hash":"%040x"}`, prefix, seq, seq), nil)
			if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
 SELECT t.provider_id,t.source_id,t.fields_fingerprint,$2,w.revision,'matched','fixture'
 FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.id=$2
 WHERE t.provider_id='fixture' AND t.source_id=$1`, sid, workID); err != nil {
				t.Fatal(err)
			}
			if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.aio_match_queue WHERE provider_id='fixture' AND source_id=$1`, sid); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Precision 8 (exact match)
	exactTV := insertWork("tv", "9201", "Example Tier", "example tier")
	addTorrents(exactTV, "Example.Tier.S01E01", 4)

	// Precision 6 (prefix match): two available TV shows + one available movie + one unavailable TV show
	prefixTVHigh := insertWork("tv", "9202", "Example Tier Alpha", "example tier alpha")
	addTorrents(prefixTVHigh, "Example.Tier.Alpha.S01E01", 6)
	prefixTVLow := insertWork("tv", "9203", "Example Tier Beta", "example tier beta")
	addTorrents(prefixTVLow, "Example.Tier.Beta.S01E01", 2)
	addTorrents(prefixTVLow, "Example.Tier.Beta.S01E02", 2)
	prefixMovie := insertWork("movie", "9204", "Example Tier Gamma", "example tier gamma")
	addTorrents(prefixMovie, "Example.Tier.Gamma.Movie", 3)
	_ = insertWork("tv", "9205", "Example Tier Delta", "example tier delta") // unavailable

	// Precision 4 (word boundary substring): one available TV (multi-season) + one unavailable TV + one movie
	subTV := insertWork("tv", "9206", "Inside Example Tier World", "inside example tier world")
	addTorrents(subTV, "Inside.Example.Tier.S01", 3)
	addTorrents(subTV, "Inside.Example.Tier.S02", 3)
	subMovie := insertWork("movie", "9207", "Story Example Tier", "story example tier")
	addTorrents(subMovie, "Story.Example.Tier", 2)
	_ = insertWork("tv", "9208", "Missing Example Tier", "missing example tier") // unavailable

	for _, includeUnavailable := range []bool{false, true} {
		filters := model.CatalogSearchFilters{Type: "movie,tv", IncludeUnavailable: includeUnavailable}
		full, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "example tier", Limit: 20}, "example tier", filters)
		if err != nil {
			t.Fatalf("includeUnavailable=%v full failed: %v", includeUnavailable, err)
		}
		wantTotal := int64(6)
		if includeUnavailable {
			wantTotal = 8
		}
		if full.Total != wantTotal || int64(len(full.Items)) != wantTotal {
			t.Fatalf("includeUnavailable=%v total=%d items=%d want=%d", includeUnavailable, full.Total, len(full.Items), wantTotal)
		}

		var collected []model.CatalogTitle
		for _, offset := range []int{0, 2, 4, 6} {
			page, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "example tier", Limit: 2, Offset: offset}, "example tier", filters)
			if err != nil {
				t.Fatalf("includeUnavailable=%v offset=%d failed: %v", includeUnavailable, offset, err)
			}
			if page.Total != full.Total {
				t.Fatalf("includeUnavailable=%v offset=%d total=%d want=%d", includeUnavailable, offset, page.Total, full.Total)
			}
			collected = append(collected, page.Items...)
		}
		pastEnd, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: "example tier", Limit: 2, Offset: 20}, "example tier", filters)
		if err != nil || pastEnd.Total != full.Total || len(pastEnd.Items) != 0 {
			t.Fatalf("includeUnavailable=%v past-end got %+v err=%v", includeUnavailable, pastEnd, err)
		}
		if len(collected) != len(full.Items) {
			t.Fatalf("includeUnavailable=%v collected=%d want=%d", includeUnavailable, len(collected), len(full.Items))
		}
		for i := range full.Items {
			a, b := collected[i], full.Items[i]
			if a.ID != b.ID || *a.Ranking != *b.Ranking || a.Releases != b.Releases || !slices.Equal(a.Providers, b.Providers) || a.TorrentsPerEpisode != b.TorrentsPerEpisode || a.TorrentsPerSeason != b.TorrentsPerSeason {
				t.Fatalf("includeUnavailable=%v pos=%d mismatch: page=%+v full=%+v", includeUnavailable, i, a, b)
			}
		}
	}
}
