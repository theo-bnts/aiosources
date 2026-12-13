package store

import (
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestCorrespondenceSearchPagesOnlyOnceAndPreservesTotals(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `
 INSERT INTO aiosources.aio_release_groups(scope,scope_key,match_rule,match_key,confidence,canonical_title,member_count,provider_count)
 SELECT 'hash',n::text,'exact_info_hash',n::text,'exact','Common '||n,2,2 FROM generate_series(1,3) n;
 INSERT INTO aiosources.aio_works(media_type,tmdb_id,display_title,localized_titles,years)
 VALUES ('movie','1234','Shared movie','{"fr":"Titre français"}',ARRAY[2024]);
 UPDATE aiosources.aio_release_groups SET work_id=(SELECT id FROM aiosources.aio_works) WHERE scope_key IN ('2','3');
 INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES ('source','one','{"title":"Separate title"}');
 INSERT INTO aiosources.aio_release_group_members(group_id,provider_id,source_id,fingerprint,match_rule)
 SELECT min(id),'source','one','fingerprint','exact_info_hash' FROM aiosources.aio_release_groups;`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query  string
		offset int
		total  int64
		want   string
	}{
		{"common", 0, 3, "Common 3"},
		{"common", 1, 3, "Common 2"},
		{"common", 3, 3, ""},
		{"separate", 0, 1, "Common 1"},
		{"shared movie", 0, 2, "Common 3"},
		{"titre", 1, 2, "Common 2"},
		{"tmdb:1234", 0, 2, "Common 3"},
		{"", 2, 3, "Common 1"},
	} {
		got, err := db.ListReleaseCorrespondences(ctx, model.ReleaseCorrespondenceOptions{ListOptions: model.ListOptions{Query: tc.query, Offset: tc.offset, Limit: 1}})
		if err != nil || got.Total != tc.total || (tc.want == "" && len(got.Items) != 0) || (tc.want != "" && (len(got.Items) != 1 || got.Items[0].CanonicalTitle != tc.want)) {
			t.Fatalf("search %+v: %+v, %v", tc, got, err)
		}
	}
}
