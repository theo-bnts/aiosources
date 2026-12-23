package store

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/catalog"
)

func TestRawFragmentSearchUsesIndex(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	run, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: "bulk", Config: model.Provider{ID: "bulk"}, Mode: model.ModePreview})
	if err != nil {
		t.Fatal(err)
	}
	var pageID int64
	if err := db.pool.QueryRow(ctx, `INSERT INTO aiosources.pages(run_id,provider_id,page_index,content_type) VALUES($1,'bulk',0,'application/json') RETURNING id`, run.ID).Scan(&pageID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.raw_records(run_id,provider_id,source_id,page_id,page_index,content_type,fields)
SELECT $1,'bulk',n::text,$2,0,'application/json',jsonb_build_object('title','Ordinary.Release.'||n,'size',9007199254740993) FROM generate_series(1,20000) n`, run.ID, pageID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.raw_records(run_id,provider_id,source_id,page_id,page_index,content_type,fields)
VALUES($1,'bulk','marker',$2,0,'application/json','{"title":"Rare.Astronomical.%_Sample","size":9007199254740993}'),
($1,'other','different-identity',$2,0,'application/json','{"title":"Other.Astronomical.Sample","size":9007199254740993}')`, run.ID, pageID); err != nil {
		t.Fatal(err)
	}
	// Match the completed-upgrade index (and normal vacuum maintenance),
	// rather than measuring an unflushed bulk-load pending list.
	if _, err := db.pool.Exec(ctx, "SELECT pg_catalog.gin_clean_pending_list('aiosources.raw_records_fragments'); ANALYZE aiosources.raw_records"); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		query, provider string
		count           int64
	}{
		{"RONOMIC", "", 2}, {"%_", "", 1}, {"different-identity", "other", 1},
		{"size", "other", 1}, {"marker", "other", 0}, {"fields", "", 0},
	} {
		list, err := db.Catalog.ListRaw(ctx, model.ListOptions{Query: test.query, ProviderID: test.provider, Limit: 1})
		if err != nil || list.Total != test.count || list.Counts.Accepted != test.count {
			t.Fatalf("literal query %q returned incorrect counts: %+v error=%v", test.query, list, err)
		}
		if test.count > 0 && (len(list.Items) != 1 || list.Items[0].Fields["size"] != json.Number("9007199254740993")) {
			t.Fatal("indexed search lost exact canonical fields or page order")
		}
	}
	selection, args := catalog.RawSelection(model.ListOptions{Query: "ronomic"})
	var plan string
	if err := db.pool.QueryRow(ctx, "EXPLAIN (ANALYZE,FORMAT JSON) SELECT count(*) FROM ("+selection+") AS selected", args...).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, `"Index Name": "raw_records_fragments"`) {
		t.Fatalf("selective search still scanned all fields: %s", plan)
	}
}
