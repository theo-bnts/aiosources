package model

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCatalogCacheObservationsExcludeAccountDataAndUnsafeFiles(t *testing.T) {
	for _, test := range []struct {
		name  string
		alter func(*CatalogCacheObservation)
	}{
		{"account library", func(a *CatalogCacheObservation) { a.Service = "realdebrid" }},
		{"private account provider", func(a *CatalogCacheObservation) { a.Service = "deepbrid" }},
		{"provider identifier", func(a *CatalogCacheObservation) { a.Files[0].ID = 1 }},
		{"private link", func(a *CatalogCacheObservation) { a.Files[0].Link = "https://private.example/" }},
		{"url path", func(a *CatalogCacheObservation) { a.Files[0].Path = "https://private.example/file" }},
		{"traversal", func(a *CatalogCacheObservation) { a.Files[0].Path = "../file.mkv" }},
		{"future", func(a *CatalogCacheObservation) { a.CheckedAt = time.Now().Add(time.Hour) }},
		{"no file proof", func(a *CatalogCacheObservation) { a.Files = nil }},
		{"duplicate files", func(a *CatalogCacheObservation) { a.Files = append(a.Files, a.Files[0]) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := CatalogCacheObservation{Service: "torbox", Hash: strings.Repeat("a", 40), CheckedAt: time.Now(), Files: []AIOFile{{Path: "Folder/file.mkv", Size: 1}}}
			if !a.Valid(time.Now()) {
				t.Fatal("valid proof rejected")
			}
			test.alter(&a)
			if a.Valid(time.Now()) {
				t.Fatal("unsafe or incomplete proof accepted")
			}
		})
	}
}

func TestCatalogMetadataValidationAndPermissionIntersection(t *testing.T) {
	now := time.Now()
	m := CatalogWork(AIOWork{Type: "tv", TMDB: "101", IMDb: "tt0000101", Titles: []string{"Example Series"}, DisplayTitle: "Example Series", SeasonYears: map[int]int{1: 2020}, EpisodeYears: map[string]int{"1:1": 2020}}, now)
	if !m.Valid(now) {
		t.Fatal("valid series metadata rejected")
	}
	m.EpisodeYears["01:2"] = 2020
	if m.Valid(now) {
		t.Fatal("ambiguous season numbering accepted")
	}
	for _, text := range []string{"metadata,metadata", "no_torrents,no_torrents", "unknown", "metadata,,availability"} {
		if _, ok := ParseCatalogEntities(text); ok {
			t.Fatalf("ambiguous permissions accepted: %q", text)
		}
	}
	requested, ok := ParseCatalogEntities("metadata,availability")
	if !ok {
		t.Fatal("valid permissions rejected")
	}
	allowed := requested.Intersect(CatalogEntities{Metadata: true})
	if !allowed.Metadata || allowed.Availability {
		t.Fatal("recipient widened share permissions")
	}
}

func TestCatalogEntitiesModularValidationNormalizationAndServices(t *testing.T) {
	if !(CatalogEntities{}).IncludesTorrents() || !(CatalogEntities{}).Empty() || !(CatalogEntities{}).Valid() {
		t.Fatal("empty CatalogEntities must preserve default torrents-only behavior")
	}
	if (CatalogEntities{Torrents: CatalogTorrentsPtr(false)}).Valid() {
		t.Fatal("no-module selection must be rejected")
	}
	if (CatalogEntities{Torrents: CatalogTorrentsPtr(false), Availability: true, Languages: true}).Valid() {
		t.Fatal("torrent details without torrents must be rejected")
	}
	if (CatalogEntities{AvailabilityServices: []string{"torbox"}}).Valid() {
		t.Fatal("availability services without availability must be rejected")
	}
	for _, invalid := range [][]string{{"realdebrid"}, {"torbox", "torbox"}} {
		if (CatalogEntities{Availability: true, AvailabilityServices: invalid}).Valid() {
			t.Fatalf("invalid availability services accepted: %v", invalid)
		}
	}
	cacheOnly := CatalogEntities{
		Torrents:             CatalogTorrentsPtr(false),
		Availability:         true,
		AvailabilityServices: []string{"torbox", "alldebrid"},
	}
	if !cacheOnly.Valid() || !cacheOnly.UsesV4() || cacheOnly.IncludesTorrents() || cacheOnly.Empty() {
		t.Fatalf("unexpected cache-only properties: %+v", cacheOnly)
	}
	normalized := cacheOnly.Normalize()
	if !slices.Equal(normalized.AvailabilityServices, []string{"alldebrid", "torbox"}) {
		t.Fatalf("services not normalized canonically: %v", normalized.AvailabilityServices)
	}
	if !cacheOnly.Equal(normalized) || normalized.Header() != "no_torrents,availability" || normalized.AvailabilityServicesHeader() != "alldebrid,torbox" {
		t.Fatalf("unexpected v4 headers: %q %q", normalized.Header(), normalized.AvailabilityServicesHeader())
	}
	if (CatalogEntities{Torrents: CatalogTorrentsPtr(true)}).Normalize().Torrents != nil {
		t.Fatal("explicit torrents:true should normalize to nil")
	}
	parsedEntities, ok := ParseCatalogEntities(normalized.Header())
	if !ok || parsedEntities.IncludesTorrents() || !parsedEntities.Availability {
		t.Fatalf("failed to parse v4 entities header: %+v %v", parsedEntities, ok)
	}
	parsedServices, ok := ParseCatalogAvailabilityServices("torbox, alldebrid")
	if !ok || !slices.Equal(parsedServices, []string{"alldebrid", "torbox"}) {
		t.Fatalf("failed to parse availability services header: %v %v", parsedServices, ok)
	}
	for _, bad := range []string{"torbox,torbox", "realdebrid", "torbox,,alldebrid", strings.Repeat("a", 129)} {
		if _, ok := ParseCatalogAvailabilityServices(bad); ok {
			t.Fatalf("accepted invalid availability services header: %q", bad)
		}
	}
	// Disjoint service intersection must disable availability instead of widening.
	disjoint := (CatalogEntities{Availability: true, AvailabilityServices: []string{"torbox"}}).Intersect(
		CatalogEntities{Availability: true, AvailabilityServices: []string{"alldebrid"}},
	)
	if disjoint.Availability || len(disjoint.AvailabilityServices) != 0 {
		t.Fatalf("disjoint services widened availability: %+v", disjoint)
	}
	// Partial service intersection narrows accurately.
	partial := cacheOnly.Intersect(CatalogEntities{Availability: true, AvailabilityServices: []string{"torbox", "premiumize"}})
	if !partial.Availability || !slices.Equal(partial.AvailabilityServices, []string{"torbox"}) {
		t.Fatalf("unexpected partial intersection: %+v", partial)
	}
	// Supplement validation rejects disallowed debrid services.
	obs := CatalogCacheObservation{Service: "alldebrid", Hash: strings.Repeat("b", 40), CheckedAt: time.Now(), Files: []AIOFile{{Path: "movie.mkv", Size: 1}}}
	if (CatalogSupplement{Availability: []CatalogCacheObservation{obs}}).Valid(partial, CatalogProtocol, time.Now()) {
		t.Fatal("supplement accepted disallowed debrid service")
	}
	if !(CatalogSupplement{Availability: []CatalogCacheObservation{obs}}).Valid(cacheOnly, CatalogProtocol, time.Now()) {
		t.Fatal("supplement rejected allowed debrid service")
	}
}

func TestCatalogWorkKeepsSeriesWithUnsupportedSeasons(t *testing.T) {
	work := AIOWork{Type: "tv", TMDB: "101", Titles: []string{"Example Series"}, DisplayTitle: "Example Series",
		SeasonYears:  map[int]int{1: 2001, 2003: 2003},
		EpisodeYears: map[string]int{"1:0": 2001, "1:1": 2001, "1:10001": 2001, "2003:1": 2003}}
	shared := CatalogWork(work, time.Now())
	if !shared.Valid(time.Now()) {
		t.Fatal("unsupported seasons still withhold the whole series")
	}
	if !maps.Equal(shared.SeasonYears, map[int]int{1: 2001}) || !maps.Equal(shared.EpisodeYears, map[string]int{"1:1": 2001}) {
		t.Fatalf("wrong seasons shared: %v %v", shared.SeasonYears, shared.EpisodeYears)
	}
	if len(work.SeasonYears) != 2 || len(work.EpisodeYears) != 4 {
		t.Fatal("the local series was modified")
	}
}
