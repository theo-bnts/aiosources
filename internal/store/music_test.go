package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func TestMusicArtistFilterAppliesBeforeTheCandidateLimit(t *testing.T) {
	ctx, db := sharingDatabase(t)
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	// Only the first and last rows match the artist. Both are needed to know
	// that the title is ambiguous.
	_, err = tx.Exec(ctx, `
INSERT INTO aiosources.aio_works(media_type,musicbrainz_id,display_title,music_normalized,music_data,years)
SELECT 'music',md5(i::text)::uuid::text,'Horizon','horizon',
  jsonb_build_object('artist_credit',CASE WHEN i IN (1,$1) THEN 'Synthetic Duo' ELSE 'Other' END),'{}'
FROM generate_series(1,$1::int) i ORDER BY i`, aioCandidateLimit+2)
	if err != nil {
		t.Fatal(err)
	}
	works, overflow, err := searchAIOCandidates(ctx, tx, model.AIOCandidateFilter{
		Type: "music", Title: "horizon", Titles: []string{"horizon"}, MusicArtists: []string{"Synthetic Duo"}, ExactOnly: true,
	})
	if err != nil || overflow || len(works) != 2 {
		t.Fatalf("got %d results, overflow=%v, err=%v", len(works), overflow, err)
	}
}

func TestMusicDumpProjectionReplicationAndCandidateSearch(t *testing.T) {
	ctx, db := sharingDatabase(t)
	cfg, err := db.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sel := music.SelectionFromConfig(cfg)
	now := time.Now().UTC()
	cp, err := db.Metadata.Music.BeginMusicDump(ctx, "20261114-002230", sel, "")
	if err != nil {
		t.Fatal(err)
	}
	gen := cp.Generation
	rgID := "11111111-2222-3333-4444-555555555555"
	batch := music.DumpTableBatch{
		Lookups: []music.LookupRow{
			{Kind: "release_group_primary_type", ID: 1, Name: "Album"},
			{Kind: "release_status", ID: 1, Name: "Official"},
		},
		Artists: []music.ArtistRow{
			{ID: 10, GID: "aaaaaaaa-2222-3333-4444-555555555555", Name: "Synthetic Duo", SortName: "Duo, Synthetic"},
		},
		ArtistCredits: []music.ArtistCreditRow{
			{ID: 20, Name: "Synthetic Duo"},
		},
		CreditNames: []music.ArtistCreditNameRow{
			{ArtistCredit: 20, Position: 0, ArtistID: 10, Name: "Synthetic Duo"},
		},
		ReleaseGroups: []music.ReleaseGroupRow{
			{ID: 30, GID: rgID, Name: "Neon Horizon", ArtistCredit: 20, PrimaryType: 1},
		},
		Releases: []music.ReleaseRow{
			{ID: 40, GID: "bbbbbbbb-2222-3333-4444-555555555555", ReleaseGroupID: 30, Name: "Neon Horizon", ArtistCredit: 20, Status: 1, Barcode: "0123456789012"},
		},
		ReleaseDates: []music.ReleaseDateRow{{ReleaseID: 40, Year: 2024}, {ReleaseID: 40, Year: 2024}},
		CoverArts: []music.CoverArtRow{
			{ID: 900, ReleaseID: 40, Ordering: 1},
		},
		CoverArtTypes: []music.CoverArtTypeRow{
			{CoverArtID: 900},
		},
	}
	if err = db.Metadata.Music.SaveMusicDumpBatch(ctx, gen, batch); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = db.Metadata.Music.ProjectMusicCatalog(ctx, gen, sel, nil); err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Music.FinishMusicDump(ctx, gen, music.DumpHeader{SchemaSequence: 30, ReplicationSequence: 100, Timestamp: now}, "20261114-002230", &now, sel); err != nil {
		t.Fatal(err)
	}

	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	works, overflow, err := searchAIOCandidates(ctx, tx, model.AIOCandidateFilter{
		Type:         "music",
		Title:        "neon horizon",
		Titles:       []string{"neon horizon"},
		MusicArtists: []string{"Synthetic Duo"},
		ExactOnly:    true,
	})
	if err != nil || overflow || len(works) != 1 || works[0].MusicBrainz != rgID || !works[0].Music.HasCover {
		t.Fatalf("music candidate search failed: works=%+v overflow=%v err=%v", works, overflow, err)
	}

	packet := music.ReplicationPacket{
		DumpHeader: music.DumpHeader{
			SchemaSequence:      30,
			ReplicationSequence: 101,
			Timestamp:           now,
		},
		Changes: []music.ReplicationChange{
			{
				Schema:  "musicbrainz",
				Table:   "artist_credit",
				Op:      "u",
				NewData: map[string]any{"id": float64(20), "name": "Synthetic Duo Reborn"},
			},
			{
				Schema:  "musicbrainz",
				Table:   "release_country",
				Op:      "d",
				OldData: map[string]any{"release": 40, "country": 1, "date_year": 2024},
			},
		},
	}
	if err = db.Metadata.Music.StageMusicReplicationPacket(ctx, packet); err != nil {
		t.Fatalf("replication stage failed: %v", err)
	}
	if _, err = db.Metadata.Music.ProjectMusicReplication(ctx, sel, nil); err != nil {
		t.Fatalf("replication project failed: %v", err)
	}
	st, err := db.Metadata.Music.MusicStatus(ctx)
	if err != nil || st.ReplicationSequence != 101 || st.Works != 1 {
		t.Fatalf("unexpected music status after replication: %+v %v", st, err)
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = db.pool.QueryRow(ctx, `SELECT occurrences FROM aiosources.mb_release_years WHERE release_id=40 AND year=2024`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("removing a country removed another country's matching year: count=%d %v", count, err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.mb_state SET selection='legacy-selection' WHERE singleton`); err != nil {
		t.Fatal(err)
	}
	secondCP, err := db.Metadata.Music.BeginMusicDump(ctx, "20261118-002230", sel, "")
	if err != nil {
		t.Fatal(err)
	}
	second := secondCP.Generation
	if err = db.Metadata.Music.FailMusicUpdate(ctx, "Download interrupted", now.Add(time.Minute), false); err != nil {
		t.Fatal(err)
	}
	st, err = db.Metadata.Music.MusicStatus(ctx)
	if err != nil || !st.NeedsExport || st.Complete || st.Selection != sel.Key() || st.Snapshot != "20261114-002230" || st.ReplicationSequence != 101 {
		t.Fatalf("interrupted dump changed the published checkpoint: %+v %v", st, err)
	}
	batch.CoverArts, batch.CoverArtTypes = nil, nil
	if err = db.Metadata.Music.SaveMusicDumpBatch(ctx, second, batch); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = db.Metadata.Music.ProjectMusicCatalog(ctx, second, sel, nil); err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Music.FinishMusicDump(ctx, second, music.DumpHeader{SchemaSequence: 30, ReplicationSequence: 102}, "20261118-002230", &now, sel); err != nil {
		t.Fatal(err)
	}
	st, err = db.Metadata.Music.MusicStatus(ctx)
	if err != nil || st.NeedsExport || !st.Complete || st.Snapshot != "20261118-002230" || st.ReplicationSequence != 102 || st.Covers != 0 {
		t.Fatalf("replacement dump kept stale staging data: %+v %v", st, err)
	}
	live, err := db.Metadata.Music.NextMusicUpdate(ctx, 60, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.mb_state SET replication_sequence=0 WHERE singleton`); err != nil {
		t.Fatal(err)
	}
	export, err := db.Metadata.Music.NextMusicUpdate(ctx, 60, true)
	if err != nil || export.Sub(live) != 5*time.Hour {
		t.Fatalf("a token without a sequence should keep the full-export interval: %v %v %v", live, export, err)
	}
}

func TestMusicReplicationSkipsNoOpUpdatesAndProjectsWatchedChanges(t *testing.T) {
	ctx, db := sharingDatabase(t)
	cfg, err := db.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sel := music.SelectionFromConfig(cfg)
	now := time.Now().UTC()
	cp, err := db.Metadata.Music.BeginMusicDump(ctx, "20261114-002230", sel, "")
	if err != nil {
		t.Fatal(err)
	}
	gen := cp.Generation
	const rgGID = "11111111-2222-3333-4444-555555555555"
	batch := music.DumpTableBatch{
		Lookups: []music.LookupRow{
			{Kind: "release_group_primary_type", ID: 1, Name: "Album"},
			{Kind: "release_status", ID: 1, Name: "Official"},
		},
		Artists: []music.ArtistRow{
			{ID: 10, GID: "aaaaaaaa-2222-3333-4444-555555555555", Name: "Synthetic Duo", SortName: "Duo, Synthetic"},
		},
		ArtistCredits: []music.ArtistCreditRow{
			{ID: 20, Name: "Synthetic Duo"},
		},
		CreditNames: []music.ArtistCreditNameRow{
			{ArtistCredit: 20, Position: 0, ArtistID: 10, Name: "Synthetic Duo"},
		},
		Labels: []music.LabelRow{
			{ID: 50, GID: "dddddddd-2222-3333-4444-555555555555", Name: "Orbit Records"},
		},
		ReleaseGroups: []music.ReleaseGroupRow{
			{ID: 30, GID: rgGID, Name: "Neon Horizon", ArtistCredit: 20, PrimaryType: 1},
		},
		Releases: []music.ReleaseRow{
			{ID: 40, GID: "bbbbbbbb-2222-3333-4444-555555555555", ReleaseGroupID: 30, Name: "Neon Horizon", ArtistCredit: 20, Status: 1},
		},
		ReleaseLabels: []music.ReleaseLabelRow{
			{ID: 60, ReleaseID: 40, LabelID: 50, CatalogNumber: "ORB-042"},
		},
		Mediums: []music.MediumRow{
			{ID: 70, ReleaseID: 40, Position: 1, FormatID: 1, TrackCount: 10},
		},
		URLs: []music.URLRow{
			{ID: 80, DiscogsKind: "master", DiscogsID: "990000042"},
		},
		EntityURLs: []music.EntityURLRow{
			{Entity: "release_group", LinkID: 90, EntityID: 30, URLID: 80},
		},
		CoverArts: []music.CoverArtRow{
			{ID: 900, ReleaseID: 40, Ordering: 1},
		},
		CoverArtTypes: []music.CoverArtTypeRow{
			{CoverArtID: 900},
		},
	}
	if err = db.Metadata.Music.SaveMusicDumpBatch(ctx, gen, batch); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = db.Metadata.Music.ProjectMusicCatalog(ctx, gen, sel, nil); err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Music.FinishMusicDump(ctx, gen, music.DumpHeader{SchemaSequence: 30, ReplicationSequence: 100, Timestamp: now}, "20261114-002230", &now, sel); err != nil {
		t.Fatal(err)
	}

	var revBefore int64
	if err = db.pool.QueryRow(ctx, `SELECT revision FROM aiosources.aio_works WHERE media_type='music' AND musicbrainz_id=$1`, rgGID).Scan(&revBefore); err != nil {
		t.Fatal(err)
	}

	// Packet 101 touches only unwatched fields (such as artist_credit.ref_count)
	// and unprojected entity links/aliases. Staging must leave the projection
	// queues empty and keep aio_works untouched.
	noOpPacket := music.ReplicationPacket{
		DumpHeader: music.DumpHeader{SchemaSequence: 30, ReplicationSequence: 101, Timestamp: now},
		Changes: []music.ReplicationChange{
			{
				Schema: "musicbrainz", Table: "artist_credit", Op: "u",
				OldData: map[string]any{"id": float64(20), "name": "Synthetic Duo", "ref_count": float64(100)},
				NewData: map[string]any{"id": float64(20), "name": "Synthetic Duo", "ref_count": float64(101)},
			},
			{
				Schema: "musicbrainz", Table: "artist", Op: "u",
				OldData: map[string]any{"id": float64(10), "gid": "aaaaaaaa-2222-3333-4444-555555555555", "name": "Synthetic Duo", "sort_name": "Duo, Synthetic"},
				NewData: map[string]any{"id": float64(10), "gid": "aaaaaaaa-2222-3333-4444-555555555555", "name": "Synthetic Duo", "sort_name": "Synthetic Duo"},
			},
			{
				Schema: "musicbrainz", Table: "label", Op: "u",
				OldData: map[string]any{"id": float64(50), "gid": "dddddddd-2222-3333-4444-555555555555", "name": "Orbit Records", "comment": "old"},
				NewData: map[string]any{"id": float64(50), "gid": "dddddddd-2222-3333-4444-555555555555", "name": "Orbit Records", "comment": "new"},
			},
			{
				Schema: "musicbrainz", Table: "label_alias", Op: "i",
				NewData: map[string]any{"id": float64(51), "label": float64(50), "name": "Orbit", "locale": "en"},
			},
			{
				Schema: "musicbrainz", Table: "release_group", Op: "u",
				OldData: map[string]any{"id": float64(30), "gid": rgGID, "name": "Neon Horizon", "artist_credit": float64(20), "type": float64(1), "edits_pending": float64(0)},
				NewData: map[string]any{"id": float64(30), "gid": rgGID, "name": "Neon Horizon", "artist_credit": float64(20), "type": float64(1), "edits_pending": float64(1)},
			},
			{
				Schema: "musicbrainz", Table: "release", Op: "u",
				OldData: map[string]any{"id": float64(40), "gid": "bbbbbbbb-2222-3333-4444-555555555555", "release_group": float64(30), "name": "Neon Horizon", "artist_credit": float64(20), "status": float64(1), "edits_pending": float64(0)},
				NewData: map[string]any{"id": float64(40), "gid": "bbbbbbbb-2222-3333-4444-555555555555", "release_group": float64(30), "name": "Neon Horizon", "artist_credit": float64(20), "status": float64(1), "edits_pending": float64(2)},
			},
			{
				Schema: "musicbrainz", Table: "medium", Op: "u",
				OldData: map[string]any{"id": float64(70), "release": float64(40), "position": float64(1), "format": float64(1), "track_count": float64(10), "name": ""},
				NewData: map[string]any{"id": float64(70), "release": float64(40), "position": float64(1), "format": float64(1), "track_count": float64(10), "name": "Disc 1"},
			},
			{
				Schema: "musicbrainz", Table: "url", Op: "u",
				OldData: map[string]any{"id": float64(81), "url": "https://a.example/item"},
				NewData: map[string]any{"id": float64(81), "url": "https://b.example/item"},
			},
			{
				Schema: "musicbrainz", Table: "l_release_group_url", Op: "u",
				OldData: map[string]any{"id": float64(90), "entity0": float64(30), "entity1": float64(80), "edits_pending": float64(0)},
				NewData: map[string]any{"id": float64(90), "entity0": float64(30), "entity1": float64(80), "edits_pending": float64(1)},
			},
			{
				Schema: "musicbrainz", Table: "l_artist_url", Op: "i",
				NewData: map[string]any{"id": float64(91), "entity0": float64(10), "entity1": float64(80)},
			},
			{
				Schema: "cover_art_archive", Table: "cover_art", Op: "u",
				OldData: map[string]any{"id": float64(900), "release": float64(40), "ordering": float64(1)},
				NewData: map[string]any{"id": float64(900), "release": float64(40), "ordering": float64(2)},
			},
			{
				Schema: "cover_art_archive", Table: "cover_art_type", Op: "i",
				NewData: map[string]any{"id": float64(900), "type_id": float64(2)},
			},
		},
	}
	if err = db.Metadata.Music.StageMusicReplicationPacket(ctx, noOpPacket); err != nil {
		t.Fatalf("stage no-op packet: %v", err)
	}
	var queued, deleted int
	var sortName string
	if err = db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.mb_replication_queue),(SELECT count(*) FROM aiosources.mb_replication_deletes),(SELECT sort_name FROM aiosources.mb_artists WHERE id=10)`).Scan(&queued, &deleted, &sortName); err != nil {
		t.Fatal(err)
	}
	if queued != 0 || deleted != 0 || sortName != "Synthetic Duo" {
		t.Fatalf("unexpected state after no-op packet: queued=%d deleted=%d sortName=%q", queued, deleted, sortName)
	}
	st, err := db.Metadata.Music.MusicStatus(ctx)
	if err != nil || st.Phase != "idle" || st.ReplicationSequence != 101 {
		t.Fatalf("no-op packet did not settle state: %+v %v", st, err)
	}
	projected, err := db.Metadata.Music.ProjectMusicReplication(ctx, sel, nil)
	if err != nil || projected != 0 {
		t.Fatalf("expected 0 projected rows after no-op packet: projected=%d err=%v", projected, err)
	}
	var revAfterNoOp int64
	if err = db.pool.QueryRow(ctx, `SELECT revision FROM aiosources.aio_works WHERE media_type='music' AND musicbrainz_id=$1`, rgGID).Scan(&revAfterNoOp); err != nil || revAfterNoOp != revBefore {
		t.Fatalf("no-op packet bumped work revision: before=%d after=%d err=%v", revBefore, revAfterNoOp, err)
	}

	// Packet 102 modifies watched fields: removes Discogs URL, demotes front cover,
	// and renames the artist credit.
	watchedPacket := music.ReplicationPacket{
		DumpHeader: music.DumpHeader{SchemaSequence: 30, ReplicationSequence: 102, Timestamp: now},
		Changes: []music.ReplicationChange{
			{
				Schema: "musicbrainz", Table: "url", Op: "u",
				OldData: map[string]any{"id": float64(80), "url": "https://www.discogs.com/master/990000042"},
				NewData: map[string]any{"id": float64(80), "url": "https://unrelated.example/replaced"},
			},
			{
				Schema: "cover_art_archive", Table: "cover_art_type", Op: "u",
				OldData: map[string]any{"id": float64(900), "type_id": float64(1)},
				NewData: map[string]any{"id": float64(900), "type_id": float64(2)},
			},
			{
				Schema: "musicbrainz", Table: "artist_credit", Op: "u",
				OldData: map[string]any{"id": float64(20), "name": "Synthetic Duo"},
				NewData: map[string]any{"id": float64(20), "name": "Synthetic Trio"},
			},
		},
	}
	if err = db.Metadata.Music.StageMusicReplicationPacket(ctx, watchedPacket); err != nil {
		t.Fatalf("stage watched packet: %v", err)
	}
	projected, err = db.Metadata.Music.ProjectMusicReplication(ctx, sel, nil)
	if err != nil || projected != 1 {
		t.Fatalf("expected 1 projected row after watched packet: projected=%d err=%v", projected, err)
	}
	var revAfterWatched int64
	var poster, artistCredit string
	var discogs []string
	if err = db.pool.QueryRow(ctx, `SELECT revision,poster_path,music_data->>'artist_credit',ARRAY(SELECT jsonb_array_elements_text(COALESCE(music_data->'discogs_ids','[]'::jsonb))) FROM aiosources.aio_works WHERE media_type='music' AND musicbrainz_id=$1`, rgGID).Scan(&revAfterWatched, &poster, &artistCredit, &discogs); err != nil {
		t.Fatal(err)
	}
	if revAfterWatched != revBefore+1 || poster != "" || artistCredit != "Synthetic Trio" || len(discogs) != 0 {
		t.Fatalf("watched changes were not projected cleanly: rev=%d poster=%q artist=%q discogs=%v", revAfterWatched, poster, artistCredit, discogs)
	}
	st, err = db.Metadata.Music.MusicStatus(ctx)
	if err != nil || st.Covers != 0 || st.Works != 1 || st.Phase != "idle" {
		t.Fatalf("unexpected music status after watched packet: %+v %v", st, err)
	}
}

func TestMusicReplicationProjectsInBoundedChunksAndResumesAfterCancel(t *testing.T) {
	ctx, db := sharingDatabase(t)
	cfg, err := db.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sel := music.SelectionFromConfig(cfg)
	now := time.Now().UTC()
	cp, err := db.Metadata.Music.BeginMusicDump(ctx, "20261114-002230", sel, "")
	if err != nil {
		t.Fatal(err)
	}
	gen := cp.Generation

	const totalGroups = 550
	batch := music.DumpTableBatch{
		Lookups: []music.LookupRow{
			{Kind: "release_group_primary_type", ID: 1, Name: "Album"},
			{Kind: "release_status", ID: 1, Name: "Official"},
		},
		Artists: []music.ArtistRow{
			{ID: 10, GID: "aaaaaaaa-2222-3333-4444-555555555555", Name: "Collective"},
		},
		ArtistCredits: []music.ArtistCreditRow{
			{ID: 20, Name: "Collective"},
		},
		CreditNames: []music.ArtistCreditNameRow{
			{ArtistCredit: 20, Position: 0, ArtistID: 10, Name: "Collective"},
		},
		ReleaseGroups: make([]music.ReleaseGroupRow, 0, totalGroups),
		Releases:      make([]music.ReleaseRow, 0, totalGroups),
		ReleaseDates:  []music.ReleaseDateRow{{ReleaseID: 1, Year: 2024}, {ReleaseID: 1, Year: 2024}},
	}
	for i := 1; i <= totalGroups; i++ {
		rgGID := fmt.Sprintf("11111111-2222-3333-4444-%012d", i)
		relGID := fmt.Sprintf("22222222-2222-3333-4444-%012d", i)
		batch.ReleaseGroups = append(batch.ReleaseGroups, music.ReleaseGroupRow{
			ID: i, GID: rgGID, Name: fmt.Sprintf("Synthetic Volume %d", i), ArtistCredit: 20, PrimaryType: 1,
		})
		batch.Releases = append(batch.Releases, music.ReleaseRow{
			ID: i, GID: relGID, ReleaseGroupID: i, Name: fmt.Sprintf("Synthetic Volume %d", i), ArtistCredit: 20, Status: 1,
		})
	}
	if err = db.Metadata.Music.SaveMusicDumpBatch(ctx, gen, batch); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = db.Metadata.Music.ProjectMusicCatalog(ctx, gen, sel, nil); err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Music.FinishMusicDump(ctx, gen, music.DumpHeader{SchemaSequence: 30, ReplicationSequence: 100, Timestamp: now}, "20261114-002230", &now, sel); err != nil {
		t.Fatal(err)
	}

	// Stage a wide artist_credit rename affecting all 550 release groups plus a
	// release_country deletion on release 1.
	if err = db.Metadata.Music.StageMusicReplicationPacket(ctx, music.ReplicationPacket{
		DumpHeader: music.DumpHeader{SchemaSequence: 30, ReplicationSequence: 101, Timestamp: now},
		Changes: []music.ReplicationChange{
			{
				Schema: "musicbrainz", Table: "artist_credit", Op: "u",
				OldData: map[string]any{"id": float64(20), "name": "Collective"},
				NewData: map[string]any{"id": float64(20), "name": "Collective Renamed"},
			},
			{
				Schema: "musicbrainz", Table: "release_country", Op: "d",
				OldData: map[string]any{"release": float64(1), "country": float64(1), "date_year": float64(2024)},
			},
		},
	}); err != nil {
		t.Fatalf("stage wide packet: %v", err)
	}
	var queued int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.mb_replication_queue`).Scan(&queued); err != nil || queued != totalGroups {
		t.Fatalf("expected %d queued release groups, got %d (err=%v)", totalGroups, queued, err)
	}
	due, err := db.Metadata.Music.MusicDue(ctx, 60, true)
	if err != nil || !due {
		t.Fatalf("pending replication queue should keep music due: due=%v err=%v", due, err)
	}

	// Cancel right after the first 500-item chunk commits.
	cancelCtx, cancel := context.WithCancel(ctx)
	var firstRunChunks []int64
	projected, err := db.Metadata.Music.ProjectMusicReplication(cancelCtx, sel, func(n int64) {
		firstRunChunks = append(firstRunChunks, n)
		cancel()
	})
	if !errors.Is(err, context.Canceled) || projected != 500 || !slices.Equal(firstRunChunks, []int64{500}) {
		t.Fatalf("unexpected canceled projection result: projected=%d chunks=%v err=%v", projected, firstRunChunks, err)
	}
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.mb_replication_queue`).Scan(&queued); err != nil || queued != 50 {
		t.Fatalf("expected 50 remaining queued release groups after cancel, got %d (err=%v)", queued, err)
	}
	due, err = db.Metadata.Music.MusicDue(ctx, 60, true)
	if err != nil || !due {
		t.Fatalf("partially drained replication queue must remain due: due=%v err=%v", due, err)
	}

	// Resume projection and verify the remaining 50 rows finish cleanly without
	// re-staging or double-decrementing release year occurrences.
	var secondRunChunks []int64
	projected, err = db.Metadata.Music.ProjectMusicReplication(ctx, sel, func(n int64) {
		secondRunChunks = append(secondRunChunks, n)
	})
	if err != nil || projected != 50 || !slices.Equal(secondRunChunks, []int64{50}) {
		t.Fatalf("unexpected resumed projection result: projected=%d chunks=%v err=%v", projected, secondRunChunks, err)
	}
	var remaining, updatedWorks, yearOccurrences int
	if err = db.pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM aiosources.mb_replication_queue),
 (SELECT count(*) FROM aiosources.aio_works WHERE media_type='music' AND music_data->>'artist_credit'='Collective Renamed'),
 (SELECT occurrences FROM aiosources.mb_release_years WHERE release_id=1 AND year=2024)`).Scan(&remaining, &updatedWorks, &yearOccurrences); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 || updatedWorks != totalGroups || yearOccurrences != 1 {
		t.Fatalf("resumed projection state mismatch: remaining=%d updated=%d occurrences=%d", remaining, updatedWorks, yearOccurrences)
	}
	st, err := db.Metadata.Music.MusicStatus(ctx)
	if err != nil || st.Phase != "idle" || st.ReplicationSequence != 101 || st.Works != totalGroups {
		t.Fatalf("unexpected music status after resumed projection: %+v %v", st, err)
	}

	// Deleting a GID in one packet and recreating it in the next before projection
	// must keep the recreated work intact, and BeginMusicDump must clear any
	// unprojected queues.
	const recreatedGID = "11111111-2222-3333-4444-000000000001"
	if err = db.Metadata.Music.StageMusicReplicationPacket(ctx, music.ReplicationPacket{
		DumpHeader: music.DumpHeader{SchemaSequence: 30, ReplicationSequence: 102, Timestamp: now},
		Changes: []music.ReplicationChange{
			{Schema: "musicbrainz", Table: "release_group", Op: "d", OldData: map[string]any{"id": float64(1), "gid": recreatedGID}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Music.StageMusicReplicationPacket(ctx, music.ReplicationPacket{
		DumpHeader: music.DumpHeader{SchemaSequence: 30, ReplicationSequence: 103, Timestamp: now},
		Changes: []music.ReplicationChange{
			{Schema: "musicbrainz", Table: "release_group", Op: "i", NewData: map[string]any{"id": float64(9001), "gid": recreatedGID, "name": "Synthetic Volume 1 Reborn", "artist_credit": float64(20), "type": float64(1)}},
			{Schema: "musicbrainz", Table: "release", Op: "i", NewData: map[string]any{"id": float64(9001), "gid": "33333333-2222-3333-4444-000000000001", "release_group": float64(9001), "name": "Synthetic Volume 1 Reborn", "artist_credit": float64(20), "status": float64(1)}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Metadata.Music.ProjectMusicReplication(ctx, sel, nil); err != nil {
		t.Fatal(err)
	}
	var rebornTitle string
	if err = db.pool.QueryRow(ctx, `SELECT display_title FROM aiosources.aio_works WHERE media_type='music' AND musicbrainz_id=$1`, recreatedGID).Scan(&rebornTitle); err != nil || rebornTitle != "Synthetic Volume 1 Reborn" {
		t.Fatalf("recreated release group was retired unexpectedly: title=%q err=%v", rebornTitle, err)
	}

	if err = db.Metadata.Music.StageMusicReplicationPacket(ctx, music.ReplicationPacket{
		DumpHeader: music.DumpHeader{SchemaSequence: 30, ReplicationSequence: 104, Timestamp: now},
		Changes: []music.ReplicationChange{
			{Schema: "musicbrainz", Table: "release_group", Op: "d", OldData: map[string]any{"id": float64(2), "gid": "11111111-2222-3333-4444-000000000002"}},
			{Schema: "musicbrainz", Table: "release_group", Op: "u", NewData: map[string]any{"id": float64(3), "gid": "11111111-2222-3333-4444-000000000003", "name": "Pending Change", "artist_credit": float64(20), "type": float64(1)}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Metadata.Music.BeginMusicDump(ctx, "20261118-002230", sel, "manual_recovery"); err != nil {
		t.Fatal(err)
	}
	var pendingQueue, pendingDeletes int
	if err = db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.mb_replication_queue),(SELECT count(*) FROM aiosources.mb_replication_deletes)`).Scan(&pendingQueue, &pendingDeletes); err != nil || pendingQueue != 0 || pendingDeletes != 0 {
		t.Fatalf("BeginMusicDump did not clear pending replication queues: queue=%d deletes=%d err=%v", pendingQueue, pendingDeletes, err)
	}
}

func TestMusicDumpProjectionResumesFromSavedCursor(t *testing.T) {
	ctx, db := sharingDatabase(t)
	cfg, err := db.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sel := music.SelectionFromConfig(cfg)
	now := time.Now().UTC()
	const snap = "20261114-002230"
	cp, err := db.Metadata.Music.BeginMusicDump(ctx, snap, sel, "")
	if err != nil {
		t.Fatal(err)
	}
	gen := cp.Generation

	const totalGroups = 550
	batch := music.DumpTableBatch{
		Lookups: []music.LookupRow{
			{Kind: "release_group_primary_type", ID: 1, Name: "Album"},
			{Kind: "release_status", ID: 1, Name: "Official"},
		},
		Artists:       []music.ArtistRow{{ID: 10, GID: "aaaaaaaa-2222-3333-4444-555555555555", Name: "Collective"}},
		ArtistCredits: []music.ArtistCreditRow{{ID: 20, Name: "Collective"}},
		CreditNames:   []music.ArtistCreditNameRow{{ArtistCredit: 20, Position: 0, ArtistID: 10, Name: "Collective"}},
		ReleaseGroups: make([]music.ReleaseGroupRow, 0, totalGroups),
		Releases:      make([]music.ReleaseRow, 0, totalGroups),
	}
	for i := 1; i <= totalGroups; i++ {
		batch.ReleaseGroups = append(batch.ReleaseGroups, music.ReleaseGroupRow{
			ID: i, GID: fmt.Sprintf("11111111-2222-3333-4444-%012d", i), Name: fmt.Sprintf("Synthetic Volume %d", i), ArtistCredit: 20, PrimaryType: 1,
		})
		batch.Releases = append(batch.Releases, music.ReleaseRow{
			ID: i, GID: fmt.Sprintf("22222222-2222-3333-4444-%012d", i), ReleaseGroupID: i, Name: fmt.Sprintf("Synthetic Volume %d", i), ArtistCredit: 20, Status: 1,
		})
	}
	if err = db.Metadata.Music.SaveMusicDumpBatch(ctx, gen, batch); err != nil {
		t.Fatal(err)
	}
	header := music.DumpHeader{SchemaSequence: 30, ReplicationSequence: 100, Timestamp: now}
	if err = db.Metadata.Music.CompleteMusicCoreDump(ctx, gen, header, false); err != nil {
		t.Fatal(err)
	}

	cancelCtx, cancel := context.WithCancel(ctx)
	var firstChunks []int64
	_, _, _, err = db.Metadata.Music.ProjectMusicCatalog(cancelCtx, gen, sel, func(w int64) {
		firstChunks = append(firstChunks, w)
		cancel()
	})
	if !errors.Is(err, context.Canceled) || !slices.Equal(firstChunks, []int64{500}) {
		t.Fatalf("unexpected canceled dump projection: chunks=%v err=%v", firstChunks, err)
	}

	resumed, err := db.Metadata.Music.BeginMusicDump(ctx, snap, sel, "")
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Generation != gen || resumed.DumpStep != "projecting" || resumed.ProjectAfter != 500 || resumed.PrunedGeneration != gen {
		t.Fatalf("BeginMusicDump did not resume saved dump checkpoint: %+v", resumed)
	}

	var secondChunks []int64
	if _, _, _, err = db.Metadata.Music.ProjectMusicCatalog(ctx, resumed.Generation, sel, func(w int64) {
		secondChunks = append(secondChunks, w)
	}); err != nil || !slices.Equal(secondChunks, []int64{50}) {
		t.Fatalf("unexpected resumed dump projection: chunks=%v err=%v", secondChunks, err)
	}
	if err = db.Metadata.Music.FinishMusicDump(ctx, resumed.Generation, header, snap, &now, sel); err != nil {
		t.Fatal(err)
	}
	st, err := db.Metadata.Music.MusicStatus(ctx)
	if err != nil || !st.Complete || st.Works != totalGroups || st.DumpSnapshot != "" || st.DumpStep != "" || st.ProjectAfter != 0 {
		t.Fatalf("unexpected music status after resumed dump: %+v err=%v", st, err)
	}
}
