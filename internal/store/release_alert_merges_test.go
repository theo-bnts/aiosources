package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
)

// followWork adds an alert on the catalog entry whose provider key is given.
func followWork(t *testing.T, ctx context.Context, db *Store, owner, key string) {
	t.Helper()
	ownerType := model.AlertOwnerTrusted
	if owner == "" {
		ownerType = model.AlertOwnerAdmin
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.notification_channels(id,name,type) VALUES('alerts','Example channel','ntfy') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	tag, err := db.pool.Exec(ctx, `INSERT INTO aiosources.release_alerts(id,owner_type,owner_id,work_id,media_type,channel_id)
 SELECT $1||$2||'-'||id,$1,$2,id,media_type,'alerts' FROM aiosources.aio_works WHERE $3 IN (openlibrary_id,musicbrainz_id,software_key)`, ownerType, owner, key)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatal("follow", key, tag, err)
	}
}

func followedWorks(t *testing.T, ctx context.Context, db *Store) []string {
	t.Helper()
	var followed []string
	if err := db.pool.QueryRow(ctx, `SELECT ARRAY(SELECT a.owner_id||'>'||COALESCE(NULLIF(w.openlibrary_id,''),NULLIF(w.musicbrainz_id,''),w.software_key)
 FROM aiosources.release_alerts a JOIN aiosources.aio_works w ON w.id=a.work_id ORDER BY 1)`).Scan(&followed); err != nil {
		t.Fatal(err)
	}
	return followed
}

func TestReleaseAlertsFollowMergedBooks(t *testing.T) {
	ctx, db := sharingDatabase(t)
	const snapshot = "https://archive.example/fixture.gz"
	if _, err := db.Metadata.Books.BeginOpenLibrary(ctx, snapshot, "fixture"); err != nil {
		t.Fatal(err)
	}
	book := func(id string) books.Record {
		return books.Record{Work: &model.AIOWork{Type: "book", OpenLibrary: id, DisplayTitle: "The Amber Orchard", Years: []int{2001}}}
	}
	edition := books.Edition{ID: "OL300M", Works: []string{"OL300M"}, Title: "The Amber Orchard", Normalized: "the amber orchard", ISBN: []string{}, Authors: []string{}, Languages: []string{}}
	if err := db.Metadata.Books.SaveOpenLibraryBatch(ctx, snapshot, 0, 1, []books.Record{book("OL100W"), book("OL101W"), book("OL102W"), {Edition: &edition}}); err != nil {
		t.Fatal(err)
	}
	for owner, keys := range map[string][]string{"": {"OL100W"}, "both": {"OL100W", "OL102W"}, "twice": {"OL100W", "OL101W"}, "edition": {"OL300M"}} {
		for _, key := range keys {
			followWork(t, ctx, db, owner, key)
		}
	}
	edition.Works = []string{"OL102W"}
	// The first redirect points to a work that is itself merged later.
	if err := db.Metadata.Books.SaveOpenLibraryBatch(ctx, snapshot, 1, 2, []books.Record{
		{Redirect: &books.Redirect{Source: "OL100W", Target: "OL101W"}}, {Redirect: &books.Redirect{Source: "OL101W", Target: "OL102W"}}, {Edition: &edition},
	}); err != nil {
		t.Fatal(err)
	}
	if got := followedWorks(t, ctx, db); !slices.Equal(got, []string{">OL102W", "both>OL102W", "edition>OL102W", "twice>OL102W"}) {
		t.Fatalf("alerts after the merge: %q", got)
	}
}

func TestReleaseAlertsFollowMergedMusic(t *testing.T) {
	ctx, db := sharingDatabase(t)
	config, err := db.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const first, second, kept = "11111111-2222-3333-4444-555555555555", "22222222-2222-3333-4444-555555555555", "33333333-2222-3333-4444-555555555555"
	sel, now := music.SelectionFromConfig(config), time.Now().UTC()
	album := func(id int, gid string) music.ReleaseGroupRow {
		return music.ReleaseGroupRow{ID: id, GID: gid, Name: "Neon Horizon", ArtistCredit: 20, PrimaryType: 1}
	}
	batch := music.DumpTableBatch{
		Lookups:       []music.LookupRow{{Kind: "release_group_primary_type", ID: 1, Name: "Album"}, {Kind: "release_status", ID: 1, Name: "Official"}},
		Artists:       []music.ArtistRow{{ID: 10, GID: "aaaaaaaa-2222-3333-4444-555555555555", Name: "Synthetic Duo"}},
		ArtistCredits: []music.ArtistCreditRow{{ID: 20, Name: "Synthetic Duo"}},
		CreditNames:   []music.ArtistCreditNameRow{{ArtistCredit: 20, ArtistID: 10, Name: "Synthetic Duo"}},
	}
	publish := func() {
		t.Helper()
		cp, err := db.Metadata.Music.BeginMusicDump(ctx, "", sel, "")
		if err != nil {
			t.Fatal(err)
		}
		generation := cp.Generation
		batch.Releases = nil
		for _, group := range batch.ReleaseGroups {
			batch.Releases = append(batch.Releases, music.ReleaseRow{ID: group.ID, GID: "b" + group.GID[1:], ReleaseGroupID: group.ID, Name: group.Name, ArtistCredit: 20, Status: 1})
		}
		if err = db.Metadata.Music.SaveMusicDumpBatch(ctx, generation, batch); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err = db.Metadata.Music.ProjectMusicCatalog(ctx, generation, sel, nil); err != nil {
			t.Fatal(err)
		}
		if err = db.Metadata.Music.FinishMusicDump(ctx, generation, music.DumpHeader{SchemaSequence: 30, ReplicationSequence: 100, Timestamp: now}, "20261114-002230", &now, sel); err != nil {
			t.Fatal(err)
		}
	}
	batch.ReleaseGroups = []music.ReleaseGroupRow{album(30, first), album(31, second), album(32, kept)}
	publish()
	followWork(t, ctx, db, "export", first)
	followWork(t, ctx, db, "live", second)
	batch.ReleaseGroups = []music.ReleaseGroupRow{album(31, second), album(32, kept)}
	batch.Redirects = []music.RedirectRow{{Entity: "release_group", SourceGID: first, TargetID: 32}}
	publish()
	if got := followedWorks(t, ctx, db); !slices.Equal(got, []string{"export>" + kept, "live>" + second}) {
		t.Fatalf("alerts after the export: %q", got)
	}
	if err = db.Metadata.Music.StageMusicReplicationPacket(ctx, music.ReplicationPacket{
		DumpHeader: music.DumpHeader{SchemaSequence: 30, ReplicationSequence: 101, Timestamp: now},
		Changes: []music.ReplicationChange{
			{Schema: "musicbrainz", Table: "release_group_gid_redirect", Op: "i", NewData: map[string]any{"gid": second, "new_id": float64(32)}},
			{Schema: "musicbrainz", Table: "release_group", Op: "d", OldData: map[string]any{"id": float64(31), "gid": second}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Metadata.Music.ProjectMusicReplication(ctx, sel, nil); err != nil {
		t.Fatal(err)
	}
	if got := followedWorks(t, ctx, db); !slices.Equal(got, []string{"export>" + kept, "live>" + kept}) {
		t.Fatalf("alerts after the live update: %q", got)
	}
	const replacement = "44444444-2222-3333-4444-555555555555"
	if err = db.Metadata.Music.StageMusicReplicationPacket(ctx, music.ReplicationPacket{
		DumpHeader: music.DumpHeader{SchemaSequence: 30, ReplicationSequence: 102, Timestamp: now},
		Changes: []music.ReplicationChange{
			{Schema: "musicbrainz", Table: "release_group", Op: "i", NewData: map[string]any{"id": float64(33), "gid": replacement, "name": "Neon Horizon", "artist_credit": float64(20), "type": float64(1)}},
			{Schema: "musicbrainz", Table: "release", Op: "i", NewData: map[string]any{"id": float64(43), "gid": "b4444444-2222-3333-4444-555555555555", "release_group": float64(33), "name": "Neon Horizon", "artist_credit": float64(20), "status": float64(1)}},
			{Schema: "musicbrainz", Table: "release_group_gid_redirect", Op: "i", NewData: map[string]any{"gid": kept, "new_id": float64(33)}},
			{Schema: "musicbrainz", Table: "release_group", Op: "d", OldData: map[string]any{"id": float64(32), "gid": kept}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Metadata.Music.ProjectMusicReplication(ctx, sel, nil); err != nil {
		t.Fatal(err)
	}
	if got := followedWorks(t, ctx, db); !slices.Equal(got, []string{"export>" + replacement, "live>" + replacement}) {
		t.Fatalf("alerts after merging into a release group created in the same packet: %q", got)
	}
}
