package model

import "testing"

func TestResultPreferenceBoundsAndDistinctPriorities(t *testing.T) {
	for _, p := range []ResultPreferences{
		{}, {Sorting: []ResultSort{{"cached", "desc"}, {"language", "desc"}, {"size", "asc"}}, MaxResults: 80, ResponseSeconds: 60},
	} {
		if !p.Valid(true) {
			t.Fatalf("rejected valid preferences: %+v", p)
		}
	}
	for _, p := range []ResultPreferences{
		{MaxResults: -1}, {MaxResults: 10001}, {ResponseSeconds: 601},
		{Sorting: []ResultSort{{"cached", "desc"}, {"cached", "asc"}}},
		{Sorting: []ResultSort{{"age", "asc"}, {"published", "desc"}}},
		{Sorting: []ResultSort{{"size", "DESC"}}}, {Sorting: []ResultSort{{"size; DROP TABLE torrents", "asc"}}},
		{Sorting: []ResultSort{{"cached", "desc"}, {"size", "asc"}, {"name", "asc"}, {"age", "asc"}}},
	} {
		if p.Valid(true) {
			t.Fatalf("accepted invalid preferences: %+v", p)
		}
	}
	if (ResultPreferences{Sorting: []ResultSort{{"language", "desc"}}}).Valid(false) {
		t.Fatal("Torznab accepted unsupported language ordering")
	}
	seederSort := ResultPreferences{Sorting: []ResultSort{{"seeders", "desc"}, {"size", "desc"}}}
	if !seederSort.ValidForCatalog(true) || !seederSort.ValidForCatalog(false) {
		t.Fatal("catalog preferences rejected valid seeders ordering")
	}
	if seederSort.Valid(true) || seederSort.Valid(false) {
		t.Fatal("non-catalog preferences accepted unsupported seeders ordering")
	}
	if !ValidCatalogPreferences(StreamPreferences{ResultPreferences: seederSort}) {
		t.Fatal("ValidCatalogPreferences rejected seeders ordering")
	}
	if ValidStreamPreferences(StreamPreferences{ResultPreferences: seederSort}) {
		t.Fatal("Stremio stream preferences accepted unsupported seeders ordering")
	}
	if (TorznabPreferences{ResultPreferences: seederSort}).Valid() {
		t.Fatal("Torznab preferences accepted unsupported seeders ordering")
	}
	if ValidStreamPreferences(StreamPreferences{ResultPreferences: ResultPreferences{ResponseSeconds: 61}}) {
		t.Fatal("stream availability wait escaped its bound")
	}
	for extra, valid := range map[int]bool{-1: false, 0: true, MaxExtraChecks: true, MaxExtraChecks + 1: false} {
		if ValidStreamPreferences(StreamPreferences{ExtraChecks: &extra}) != valid {
			t.Fatal("unexpected bound for extra checks", extra)
		}
	}
	for target, valid := range map[int]bool{-1: false, 10000: true, 10001: false} {
		if ValidStreamPreferences(StreamPreferences{MaxCached: target}) != valid {
			t.Fatal("unexpected bound for the cached results target", target)
		}
	}
	if q := (TorznabQuery{CachedOnly: true}).WithPreferences(TorznabPreferences{ResultPreferences: ResultPreferences{MaxResults: 80}}); q.MaxResults != 80 {
		t.Fatal("Torznab cached-only ignored the result limit", q)
	}
}
