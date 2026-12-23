package store

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestCatalogBookScopePreservesEditionAuthorAndRedirectCandidates(t *testing.T) {
	ctx, db := sharingDatabase(t)
	_, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,openlibrary_id,book_normalized,book_data,years)
SELECT 'book','OL'||n||'W','example orchard',jsonb_build_object('author_keys',ARRAY['OL400A','OL403A']),ARRAY[2024] FROM generate_series(100,112) n;
INSERT INTO aiosources.ol_redirects(source,target)
SELECT 'OL'||n||'W','OL'||(n+1)||'W' FROM generate_series(100,108) n;
INSERT INTO aiosources.ol_redirects(source,target) VALUES('OL110W','OL111W'),('OL111W','OL110W'),('OL400A','OL401A'),('OL401A','OL402A'),('OL402A','OL401A');
INSERT INTO aiosources.ol_authors(id,name,normalized) VALUES('OL400A','Old Author','old author'),('OL401A','Morgan Vale','morgan vale'),('OL402A','Other Author','other author'),('OL403A','Second Writer','second writer');
INSERT INTO aiosources.ol_editions(id,work_keys,title,normalized,isbn) VALUES
('OL200M',ARRAY['OL100W'],'The Amber Orchard','the amber orchard',ARRAY['9780000000422']),
('OL201M',ARRAY['OL104W','OL106W','OL104W'],'The Silver Field','the silver field','{}'),
('OL202M',ARRAY['OL110W'],'Example cycle edition','example cycle edition','{}'),
('OL203M',ARRAY['OL112W','OL999W'],'Unpublished book','unpublished book','{}');`)
	if err != nil {
		t.Fatal(err)
	}
	for n := 100; n < 112; n++ {
		publishSharingRow(t, ctx, db, "example", strconv.Itoa(n), `{"title":"Example Orchard EPUB"}`, nil)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture' FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.openlibrary_id='OL'||t.source_id||'W';DELETE FROM aiosources.aio_match_queue;`); err != nil {
		t.Fatal(err)
	}
	filters := model.CatalogSearchFilters{Type: "book"}
	search := func(query string, limit, offset int) model.List[model.CatalogTitle] {
		t.Helper()
		page, err := db.Catalog.CatalogTitles(ctx, model.ListOptions{Query: query, Limit: limit, Offset: offset}, strings.ToLower(query), filters)
		if err != nil {
			t.Fatalf("search %q: %v", query, err)
		}
		return page
	}
	// Thousands of unrelated editions change the search strategy of these words,
	// but must not change the ranking, aliases, visibility or later pages.
	queries := []string{"example", "amber", "silver field", "old author", "morgan vale", "other author", "orchard writer", "writer silver field", "cycle", "OL200M", "OL104W", "9780000000422", "or", "ex writer", "unpublished"}
	before := make(map[string]model.List[model.CatalogTitle], len(queries))
	for _, query := range queries {
		before[query] = search(query, 50, 0)
		if found := len(before[query].Items) > 0; found != (query != "unpublished") {
			t.Fatalf("search %q found %d books", query, len(before[query].Items))
		}
	}
	page := search("amber", 2, 2)
	if len(page.Items) != 2 {
		t.Fatalf("initial edition page: %+v", page)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.ol_editions(id,work_keys,title,normalized,isbn)
 SELECT 'OL'||n||'M',ARRAY['OL999W'],'Other edition','example amber silver field old author morgan vale other orchard writer cycle unpublished','{}' FROM generate_series(1000,6000) n`); err != nil {
		t.Fatal(err)
	}
	for _, query := range queries {
		if after := search(query, 50, 0); !reflect.DeepEqual(before[query], after) {
			t.Fatalf("broad edition search changed %q: %+v, want %+v", query, after, before[query])
		}
	}
	if after := search("amber", 2, 2); !reflect.DeepEqual(page, after) {
		t.Fatalf("broad edition search changed page: %+v, want %+v", after, page)
	}
}
