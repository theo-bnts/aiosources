package store

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestTorznabCapCountsVisibleRowsBeforePagination(t *testing.T) {
	ctx, db := sharingDatabase(t)
	for i, provider := range []string{"private", "public", "public", "public"} {
		publishSharingRow(t, ctx, db, provider, fmt.Sprint(i), fmt.Sprintf(
			`{"title":"Example.%d","info_hash":"%040x","size":%d}`, i, i+1, i+1), nil)
	}
	policy := TorznabVisibility{Public: true, UncachedSources: []string{"public"}, CacheAfter: time.Now().Add(-time.Hour)}
	for _, tc := range []struct {
		cap, offset int
		total       int64
		want        string
	}{
		{2, 0, 2, "Example.1"},
		{2, 1, 2, "Example.2"},
		{2, 2, 2, ""},
		{10, 2, 3, "Example.3"},
		{0, 2, 3, "Example.3"},
	} {
		q := model.TorznabQuery{
			Mode: "search", Limit: 1, Offset: tc.offset,
			SearchFilters: model.SearchFilters{Query: "Example"},
			ResultPreferences: model.ResultPreferences{
				MaxResults: tc.cap, Sorting: []model.ResultSort{{Field: "size", Direction: "asc"}},
			},
		}
		got, err := db.PublicTorznabCatalog(ctx, q, nil, nil, policy, nil)
		if err != nil || got.Total != tc.total || (tc.want == "" && len(got.Items) != 0) ||
			(tc.want != "" && (len(got.Items) != 1 || got.Items[0].Title != tc.want)) {
			t.Fatalf("cap %d offset %d: %+v %v", tc.cap, tc.offset, got, err)
		}
	}
	// Episodes are matched row by row: reading stops with the last visible one.
	season, matched := 1, 0
	q := model.TorznabQuery{
		Mode: "search", Limit: 1, Offset: 1, Season: &season,
		SearchFilters: model.SearchFilters{Query: "Example"},
		ResultPreferences: model.ResultPreferences{
			MaxResults: 2, Sorting: []model.ResultSort{{Field: "size", Direction: "asc"}},
		},
	}
	got, err := db.PublicTorznabCatalog(ctx, q, nil, nil, policy, func(model.AIORecord) bool {
		matched++
		return true
	})
	if err != nil || got.Total != 2 || len(got.Items) != 1 || got.Items[0].Title != "Example.2" || matched != 2 {
		t.Fatalf("capped episode search matched %d rows: %+v %v", matched, got, err)
	}
}

func TestTorznabSavedSortingCapAndIndependentTimeouts(t *testing.T) {
	ctx, db := sharingDatabase(t)
	for i, provider := range []string{"alpha", "beta", "gamma"} {
		publishSharingRow(t, ctx, db, provider, "one", fmt.Sprintf(`{"title":"Example.%d","info_hash":"%s","size":%d}`, i, strings.Repeat(string(rune('a'+i)), 40), (i+1)*100), nil)
	}
	for _, tc := range []struct {
		rules []model.ResultSort
		first string
	}{{[]model.ResultSort{{Field: "size", Direction: "asc"}}, "alpha"}, {[]model.ResultSort{{Field: "size", Direction: "desc"}}, "gamma"}, {[]model.ResultSort{{Field: "source", Direction: "asc"}}, "gamma"}, {[]model.ResultSort{{Field: "name", Direction: "desc"}}, "gamma"}, {[]model.ResultSort{{Field: "cached", Direction: "desc"}, {Field: "size", Direction: "asc"}}, "alpha"}} {
		prefs := model.TorznabPreferences{ResultPreferences: model.ResultPreferences{Sorting: tc.rules, MaxResults: 2, ResponseSeconds: 240}}
		grant, err := db.Sharing.CreateShare(ctx, model.ShareInput{Format: "torznab", Name: "Sorted access", Enabled: true, Scope: "all", Fields: CatalogFields(), TorznabPreferences: &prefs})
		if err != nil {
			t.Fatal(err)
		}
		for _, offset := range []int{0, 1, 2, 100} {
			request, err := db.BeginTorznabRequest(ctx, grant.Share.ID, grant.Password)
			if err != nil {
				t.Fatal(err)
			}
			instanceBudget, _ := db.Runtime.ConnectionTimeout(ctx, "torznab")
			expected := min(instanceBudget, 240*time.Second)
			if left := time.Until(request.Deadline()); left < expected-5*time.Second || left > expected {
				t.Fatal("connection timeout escaped the instance ceiling", left, instanceBudget)
			}
			result, err := request.Torznab(ctx, model.TorznabQuery{Mode: "search", Limit: 1, Offset: offset, SourceNames: map[string]string{"alpha": "Zulu", "beta": "Bravo", "gamma": "Alpha"}}, nil)
			_ = request.Close()
			if err != nil || result.Total != 2 {
				t.Fatal(result, err)
			}
			if offset == 0 && (len(result.Items) != 1 || result.Items[0].Provider != tc.first) {
				t.Fatal(tc, result)
			}
			if offset >= 2 && len(result.Items) != 0 {
				t.Fatal("later page escaped the configured cap", result)
			}
		}
	}
}
