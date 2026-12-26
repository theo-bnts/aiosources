package store

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestDirectCatalogSearchDoesNotRequireMatchesAndFiltersBeforePagination(t *testing.T) {
	ctx, db := sharingDatabase(t)
	for _, row := range []struct {
		provider, id, hash string
		size               int
	}{
		{"private", "cached", strings.Repeat("a", 40), 100},
		{"private", "unknown", strings.Repeat("b", 40), 300},
		{"public", "unknown", strings.Repeat("c", 40), 200},
	} {
		publishSharingRow(t, ctx, db, row.provider, row.id, `{"title":"Example.Chronicle.EPUB","info_hash":"`+row.hash+`","size":`+strconv.Itoa(row.size)+`,"private_note":"never-return-this"}`, nil)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_shared_availability(service,hash,cached,checked_at,files) VALUES('torbox',$1,true,now(),'[{"path":"Example.epub","size":100}]')`, strings.Repeat("a", 40)); err != nil {
		t.Fatal(err)
	}
	policy := CatalogTorrentPolicy{CacheAfter: time.Now().Add(-time.Hour), Services: []string{"torbox"}}
	for _, q := range []string{"Example Chronicle", "Example.Chronicle"} {
		page, err := db.Catalog.CatalogTorrentRecords(ctx, model.ListOptions{Query: q}, nil, policy)
		if err != nil || page.Total != 3 || len(page.Items) != 3 || page.Items[0].Size != 300 {
			t.Fatalf("direct search %s: %+v %v", q, page, err)
		}
	}
	policy.Public = true
	page, err := db.Catalog.CatalogTorrentRecords(ctx, model.ListOptions{Query: "Example"}, nil, policy)
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].SourceID != "cached" {
		t.Fatalf("private unknown torrent/count leaked: %+v %v", page, err)
	}
	policy.UncachedSources = []string{"public"}
	for _, offset := range []int{0, 1, 2} {
		page, err = db.Catalog.CatalogTorrentRecords(ctx, model.ListOptions{Query: "Example", Limit: 1, Offset: offset}, []model.ResultSort{{Field: "cached", Direction: "desc"}}, policy)
		if err != nil || page.Total != 2 || len(page.Items) != func() int {
			if offset < 2 {
				return 1
			}
			return 0
		}() {
			t.Fatalf("visibility/pagination: %+v %v", page, err)
		}
		if offset == 0 && page.Items[0].SourceID != "cached" {
			t.Fatal("cache priority ignored")
		}
	}
	policy.CachedOnly = true
	page, err = db.Catalog.CatalogTorrentRecords(ctx, model.ListOptions{Query: "Example"}, nil, policy)
	if err != nil || page.Total != 1 {
		t.Fatalf("cached-only: %+v %v", page, err)
	}
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.aio_shared_availability SET checked_at=now()-interval '2 hours'`); err != nil {
		t.Fatal(err)
	}
	page, err = db.Catalog.CatalogTorrentRecords(ctx, model.ListOptions{Query: "Example"}, nil, policy)
	if err != nil || page.Total != 0 {
		t.Fatal("expired cache disclosed", err)
	}
	policy.CachedOnly = false
	policy.UncachedSources = nil
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.aio_shared_availability SET checked_at=now(),files='[{"path":"folder/readme.txt","size":12}]'`); err != nil {
		t.Fatal(err)
	}
	page, err = db.Catalog.CatalogTorrentRecords(ctx, model.ListOptions{Query: "Example"}, nil, policy)
	if err != nil || page.Total != 0 {
		t.Fatal("unusable private cached file leaked a count", page.Total, err)
	}
}

func TestDirectCatalogSearchFiltersBySavedType(t *testing.T) {
	ctx, db := sharingDatabase(t)
	for _, id := range []string{"movie", "game", "ebook", "audiobook", "book", "untyped", "changed", "waiting"} {
		publishSharingRow(t, ctx, db, "source", id, `{"title":"Example.Typed.`+id+`","size":100}`, nil)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,status,reason,media_hint,book_kind)
SELECT t.provider_id,t.source_id,t.fields_fingerprint,'unmatched','test',v.hint,v.kind FROM aiosources.torrents t
JOIN (VALUES('movie','movie',''),('game','game',''),('ebook','book','ebook'),('audiobook','book','audiobook'),('book','book',''),('untyped','',''),('changed','game','')) v(id,hint,kind) ON v.id=t.source_id`); err != nil {
		t.Fatal(err)
	}
	publishSharingRow(t, ctx, db, "source", "changed", `{"title":"Example.Typed.changed.again","size":100}`, nil)
	policy := CatalogTorrentPolicy{CacheAfter: time.Now().Add(-time.Hour)}
	opts := model.ListOptions{Query: "Example Typed"}
	for selection, want := range map[string][]string{
		"":                     {"audiobook", "book", "changed", "ebook", "game", "movie", "untyped", "waiting"},
		"movie":                {"movie"},
		"tv":                   {},
		"ebook":                {"ebook"},
		"ebook,audiobook,book": {"audiobook", "book", "ebook"},
		"other":                {"changed", "untyped", "waiting"},
		"game,other":           {"changed", "game", "untyped", "waiting"},
	} {
		policy.Type = selection
		page, err := db.Catalog.CatalogTorrentRecords(ctx, opts, nil, policy)
		if err != nil {
			t.Fatal(err)
		}
		candidates, total, complete, err := db.Catalog.CatalogTorrentSeederCandidates(ctx, opts, policy, 100)
		if err != nil || !complete {
			t.Fatal(complete, err)
		}
		for name, rows := range map[string][]CatalogRecord{"page": page.Items, "candidates": candidates} {
			ids := []string{}
			for _, row := range rows {
				ids = append(ids, row.SourceID)
			}
			if !slices.Equal(ids, want) || page.Total != int64(len(want)) || total != page.Total {
				t.Fatalf("%s of type %q: %v, totals %d and %d", name, selection, ids, page.Total, total)
			}
		}
	}
	for _, selection := range []string{"unknown", "movie,", "' OR true"} {
		policy.Type = selection
		if _, err := db.Catalog.CatalogTorrentRecords(ctx, opts, nil, policy); !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("type %q was accepted: %v", selection, err)
		}
	}
}

func TestDirectCatalogSeederSQLSortingAndScopeIsolation(t *testing.T) {
	ctx, db := sharingDatabase(t)
	hashPubLow := strings.Repeat("1", 40)
	hashPubHigh := strings.Repeat("2", 40)
	hashPrivTop := strings.Repeat("3", 40)
	for _, row := range []struct {
		provider, id, hash string
	}{
		{"pub", "low", hashPubLow},
		{"pub", "high", hashPubHigh},
		{"priv", "top", hashPrivTop},
	} {
		publishSharingRow(t, ctx, db, row.provider, row.id, `{"title":"Seeder.Direct.Sample","info_hash":"`+row.hash+`","size":100}`, nil)
	}
	gen, err := db.Availability.AIOCacheGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	twenty := 20
	ninety := 90
	pubScope := "source:pub:" + strings.Repeat("b", 64)
	privScope := "source:priv:" + strings.Repeat("a", 64)
	if err := db.Availability.SaveTrackerSeedersBatch(ctx, []model.TrackerSeeder{
		{Generation: gen, Scope: pubScope, Hash: hashPubLow, Seeders: &zero, CheckedAt: time.Now()},
		{Generation: gen, Scope: pubScope, Hash: hashPubHigh, Seeders: &twenty, CheckedAt: time.Now()},
		{Generation: gen, Scope: privScope, Hash: hashPrivTop, Seeders: &ninety, CheckedAt: time.Now()},
	}); err != nil {
		t.Fatal(err)
	}
	// Reject raw URL scopes at the store boundary.
	if err := db.Availability.SaveTrackerSeedersBatch(ctx, []model.TrackerSeeder{
		{Generation: gen, Scope: "https://tracker.example/passkey/announce", Hash: hashPrivTop, Seeders: &ninety, CheckedAt: time.Now()},
	}); err == nil {
		t.Fatal("store accepted raw URL as tracker seeder scope")
	}

	// Authorized admin scope sees priv(90) > pub(20) > pub(0).
	adminPolicy := CatalogTorrentPolicy{
		CacheAfter:   time.Now().Add(-time.Hour),
		SeederAfter:  time.Now().Add(-10 * time.Minute),
		SeederScopes: map[string]string{"pub": pubScope, "priv": privScope},
	}
	adminPage, err := db.Catalog.CatalogTorrentRecords(ctx, model.ListOptions{Query: "Seeder Direct"}, []model.ResultSort{{Field: "seeders", Direction: "desc"}}, adminPolicy)
	if err != nil || len(adminPage.Items) != 3 {
		t.Fatalf("admin seeder sort failed: %+v %v", adminPage, err)
	}
	if adminPage.Items[0].SourceID != "top" || adminPage.Items[1].SourceID != "high" || adminPage.Items[2].SourceID != "low" {
		t.Fatalf("unexpected admin SQL seeder order: %+v", adminPage.Items)
	}

	// Unauthorized scope (only pub included) must treat priv as NULL (NULLS LAST) in both directions.
	limitedPolicy := CatalogTorrentPolicy{
		CacheAfter:   time.Now().Add(-time.Hour),
		SeederAfter:  time.Now().Add(-10 * time.Minute),
		SeederScopes: map[string]string{"pub": pubScope},
	}
	for _, dir := range []string{"desc", "asc"} {
		page, err := db.Catalog.CatalogTorrentRecords(ctx, model.ListOptions{Query: "Seeder Direct"}, []model.ResultSort{{Field: "seeders", Direction: dir}}, limitedPolicy)
		if err != nil || len(page.Items) != 3 {
			t.Fatalf("limited %s failed: %+v %v", dir, page, err)
		}
		if page.Items[2].SourceID != "top" {
			t.Fatalf("unauthorized private seeder row leaked into %s order: %+v", dir, page.Items)
		}
	}

	// Candidate loader returns all rows within cap and bails out cleanly above cap.
	candidates, total, complete, err := db.Catalog.CatalogTorrentSeederCandidates(ctx, model.ListOptions{Query: "Seeder Direct"}, adminPolicy, 10)
	if err != nil || !complete || total != 3 || len(candidates) != 3 {
		t.Fatalf("candidates within cap: len=%d total=%d complete=%v err=%v", len(candidates), total, complete, err)
	}
	candidates, total, complete, err = db.Catalog.CatalogTorrentSeederCandidates(ctx, model.ListOptions{Query: "Seeder Direct"}, adminPolicy, 2)
	if err != nil || complete || total != 3 || len(candidates) != 0 {
		t.Fatalf("candidates above cap: len=%d total=%d complete=%v err=%v", len(candidates), total, complete, err)
	}
}
