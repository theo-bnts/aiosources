package metadata

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

type musicReplicationDelta struct {
	works    int64
	releases int64
	artists  int64
	labels   int64
	covers   int64
}

type musicReplicationState struct {
	gen              int64
	affectedRGs      map[int]bool
	affectedReleases map[int]bool
	affectedArtists  map[int]bool
	affectedCredits  map[int]bool
	affectedLabels   map[int]bool
	affectedURLs     map[int]bool
	deletedRGGIDs    map[string]bool
	delta            musicReplicationDelta
}

func newMusicReplicationState(gen int64) *musicReplicationState {
	return &musicReplicationState{
		gen:              gen,
		affectedRGs:      map[int]bool{},
		affectedReleases: map[int]bool{},
		affectedArtists:  map[int]bool{},
		affectedCredits:  map[int]bool{},
		affectedLabels:   map[int]bool{},
		affectedURLs:     map[int]bool{},
		deletedRGGIDs:    map[string]bool{},
	}
}

// ApplyMusicReplicationPacket applies a single dbmirror2 hourly packet
// atomically, re-projects only affected release groups, and advances the
// durable replication cursor.
func (s *Music) ApplyMusicReplicationPacket(ctx context.Context, packet music.ReplicationPacket, sel music.ImportSelection) (int, error) {
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return 0, postgres.Wrap("begin music replication packet", err)
	}
	defer postgres.Rollback(tx)

	var currentSeq, gen int64
	var needsExport bool
	if err = tx.QueryRow(ctx, `SELECT replication_sequence,generation,needs_export FROM aiosources.mb_state WHERE singleton FOR UPDATE`).Scan(&currentSeq, &gen, &needsExport); err != nil {
		return 0, err
	}
	if packet.ReplicationSequence <= currentSeq {
		return 0, tx.Commit(ctx)
	}
	if needsExport || packet.ReplicationSequence != currentSeq+1 {
		return 0, model.ErrConflict
	}

	repl := newMusicReplicationState(gen)
	for _, ch := range packet.Changes {
		if err = repl.applyChange(ctx, tx, ch); err != nil {
			return 0, postgres.Wrap("apply music replication change", err)
		}
	}

	if err = repl.expandAffected(ctx, tx); err != nil {
		return 0, err
	}

	rgList := make([]int, 0, len(repl.affectedRGs))
	for id := range repl.affectedRGs {
		rgList = append(rgList, id)
	}
	slices.Sort(rgList)
	// The first write locks shared metadata until the commit: read everything before.
	projected := [][]projectedReleaseGroup{}
	for chunk := range slices.Chunk(rgList, 500) {
		ordered, err := readProjectedMusicChunk(ctx, tx, sel.IncludeCovers, chunk)
		if err != nil {
			return 0, err
		}
		projected = append(projected, ordered)
	}
	// Remove explicitly deleted release groups from aio_works.
	if len(repl.deletedRGGIDs) > 0 {
		gids := make([]string, 0, len(repl.deletedRGGIDs))
		for g := range repl.deletedRGGIDs {
			gids = append(gids, g)
		}
		if _, err = tx.Exec(ctx, moveMergedMusicAlertsSQL); err != nil {
			return 0, postgres.Wrap("move release alerts", err)
		}
		delWorks, delCovers, err := deleteMusicWorksByGIDs(ctx, tx, gids, true)
		if err != nil {
			return 0, err
		}
		repl.delta.works -= delWorks
		repl.delta.covers -= delCovers
	}

	for _, ordered := range projected {
		_, _, _, wd, cd, err := writeProjectedMusicTx(ctx, tx, gen, sel, ordered, true)
		if err != nil {
			return 0, err
		}
		repl.delta.works += wd
		repl.delta.covers += cd
	}

	var ts *time.Time
	if !packet.Timestamp.IsZero() {
		t := packet.Timestamp
		ts = &t
	}
	_, err = tx.Exec(ctx, `UPDATE aiosources.mb_state SET
 phase='idle',
 replication_sequence=$1,
 schema_sequence=$2,
 works=GREATEST(0,works+$4),
 releases=GREATEST(0,releases+$5),
 artists=GREATEST(0,artists+$6),
 labels=GREATEST(0,labels+$7),
 covers=GREATEST(0,covers+$8),
 last_sync=now(),
 last_packet_at=now(),
 checked_at=now(),
 changes_through=COALESCE($3,now()),
 needs_export=FALSE,
 recovery_reason='',
 schema_unsupported=FALSE,
 `+catalogSettledSQL+`
 WHERE singleton`, packet.ReplicationSequence, packet.SchemaSequence, ts, repl.delta.works, repl.delta.releases, repl.delta.artists, repl.delta.labels, repl.delta.covers)
	if err != nil {
		return 0, postgres.Wrap("advance music replication cursor", err)
	}
	return len(rgList), postgres.Wrap("commit music replication packet", tx.Commit(ctx))
}

func (r *musicReplicationState) expandAffected(ctx context.Context, tx pgx.Tx) error {
	expandIntSet := func(query string, ids, target map[int]bool) error {
		if len(ids) == 0 {
			return nil
		}
		list := make([]int, 0, len(ids))
		for id := range ids {
			list = append(list, id)
		}
		rows, err := tx.Query(ctx, query, list)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v int
			if err = rows.Scan(&v); err != nil {
				return err
			}
			target[v] = true
		}
		return rows.Err()
	}
	steps := []struct {
		query  string
		ids    map[int]bool
		target map[int]bool
	}{
		{`SELECT DISTINCT artist_credit FROM aiosources.mb_artist_credit_names WHERE artist_id=ANY($1::int[])`, r.affectedArtists, r.affectedCredits},
		{`SELECT DISTINCT id FROM aiosources.mb_release_groups WHERE artist_credit=ANY($1::int[])`, r.affectedCredits, r.affectedRGs},
		{`SELECT DISTINCT release_id FROM aiosources.mb_release_labels WHERE label_id=ANY($1::int[])`, r.affectedLabels, r.affectedReleases},
		{`SELECT DISTINCT entity_id FROM aiosources.mb_entity_urls WHERE entity='release_group' AND url_id=ANY($1::int[])`, r.affectedURLs, r.affectedRGs},
		{`SELECT DISTINCT entity_id FROM aiosources.mb_entity_urls WHERE entity='release' AND url_id=ANY($1::int[])`, r.affectedURLs, r.affectedReleases},
		{`SELECT DISTINCT release_group_id FROM aiosources.mb_releases WHERE id=ANY($1::int[])`, r.affectedReleases, r.affectedRGs},
	}
	for _, step := range steps {
		if err := expandIntSet(step.query, step.ids, step.target); err != nil {
			return err
		}
	}
	return nil
}

func (r *musicReplicationState) applyChange(ctx context.Context, tx pgx.Tx, ch music.ReplicationChange) error {
	row := ch.NewData
	if ch.Op == "d" {
		row = ch.OldData
	}
	if row == nil {
		return nil
	}

	switch ch.Schema + "." + ch.Table {
	case "musicbrainz.release_group_primary_type", "musicbrainz.release_group_secondary_type",
		"musicbrainz.release_status", "musicbrainz.medium_format", "musicbrainz.language":
		return r.applyLookupChange(ctx, tx, ch, row)

	case "musicbrainz.artist", "musicbrainz.artist_alias", "musicbrainz.release_group_alias",
		"musicbrainz.release_alias", "musicbrainz.label_alias", "musicbrainz.artist_credit",
		"musicbrainz.artist_credit_name", "musicbrainz.label":
		return r.applyEntityChange(ctx, tx, ch, row)

	case "musicbrainz.release_group", "musicbrainz.release_group_secondary_type_join",
		"musicbrainz.release", "musicbrainz.release_country", "musicbrainz.release_unknown_country",
		"musicbrainz.release_label", "musicbrainz.medium":
		return r.applyReleaseChange(ctx, tx, ch, row)

	case "musicbrainz.url", "musicbrainz.l_release_group_url", "musicbrainz.l_release_url", "musicbrainz.l_artist_url",
		"musicbrainz.artist_gid_redirect", "musicbrainz.release_group_gid_redirect",
		"musicbrainz.release_gid_redirect", "musicbrainz.label_gid_redirect":
		return r.applyLinkAndRedirectChange(ctx, tx, ch, row)

	case "cover_art_archive.cover_art", "cover_art_archive.cover_art_type", "cover_art_archive.release_group_cover_art":
		return r.applyCoverArtChange(ctx, tx, ch, row)
	}
	return nil
}

func (r *musicReplicationState) applyLookupChange(ctx context.Context, tx pgx.Tx, ch music.ReplicationChange, row map[string]any) error {
	id, ok := music.JSONInt(row, "id")
	if !ok {
		return nil
	}
	if ch.Table == "language" {
		if ch.Op == "d" {
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_lookups WHERE kind='language' AND id=$1`, id)
			return err
		}
		iso3 := music.JSONString(row, "iso_code_3")
		if iso3 == "" {
			iso3 = music.JSONString(row, "iso_code_2t")
		}
		if code := music.NormalizeLanguage(music.JSONString(row, "iso_code_1"), iso3); code != "" {
			_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_lookups(kind,id,name) VALUES('language',$1,$2) ON CONFLICT(kind,id) DO UPDATE SET name=EXCLUDED.name`, id, code)
			return err
		}
		return nil
	}
	if ch.Op == "d" {
		_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_lookups WHERE kind=$1 AND id=$2`, ch.Table, id)
		return err
	}
	name := music.JSONString(row, "name")
	_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_lookups(kind,id,name) VALUES($1,$2,$3) ON CONFLICT(kind,id) DO UPDATE SET name=EXCLUDED.name`, ch.Table, id, name)
	return err
}

func (r *musicReplicationState) applyEntityChange(ctx context.Context, tx pgx.Tx, ch music.ReplicationChange, row map[string]any) error {
	switch ch.Table {
	case "artist":
		id, ok := music.JSONInt(row, "id")
		if !ok {
			return nil
		}
		r.affectedArtists[id] = true
		if ch.Op == "d" {
			tag, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_artists WHERE id=$1`, id)
			if err == nil {
				r.delta.artists -= tag.RowsAffected()
			}
			return err
		}
		gid := music.MBID(music.JSONString(row, "gid"))
		name := music.JSONString(row, "name")
		if gid == "" || name == "" {
			return nil
		}
		var inserted bool
		err := tx.QueryRow(ctx, `INSERT INTO aiosources.mb_artists(id,gid,name,sort_name,normalized,mb_seen) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(id) DO UPDATE SET gid=EXCLUDED.gid,name=EXCLUDED.name,sort_name=EXCLUDED.sort_name,normalized=EXCLUDED.normalized,mb_seen=EXCLUDED.mb_seen
 RETURNING (xmax = 0)`,
			id, gid, name, music.JSONString(row, "sort_name"), model.NormalizeTitle(name), r.gen).Scan(&inserted)
		if err == nil && inserted {
			r.delta.artists++
		}
		return err

	case "artist_alias", "release_group_alias", "release_alias", "label_alias":
		entity := strings.TrimSuffix(ch.Table, "_alias")
		id, ok := music.JSONInt(row, "id")
		entityID, ok2 := music.JSONInt(row, entity)
		if !ok || !ok2 {
			return nil
		}
		r.markAffectedEntity(entity, entityID)
		if ch.Op == "d" {
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_aliases WHERE entity=$1 AND id=$2`, entity, id)
			return err
		}
		name := music.JSONString(row, "name")
		if name == "" {
			return nil
		}
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_aliases(entity,id,entity_id,name,normalized,locale,mb_seen) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(entity,id) DO UPDATE SET entity_id=EXCLUDED.entity_id,name=EXCLUDED.name,normalized=EXCLUDED.normalized,locale=EXCLUDED.locale,mb_seen=EXCLUDED.mb_seen`,
			entity, id, entityID, name, model.NormalizeTitle(name), music.JSONString(row, "locale"), r.gen)
		return err

	case "artist_credit":
		id, ok := music.JSONInt(row, "id")
		if !ok {
			return nil
		}
		r.affectedCredits[id] = true
		if ch.Op == "d" {
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_artist_credits WHERE id=$1`, id)
			return err
		}
		name := music.JSONString(row, "name")
		if name == "" {
			return nil
		}
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_artist_credits(id,name,normalized,mb_seen) VALUES($1,$2,$3,$4)
 ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,normalized=EXCLUDED.normalized,mb_seen=EXCLUDED.mb_seen`, id, name, model.NormalizeTitle(name), r.gen)
		return err

	case "artist_credit_name":
		ac, ok := music.JSONInt(row, "artist_credit")
		pos, ok2 := music.JSONInt(row, "position")
		if !ok || !ok2 {
			return nil
		}
		r.affectedCredits[ac] = true
		if ch.Op == "d" {
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_artist_credit_names WHERE artist_credit=$1 AND position=$2`, ac, pos)
			return err
		}
		artistID, ok3 := music.JSONInt(row, "artist")
		if !ok3 {
			return nil
		}
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_artist_credit_names(artist_credit,position,artist_id,name,join_phrase,mb_seen) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(artist_credit,position) DO UPDATE SET artist_id=EXCLUDED.artist_id,name=EXCLUDED.name,join_phrase=EXCLUDED.join_phrase,mb_seen=EXCLUDED.mb_seen`,
			ac, pos, artistID, music.JSONString(row, "name"), music.JSONString(row, "join_phrase"), r.gen)
		return err

	case "label":
		id, ok := music.JSONInt(row, "id")
		if !ok {
			return nil
		}
		r.affectedLabels[id] = true
		if ch.Op == "d" {
			tag, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_labels WHERE id=$1`, id)
			if err == nil {
				r.delta.labels -= tag.RowsAffected()
			}
			return err
		}
		gid := music.MBID(music.JSONString(row, "gid"))
		name := music.JSONString(row, "name")
		if gid == "" || name == "" {
			return nil
		}
		var inserted bool
		err := tx.QueryRow(ctx, `INSERT INTO aiosources.mb_labels(id,gid,name,normalized,mb_seen) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(id) DO UPDATE SET gid=EXCLUDED.gid,name=EXCLUDED.name,normalized=EXCLUDED.normalized,mb_seen=EXCLUDED.mb_seen
 RETURNING (xmax = 0)`, id, gid, name, model.NormalizeTitle(name), r.gen).Scan(&inserted)
		if err == nil && inserted {
			r.delta.labels++
		}
		return err
	}
	return nil
}

func (r *musicReplicationState) applyReleaseChange(ctx context.Context, tx pgx.Tx, ch music.ReplicationChange, row map[string]any) error {
	switch ch.Table {
	case "release_group":
		id, ok := music.JSONInt(row, "id")
		if !ok {
			return nil
		}
		if ch.Op == "d" {
			if gid := music.MBID(music.JSONString(row, "gid")); gid != "" {
				r.deletedRGGIDs[gid] = true
			}
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_release_groups WHERE id=$1`, id)
			return err
		}
		r.affectedRGs[id] = true
		gid := music.MBID(music.JSONString(row, "gid"))
		name := music.JSONString(row, "name")
		ac, _ := music.JSONInt(row, "artist_credit")
		pt, _ := music.JSONInt(row, "type")
		if gid == "" || name == "" {
			return nil
		}
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_release_groups(id,gid,name,normalized,artist_credit,primary_type,mb_seen) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(id) DO UPDATE SET gid=EXCLUDED.gid,name=EXCLUDED.name,normalized=EXCLUDED.normalized,artist_credit=EXCLUDED.artist_credit,primary_type=EXCLUDED.primary_type,mb_seen=EXCLUDED.mb_seen`,
			id, gid, name, model.NormalizeTitle(name), ac, pt, r.gen)
		return err

	case "release_group_secondary_type_join":
		rgID, ok := music.JSONInt(row, "release_group")
		secID, ok2 := music.JSONInt(row, "secondary_type")
		if !ok || !ok2 {
			return nil
		}
		r.affectedRGs[rgID] = true
		if ch.Op == "d" {
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_release_group_secondary_types WHERE release_group_id=$1 AND secondary_type_id=$2`, rgID, secID)
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_release_group_secondary_types(release_group_id,secondary_type_id,mb_seen) VALUES($1,$2,$3)
 ON CONFLICT(release_group_id,secondary_type_id) DO UPDATE SET mb_seen=EXCLUDED.mb_seen`, rgID, secID, r.gen)
		return err

	case "release":
		id, ok := music.JSONInt(row, "id")
		if !ok {
			return nil
		}
		if oldRG, okOld := music.JSONInt(ch.OldData, "release_group"); okOld {
			r.affectedRGs[oldRG] = true
		}
		if newRG, okNew := music.JSONInt(ch.NewData, "release_group"); okNew {
			r.affectedRGs[newRG] = true
		}
		if ch.Op == "d" {
			tag, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_releases WHERE id=$1`, id)
			if err == nil {
				r.delta.releases -= tag.RowsAffected()
			}
			return err
		}
		gid := music.MBID(music.JSONString(row, "gid"))
		name := music.JSONString(row, "name")
		rgID, okRG := music.JSONInt(row, "release_group")
		ac, _ := music.JSONInt(row, "artist_credit")
		status, _ := music.JSONInt(row, "status")
		langID, _ := music.JSONInt(row, "language")
		if gid == "" || name == "" || !okRG {
			return nil
		}
		var inserted bool
		err := tx.QueryRow(ctx, `INSERT INTO aiosources.mb_releases(id,gid,release_group_id,name,normalized,artist_credit,status,language_id,barcode,mb_seen) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
 ON CONFLICT(id) DO UPDATE SET gid=EXCLUDED.gid,release_group_id=EXCLUDED.release_group_id,name=EXCLUDED.name,normalized=EXCLUDED.normalized,artist_credit=EXCLUDED.artist_credit,status=EXCLUDED.status,language_id=EXCLUDED.language_id,barcode=EXCLUDED.barcode,mb_seen=EXCLUDED.mb_seen
 RETURNING (xmax = 0)`,
			id, gid, rgID, name, model.NormalizeTitle(name), ac, status, langID, music.Barcode(music.JSONString(row, "barcode")), r.gen).Scan(&inserted)
		if err == nil && inserted {
			r.delta.releases++
		}
		return err

	case "release_country", "release_unknown_country":
		return applyMusicReleaseDate(ctx, tx, r.gen, ch, r.affectedReleases)

	case "release_label":
		id, ok := music.JSONInt(row, "id")
		relID, ok2 := music.JSONInt(row, "release")
		if !ok || !ok2 {
			return nil
		}
		r.affectedReleases[relID] = true
		if ch.Op == "d" {
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_release_labels WHERE id=$1`, id)
			return err
		}
		labelID, _ := music.JSONInt(row, "label")
		catNo := music.JSONString(row, "catalog_number")
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_release_labels(id,release_id,label_id,catalog_number,catalog_normalized,mb_seen) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(id) DO UPDATE SET release_id=EXCLUDED.release_id,label_id=EXCLUDED.label_id,catalog_number=EXCLUDED.catalog_number,catalog_normalized=EXCLUDED.catalog_normalized,mb_seen=EXCLUDED.mb_seen`,
			id, relID, labelID, catNo, music.CatalogNumber(catNo), r.gen)
		return err

	case "medium":
		id, ok := music.JSONInt(row, "id")
		relID, ok2 := music.JSONInt(row, "release")
		if !ok || !ok2 {
			return nil
		}
		r.affectedReleases[relID] = true
		if ch.Op == "d" {
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_mediums WHERE id=$1`, id)
			return err
		}
		pos, _ := music.JSONInt(row, "position")
		fmtID, _ := music.JSONInt(row, "format")
		tracks, _ := music.JSONInt(row, "track_count")
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_mediums(id,release_id,position,format_id,track_count,mb_seen) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(id) DO UPDATE SET release_id=EXCLUDED.release_id,position=EXCLUDED.position,format_id=EXCLUDED.format_id,track_count=EXCLUDED.track_count,mb_seen=EXCLUDED.mb_seen`,
			id, relID, pos, fmtID, max(0, tracks), r.gen)
		return err
	}
	return nil
}

func (r *musicReplicationState) applyLinkAndRedirectChange(ctx context.Context, tx pgx.Tx, ch music.ReplicationChange, row map[string]any) error {
	switch ch.Table {
	case "url":
		id, ok := music.JSONInt(row, "id")
		if !ok {
			return nil
		}
		r.affectedURLs[id] = true
		if ch.Op == "d" {
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_urls WHERE id=$1`, id)
			return err
		}
		rawURL := music.JSONString(row, "url")
		dKind, dID := music.DiscogsURL(rawURL)
		wd := music.WikidataURL(rawURL)
		if dID == "" && wd == "" {
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_urls WHERE id=$1`, id)
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_urls(id,discogs_kind,discogs_id,wikidata_id,mb_seen) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(id) DO UPDATE SET discogs_kind=EXCLUDED.discogs_kind,discogs_id=EXCLUDED.discogs_id,wikidata_id=EXCLUDED.wikidata_id,mb_seen=EXCLUDED.mb_seen`,
			id, dKind, dID, wd, r.gen)
		return err

	case "l_release_group_url", "l_release_url", "l_artist_url":
		entity := strings.TrimSuffix(strings.TrimPrefix(ch.Table, "l_"), "_url")
		linkID, ok := music.JSONInt(row, "id")
		entityID, ok2 := music.JSONInt(row, "entity0")
		urlID, ok3 := music.JSONInt(row, "entity1")
		if !ok || !ok2 || !ok3 {
			return nil
		}
		r.markAffectedEntity(entity, entityID)
		if ch.Op == "d" {
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_entity_urls WHERE entity=$1 AND link_id=$2`, entity, linkID)
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.mb_urls WHERE id=$1)`, urlID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_entity_urls WHERE entity=$1 AND link_id=$2`, entity, linkID)
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_entity_urls(entity,link_id,entity_id,url_id,mb_seen) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(entity,link_id) DO UPDATE SET entity_id=EXCLUDED.entity_id,url_id=EXCLUDED.url_id,mb_seen=EXCLUDED.mb_seen`, entity, linkID, entityID, urlID, r.gen)
		return err

	case "artist_gid_redirect", "release_group_gid_redirect", "release_gid_redirect", "label_gid_redirect":
		entity := strings.TrimSuffix(ch.Table, "_gid_redirect")
		gid := music.MBID(music.JSONString(row, "gid"))
		target, ok := music.JSONInt(row, "new_id")
		if gid == "" || !ok {
			return nil
		}
		if ch.Op == "d" {
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_redirects WHERE entity=$1 AND source_gid=$2`, entity, gid)
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_redirects(entity,source_gid,target_id,mb_seen) VALUES($1,$2,$3,$4)
 ON CONFLICT(entity,source_gid) DO UPDATE SET target_id=EXCLUDED.target_id,mb_seen=EXCLUDED.mb_seen`, entity, gid, target, r.gen)
		return err
	}
	return nil
}

func (r *musicReplicationState) applyCoverArtChange(ctx context.Context, tx pgx.Tx, ch music.ReplicationChange, row map[string]any) error {
	switch ch.Table {
	case "cover_art":
		id, ok := music.JSONInt64(row, "id")
		relID, ok2 := music.JSONInt(row, "release")
		if !ok || !ok2 {
			return nil
		}
		r.affectedReleases[relID] = true
		if ch.Op == "d" {
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_cover_art WHERE id=$1`, id)
			return err
		}
		ordering, _ := music.JSONInt(row, "ordering")
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_cover_art(id,release_id,ordering,mb_seen) VALUES($1,$2,$3,$4)
 ON CONFLICT(id) DO UPDATE SET release_id=EXCLUDED.release_id,ordering=EXCLUDED.ordering,mb_seen=EXCLUDED.mb_seen`, id, relID, ordering, r.gen)
		return err

	case "cover_art_type":
		id, ok := music.JSONInt64(row, "id")
		typeID, ok2 := music.JSONInt(row, "type_id")
		if !ok || !ok2 || typeID != 1 {
			return nil
		}
		var relID int
		if err := tx.QueryRow(ctx, `SELECT release_id FROM aiosources.mb_cover_art WHERE id=$1`, id).Scan(&relID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		} else if err == nil && relID > 0 {
			r.affectedReleases[relID] = true
		}
		if ch.Op == "d" {
			_, err := tx.Exec(ctx, `UPDATE aiosources.mb_cover_art SET is_front=FALSE WHERE id=$1`, id)
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_cover_art(id,release_id,is_front,mb_seen) VALUES($1,0,TRUE,$2)
 ON CONFLICT(id) DO UPDATE SET is_front=TRUE,mb_seen=EXCLUDED.mb_seen`, id, r.gen)
		return err

	case "release_group_cover_art":
		rgID, ok := music.JSONInt(row, "release_group")
		relID, ok2 := music.JSONInt(row, "release")
		if !ok || !ok2 {
			return nil
		}
		r.affectedRGs[rgID] = true
		if ch.Op == "d" {
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_rg_cover_art WHERE release_group_id=$1`, rgID)
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_rg_cover_art(release_group_id,release_id,mb_seen) VALUES($1,$2,$3)
 ON CONFLICT(release_group_id) DO UPDATE SET release_id=EXCLUDED.release_id,mb_seen=EXCLUDED.mb_seen`, rgID, relID, r.gen)
		return err
	}
	return nil
}

func (r *musicReplicationState) markAffectedEntity(entity string, entityID int) {
	switch entity {
	case "artist":
		r.affectedArtists[entityID] = true
	case "release_group":
		r.affectedRGs[entityID] = true
	case "release":
		r.affectedReleases[entityID] = true
	case "label":
		r.affectedLabels[entityID] = true
	}
}

func applyMusicReleaseDate(ctx context.Context, tx pgx.Tx, gen int64, ch music.ReplicationChange, affectedReleases map[int]bool) error {
	oldRelease, _ := music.JSONInt(ch.OldData, "release")
	newRelease, _ := music.JSONInt(ch.NewData, "release")
	oldYear, _ := music.JSONInt(ch.OldData, "date_year")
	newYear, _ := music.JSONInt(ch.NewData, "date_year")
	if oldRelease == newRelease && oldYear == newYear {
		return nil
	}
	if oldRelease > 0 && oldYear >= 1850 && oldYear <= 2200 {
		affectedReleases[oldRelease] = true
		// Older imports kept one row regardless of how many countries shared a
		// date. Their unknown counts are recovered by the next full snapshot.
		if _, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_release_years WHERE release_id=$1 AND year=$2 AND occurrences=1`, oldRelease, oldYear); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE aiosources.mb_release_years SET occurrences=occurrences-1 WHERE release_id=$1 AND year=$2 AND occurrences>1`, oldRelease, oldYear); err != nil {
			return err
		}
	}
	if newRelease > 0 && newYear >= 1850 && newYear <= 2200 {
		affectedReleases[newRelease] = true
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_release_years(release_id,year,mb_seen,occurrences) VALUES($1,$2,$3,1)
 ON CONFLICT(release_id,year) DO UPDATE SET occurrences=aiosources.mb_release_years.occurrences+1,mb_seen=EXCLUDED.mb_seen`, newRelease, newYear, gen)
		return err
	}
	return nil
}
