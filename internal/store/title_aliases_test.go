package store

import (
	"slices"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestPlainTitleIsStoredAsAnAlias(t *testing.T) {
	ctx, db := sharingDatabase(t)
	work := model.AIOWork{Type: "movie", TMDB: "101", Titles: []string{"Biały Żółw"}, Years: []int{2021}}
	for range 2 {
		if err := db.Metadata.Videos.SaveAIOWork(ctx, work, []string{model.NormalizeTitle("Biały Żółw")}); err != nil {
			t.Fatal(err)
		}
	}
	// The two spellings share too few letters for the fuzzy search.
	for _, title := range []string{"bialy zolw", "biały zołw"} {
		works, _, err := db.AIOCandidates(ctx, title, "", "", "")
		if err != nil || len(works) != 1 || works[0].Revision != 1 {
			t.Fatal(title, works, err)
		}
	}
}

func TestTitlesMigrationAddsAliasesAndQueuesDoubtfulMatches(t *testing.T) {
	ctx, db := releasedDatabase(t, 112)
	if err := db.migrateThrough(ctx, 136); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `
INSERT INTO aiosources.aio_works(id,media_type,tmdb_id,openlibrary_id,years) OVERRIDING SYSTEM VALUE VALUES
 (1,'movie','101','','{2021}'),(2,'tv','102','','{2021}'),(3,'book',NULL,'OL3W','{2021}');
INSERT INTO aiosources.aio_titles(work_id,title,normalized) VALUES
 (1,'Biały Żółw','biały zołw'),(1,'BIAŁY ŻÓŁW!','biały zołw'),(1,'Cœur','cœur'),(1,'Coeur','coeur'),(2,'Þing','þing'),(2,'Élan','elan');
INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
 ('alpha','film','{"title":"Example Film 2021 1080p"}'),
 ('alpha','film-note','{"title":"Example Film 1080p (Uncut)"}'),
 ('alpha','film-year','{"title":"Example Film (2021)"}'),
 ('alpha','series','{"title":"Example Show S02 1080p"}'),
 ('alpha','series-year','{"title":"Example Show 2004 S02 1080p"}'),
 ('alpha','book','{"title":"Example Book EPUB","categories":["7020"]}'),
 ('alpha','album','{"title":"Example Book MP3 CBR","categories":["3010"]}'),
 ('alpha','reviewed','{"title":"Example Unknown"}'),
 ('alpha','unmatched','{"title":"Example Unknown"}');
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
SELECT provider_id,source_id,fields_fingerprint,
 CASE WHEN source_id LIKE 'film%' THEN 1 WHEN source_id LIKE 'series%' THEN 2 WHEN source_id IN ('book','album') THEN 3 END,1,
 CASE WHEN source_id IN ('reviewed','unmatched') THEN 'unmatched' ELSE 'matched' END,'fixture' FROM aiosources.torrents;
INSERT INTO aiosources.aio_match_reviews(provider_id,source_id,fingerprint,evidence_fingerprint,media_type,tmdb_id,active) VALUES('alpha','reviewed','fixture','fixture','movie','101',true);
DELETE FROM aiosources.aio_match_queue;`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var titles, queued []string
	if err := db.pool.QueryRow(ctx, `SELECT ARRAY(SELECT work_id||':'||title||':'||normalized FROM aiosources.aio_titles WHERE title !~ '[łŁœÞÉ]' ORDER BY 1),
 ARRAY(SELECT source_id FROM aiosources.aio_match_queue ORDER BY 1)`).Scan(&titles, &queued); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(titles, []string{"1:BIALY ŻÓLW!:bialy zolw", "1:Coeur:coeur", "2:Thing:thing"}) {
		t.Fatal("unexpected aliases", titles)
	}
	if !slices.Equal(queued, []string{"album", "film-note", "series-year", "unmatched"}) {
		t.Fatal("unexpected queue", queued)
	}
}
