package metadata

import (
	"cmp"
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

const musicReplicationChunkSize = 500

type musicReplicationDelta struct {
	releases int64
	artists  int64
	labels   int64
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

// StageMusicReplicationPacket applies a single dbmirror2 hourly packet to
// MusicBrainz staging tables, persists the affected release groups and deleted
// GIDs into the replication queue, and advances the replication cursor without
// locking shared metadata (aio_state).
func (s *Music) StageMusicReplicationPacket(ctx context.Context, packet music.ReplicationPacket) error {
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin music replication packet", err)
	}
	defer postgres.Rollback(tx)

	var currentSeq, gen int64
	var needsExport bool
	if err = tx.QueryRow(ctx, `SELECT replication_sequence,generation,needs_export FROM aiosources.mb_state WHERE singleton FOR UPDATE`).Scan(&currentSeq, &gen, &needsExport); err != nil {
		return err
	}
	if packet.ReplicationSequence <= currentSeq {
		return tx.Commit(ctx)
	}
	if needsExport || packet.ReplicationSequence != currentSeq+1 {
		return model.ErrConflict
	}

	repl := newMusicReplicationState(gen)
	for _, ch := range packet.Changes {
		if err = repl.applyChange(ctx, tx, ch); err != nil {
			return postgres.Wrap("apply music replication change", err)
		}
	}

	if err = repl.queueAffected(ctx, tx); err != nil {
		return postgres.Wrap("queue music replication projection", err)
	}

	var hasPending bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.mb_replication_queue) OR EXISTS(SELECT 1 FROM aiosources.mb_replication_deletes)`).Scan(&hasPending); err != nil {
		return postgres.Wrap("check pending music replication projection", err)
	}

	var ts *time.Time
	if !packet.Timestamp.IsZero() {
		t := packet.Timestamp
		ts = &t
	}
	if hasPending {
		_, err = tx.Exec(ctx, `UPDATE aiosources.mb_state SET
 phase='replication',
 replication_sequence=$1,
 schema_sequence=$2,
 releases=GREATEST(0,releases+$4),
 artists=GREATEST(0,artists+$5),
 labels=GREATEST(0,labels+$6),
 last_packet_at=now(),
 checked_at=now(),
 changes_through=COALESCE($3,now()),
 needs_export=FALSE,
 recovery_reason='',
 schema_unsupported=FALSE
 WHERE singleton`, packet.ReplicationSequence, packet.SchemaSequence, ts, repl.delta.releases, repl.delta.artists, repl.delta.labels)
	} else {
		_, err = tx.Exec(ctx, `UPDATE aiosources.mb_state SET
 phase='idle',
 replication_sequence=$1,
 schema_sequence=$2,
 releases=GREATEST(0,releases+$4),
 artists=GREATEST(0,artists+$5),
 labels=GREATEST(0,labels+$6),
 last_sync=now(),
 last_packet_at=now(),
 checked_at=now(),
 changes_through=COALESCE($3,now()),
 needs_export=FALSE,
 recovery_reason='',
 schema_unsupported=FALSE,
 `+catalogSettledSQL+`
 WHERE singleton`, packet.ReplicationSequence, packet.SchemaSequence, ts, repl.delta.releases, repl.delta.artists, repl.delta.labels)
	}
	if err != nil {
		return postgres.Wrap("advance music replication cursor", err)
	}
	return postgres.Wrap("commit music replication packet", tx.Commit(ctx))
}

// ProjectMusicReplication drains pending replication updates and deletions in
// bounded chunks, reading staging rows outside transactions before locking
// shared metadata so memory and lock durations match ProjectMusicCatalog.
func (s *Music) ProjectMusicReplication(ctx context.Context, sel music.ImportSelection, onChunk func(int64)) (int, error) {
	var gen int64
	if err := s.worker.QueryRow(ctx, `SELECT generation FROM aiosources.mb_state WHERE singleton`).Scan(&gen); err != nil {
		return 0, postgres.Wrap("read music generation", err)
	}

	projected := 0
	worked := false

	for {
		if err := ctx.Err(); err != nil {
			return projected, err
		}
		chunk, err := s.nextMusicReplicationChunk(ctx, musicReplicationChunkSize)
		if err != nil {
			return projected, err
		}
		if len(chunk) == 0 {
			break
		}
		worked = true
		// Read and assemble the projection chunk before acquiring aio_state FOR UPDATE
		// so heavy staging joins never block matching or other metadata writers.
		ordered, err := readProjectedMusicChunk(ctx, s.worker, sel.IncludeCovers, chunk)
		if err != nil {
			return projected, err
		}
		tx, err := s.worker.Begin(ctx)
		if err != nil {
			return projected, postgres.Wrap("begin music replication projection", err)
		}
		_, _, _, wd, cd, err := writeProjectedMusicTx(ctx, tx, gen, sel, ordered, true)
		if err != nil {
			postgres.Rollback(tx)
			return projected, err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM aiosources.mb_replication_queue WHERE release_group_id=ANY($1::int[])`, chunk); err != nil {
			postgres.Rollback(tx)
			return projected, postgres.Wrap("acknowledge music replication chunk", err)
		}
		if wd != 0 || cd != 0 {
			if _, err = tx.Exec(ctx, `UPDATE aiosources.mb_state SET works=GREATEST(0,works+$1),covers=GREATEST(0,covers+$2) WHERE singleton AND generation=$3`, wd, cd, gen); err != nil {
				postgres.Rollback(tx)
				return projected, postgres.Wrap("update music catalog counts", err)
			}
		}
		if err = tx.Commit(ctx); err != nil {
			return projected, postgres.Wrap("commit music replication chunk", err)
		}
		projected += len(chunk)
		if onChunk != nil {
			onChunk(int64(len(chunk)))
		}
	}

	for {
		if err := ctx.Err(); err != nil {
			return projected, err
		}
		gids, err := s.nextMusicReplicationDeletes(ctx, musicReplicationChunkSize)
		if err != nil {
			return projected, err
		}
		if len(gids) == 0 {
			break
		}
		worked = true
		if err = s.applyMusicReplicationDeletes(ctx, gen, gids); err != nil {
			return projected, err
		}
	}

	if worked {
		_, err := s.worker.Exec(ctx, `UPDATE aiosources.mb_state SET
 phase='idle',
 last_sync=now(),
 checked_at=now(),
 `+catalogSettledSQL+`
 WHERE singleton AND generation=$1
  AND NOT EXISTS(SELECT 1 FROM aiosources.mb_replication_queue)
  AND NOT EXISTS(SELECT 1 FROM aiosources.mb_replication_deletes)`, gen)
		if err != nil {
			return projected, postgres.Wrap("settle music replication state", err)
		}
	}
	return projected, nil
}

func (s *Music) nextMusicReplicationChunk(ctx context.Context, limit int) ([]int, error) {
	rows, err := s.worker.Query(ctx, `SELECT release_group_id FROM aiosources.mb_replication_queue ORDER BY release_group_id LIMIT $1`, limit)
	if err != nil {
		return nil, postgres.Wrap("scan music replication queue", err)
	}
	chunk := make([]int, 0, limit)
	for rows.Next() {
		var id int
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		chunk = append(chunk, id)
	}
	err = rows.Err()
	rows.Close()
	return chunk, err
}

func (s *Music) nextMusicReplicationDeletes(ctx context.Context, limit int) ([]string, error) {
	rows, err := s.worker.Query(ctx, `SELECT gid FROM aiosources.mb_replication_deletes ORDER BY gid LIMIT $1`, limit)
	if err != nil {
		return nil, postgres.Wrap("scan music replication deletions", err)
	}
	gids := make([]string, 0, limit)
	for rows.Next() {
		var gid string
		if err = rows.Scan(&gid); err != nil {
			rows.Close()
			return nil, err
		}
		gids = append(gids, gid)
	}
	err = rows.Err()
	rows.Close()
	return gids, err
}

func (s *Music) applyMusicReplicationDeletes(ctx context.Context, gen int64, gids []string) error {
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin music replication deletions", err)
	}
	defer postgres.Rollback(tx)

	// Retire only GIDs that were not recreated by a subsequent change.
	rows, err := tx.Query(ctx, `SELECT d.gid FROM unnest($1::text[]) AS d(gid)
 WHERE NOT EXISTS(SELECT 1 FROM aiosources.mb_release_groups rg WHERE rg.gid=d.gid)
 ORDER BY d.gid`, gids)
	if err != nil {
		return postgres.Wrap("filter music replication deletions", err)
	}
	var retire []string
	for rows.Next() {
		var gid string
		if err = rows.Scan(&gid); err != nil {
			rows.Close()
			return err
		}
		retire = append(retire, gid)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}

	if len(retire) > 0 {
		// Acquire aio_state FOR UPDATE before touching release_alerts or
		// aio_works so replication deletions follow the global lock order.
		if _, err = tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE`); err != nil {
			return postgres.Wrap("lock shared metadata for music deletions", err)
		}
		if _, err = tx.Exec(ctx, moveMergedMusicAlertsSQL); err != nil {
			return postgres.Wrap("move release alerts", err)
		}
		delWorks, delCovers, err := deleteMusicWorksByGIDs(ctx, tx, retire)
		if err != nil {
			return err
		}
		if delWorks != 0 || delCovers != 0 {
			if _, err = tx.Exec(ctx, `UPDATE aiosources.mb_state SET works=GREATEST(0,works-$1),covers=GREATEST(0,covers-$2) WHERE singleton AND generation=$3`, delWorks, delCovers, gen); err != nil {
				return postgres.Wrap("update music deletion counts", err)
			}
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.mb_replication_deletes WHERE gid=ANY($1::text[])`, gids); err != nil {
		return postgres.Wrap("acknowledge music replication deletions", err)
	}
	return postgres.Wrap("commit music replication deletions", tx.Commit(ctx))
}

func sortedMapKeys[T cmp.Ordered](m map[T]bool) []T {
	if len(m) == 0 {
		return nil
	}
	out := make([]T, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// queueAffected expands entity changes into release group IDs directly inside
// PostgreSQL so a wide change never materializes hundreds of thousands of IDs
// or projected rows in Go memory.
func (r *musicReplicationState) queueAffected(ctx context.Context, tx pgx.Tx) error {
	if ids := sortedMapKeys(r.affectedRGs); len(ids) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_replication_queue(release_group_id)
 SELECT unnest($1::int[]) ON CONFLICT DO NOTHING`, ids); err != nil {
			return err
		}
	}
	if ids := sortedMapKeys(r.affectedReleases); len(ids) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_replication_queue(release_group_id)
 SELECT DISTINCT r.release_group_id FROM aiosources.mb_releases r
 WHERE r.id=ANY($1::int[]) ON CONFLICT DO NOTHING`, ids); err != nil {
			return err
		}
	}
	if ids := sortedMapKeys(r.affectedCredits); len(ids) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_replication_queue(release_group_id)
 SELECT DISTINCT rg.id FROM aiosources.mb_release_groups rg
 WHERE rg.artist_credit=ANY($1::int[]) ON CONFLICT DO NOTHING`, ids); err != nil {
			return err
		}
	}
	if ids := sortedMapKeys(r.affectedArtists); len(ids) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_replication_queue(release_group_id)
 SELECT DISTINCT rg.id FROM aiosources.mb_artist_credit_names acn
 JOIN aiosources.mb_release_groups rg ON rg.artist_credit=acn.artist_credit
 WHERE acn.artist_id=ANY($1::int[]) ON CONFLICT DO NOTHING`, ids); err != nil {
			return err
		}
	}
	if ids := sortedMapKeys(r.affectedLabels); len(ids) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_replication_queue(release_group_id)
 SELECT DISTINCT r.release_group_id FROM aiosources.mb_release_labels rl
 JOIN aiosources.mb_releases r ON r.id=rl.release_id
 WHERE rl.label_id>0 AND rl.label_id=ANY($1::int[]) ON CONFLICT DO NOTHING`, ids); err != nil {
			return err
		}
	}
	if ids := sortedMapKeys(r.affectedURLs); len(ids) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_replication_queue(release_group_id)
 SELECT DISTINCT eu.entity_id FROM aiosources.mb_entity_urls eu
 WHERE eu.entity='release_group' AND eu.url_id=ANY($1::int[]) ON CONFLICT DO NOTHING`, ids); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_replication_queue(release_group_id)
 SELECT DISTINCT r.release_group_id FROM aiosources.mb_entity_urls eu
 JOIN aiosources.mb_releases r ON r.id=eu.entity_id
 WHERE eu.entity='release' AND eu.url_id=ANY($1::int[]) ON CONFLICT DO NOTHING`, ids); err != nil {
			return err
		}
	}
	if gids := sortedMapKeys(r.deletedRGGIDs); len(gids) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_replication_deletes(gid)
 SELECT unnest($1::text[]) ON CONFLICT DO NOTHING`, gids); err != nil {
			return err
		}
	}
	return nil
}

func hasOldData(ch music.ReplicationChange) bool {
	return ch.Op == "u" && ch.OldData != nil
}

func musicLanguageCode(row map[string]any) string {
	iso3 := music.JSONString(row, "iso_code_3")
	if iso3 == "" {
		iso3 = music.JSONString(row, "iso_code_2t")
	}
	return music.NormalizeLanguage(music.JSONString(row, "iso_code_1"), iso3)
}

func musicExternalURL(row map[string]any) (dKind, dID, wd string) {
	rawURL := music.JSONString(row, "url")
	dKind, dID = music.DiscogsURL(rawURL)
	wd = music.WikidataURL(rawURL)
	return dKind, dID, wd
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
		code := musicLanguageCode(row)
		if hasOldData(ch) && musicLanguageCode(ch.OldData) == code {
			return nil
		}
		if code != "" {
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
	if hasOldData(ch) && music.JSONString(ch.OldData, "name") == name {
		return nil
	}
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
		if ch.Op == "d" {
			r.affectedArtists[id] = true
			tag, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_artists WHERE id=$1`, id)
			if err == nil {
				r.delta.artists -= tag.RowsAffected()
			}
			return err
		}
		gid := music.MBID(music.JSONString(row, "gid"))
		name := music.JSONString(row, "name")
		sortName := music.JSONString(row, "sort_name")
		if gid == "" || name == "" {
			return nil
		}
		nameChanged := true
		if hasOldData(ch) {
			oldGID := music.MBID(music.JSONString(ch.OldData, "gid"))
			oldName := music.JSONString(ch.OldData, "name")
			oldSort := music.JSONString(ch.OldData, "sort_name")
			if oldGID == gid && oldName == name && oldSort == sortName {
				return nil
			}
			nameChanged = oldName != name
		}
		if nameChanged {
			r.affectedArtists[id] = true
		}
		var inserted bool
		err := tx.QueryRow(ctx, `INSERT INTO aiosources.mb_artists(id,gid,name,sort_name,normalized,mb_seen) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(id) DO UPDATE SET gid=EXCLUDED.gid,name=EXCLUDED.name,sort_name=EXCLUDED.sort_name,normalized=EXCLUDED.normalized,mb_seen=EXCLUDED.mb_seen
 RETURNING (xmax = 0)`,
			id, gid, name, sortName, model.NormalizeTitle(name), r.gen).Scan(&inserted)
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
		if ch.Op == "d" {
			r.markAffectedAliasEntity(entity, entityID)
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_aliases WHERE entity=$1 AND id=$2`, entity, id)
			return err
		}
		name := music.JSONString(row, "name")
		locale := music.JSONString(row, "locale")
		if name == "" {
			return nil
		}
		if hasOldData(ch) {
			oldEntityID, _ := music.JSONInt(ch.OldData, entity)
			oldName := music.JSONString(ch.OldData, "name")
			oldLocale := music.JSONString(ch.OldData, "locale")
			if oldEntityID == entityID && oldName == name && oldLocale == locale {
				return nil
			}
			if oldEntityID != entityID || oldName != name {
				r.markAffectedAliasEntity(entity, entityID)
				if oldEntityID > 0 && oldEntityID != entityID {
					r.markAffectedAliasEntity(entity, oldEntityID)
				}
			}
		} else {
			r.markAffectedAliasEntity(entity, entityID)
		}
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_aliases(entity,id,entity_id,name,normalized,locale,mb_seen) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(entity,id) DO UPDATE SET entity_id=EXCLUDED.entity_id,name=EXCLUDED.name,normalized=EXCLUDED.normalized,locale=EXCLUDED.locale,mb_seen=EXCLUDED.mb_seen`,
			entity, id, entityID, name, model.NormalizeTitle(name), locale, r.gen)
		return err

	case "artist_credit":
		id, ok := music.JSONInt(row, "id")
		if !ok {
			return nil
		}
		if ch.Op == "d" {
			r.affectedCredits[id] = true
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_artist_credits WHERE id=$1`, id)
			return err
		}
		name := music.JSONString(row, "name")
		if name == "" {
			return nil
		}
		// MusicBrainz updates artist_credit.ref_count whenever any release or
		// recording references the credit. Skip updates that leave name intact
		// so high-fanout credits such as Various Artists are not re-projected.
		if hasOldData(ch) && music.JSONString(ch.OldData, "name") == name {
			return nil
		}
		r.affectedCredits[id] = true
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_artist_credits(id,name,normalized,mb_seen) VALUES($1,$2,$3,$4)
 ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,normalized=EXCLUDED.normalized,mb_seen=EXCLUDED.mb_seen`, id, name, model.NormalizeTitle(name), r.gen)
		return err

	case "artist_credit_name":
		ac, ok := music.JSONInt(row, "artist_credit")
		pos, ok2 := music.JSONInt(row, "position")
		if !ok || !ok2 {
			return nil
		}
		if ch.Op == "d" {
			r.affectedCredits[ac] = true
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_artist_credit_names WHERE artist_credit=$1 AND position=$2`, ac, pos)
			return err
		}
		artistID, ok3 := music.JSONInt(row, "artist")
		if !ok3 {
			return nil
		}
		name := music.JSONString(row, "name")
		joinPhrase := music.JSONString(row, "join_phrase")
		if hasOldData(ch) {
			oldAC, _ := music.JSONInt(ch.OldData, "artist_credit")
			oldPos, _ := music.JSONInt(ch.OldData, "position")
			oldArtist, _ := music.JSONInt(ch.OldData, "artist")
			oldName := music.JSONString(ch.OldData, "name")
			oldJoin := music.JSONString(ch.OldData, "join_phrase")
			if oldAC == ac && oldPos == pos && oldArtist == artistID && oldName == name && oldJoin == joinPhrase {
				return nil
			}
			if oldAC > 0 && (oldAC != ac || oldPos != pos) {
				if _, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_artist_credit_names WHERE artist_credit=$1 AND position=$2`, oldAC, oldPos); err != nil {
					return err
				}
				r.affectedCredits[oldAC] = true
			}
		}
		r.affectedCredits[ac] = true
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_artist_credit_names(artist_credit,position,artist_id,name,join_phrase,mb_seen) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(artist_credit,position) DO UPDATE SET artist_id=EXCLUDED.artist_id,name=EXCLUDED.name,join_phrase=EXCLUDED.join_phrase,mb_seen=EXCLUDED.mb_seen`,
			ac, pos, artistID, name, joinPhrase, r.gen)
		return err

	case "label":
		id, ok := music.JSONInt(row, "id")
		if !ok {
			return nil
		}
		if ch.Op == "d" {
			r.affectedLabels[id] = true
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
		nameChanged := true
		if hasOldData(ch) {
			oldGID := music.MBID(music.JSONString(ch.OldData, "gid"))
			oldName := music.JSONString(ch.OldData, "name")
			if oldGID == gid && oldName == name {
				return nil
			}
			nameChanged = oldName != name
		}
		if nameChanged {
			r.affectedLabels[id] = true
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
		gid := music.MBID(music.JSONString(row, "gid"))
		name := music.JSONString(row, "name")
		ac, _ := music.JSONInt(row, "artist_credit")
		pt, _ := music.JSONInt(row, "type")
		if gid == "" || name == "" {
			return nil
		}
		if hasOldData(ch) {
			oldGID := music.MBID(music.JSONString(ch.OldData, "gid"))
			oldName := music.JSONString(ch.OldData, "name")
			oldAC, _ := music.JSONInt(ch.OldData, "artist_credit")
			oldPT, _ := music.JSONInt(ch.OldData, "type")
			if oldGID == gid && oldName == name && oldAC == ac && oldPT == pt {
				return nil
			}
		}
		delete(r.deletedRGGIDs, gid)
		r.affectedRGs[id] = true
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
		if ch.Op == "d" {
			r.affectedRGs[rgID] = true
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_release_group_secondary_types WHERE release_group_id=$1 AND secondary_type_id=$2`, rgID, secID)
			return err
		}
		if hasOldData(ch) {
			oldRG, _ := music.JSONInt(ch.OldData, "release_group")
			oldSec, _ := music.JSONInt(ch.OldData, "secondary_type")
			if oldRG == rgID && oldSec == secID {
				return nil
			}
			if oldRG > 0 && (oldRG != rgID || oldSec != secID) {
				if _, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_release_group_secondary_types WHERE release_group_id=$1 AND secondary_type_id=$2`, oldRG, oldSec); err != nil {
					return err
				}
				r.affectedRGs[oldRG] = true
			}
		}
		r.affectedRGs[rgID] = true
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_release_group_secondary_types(release_group_id,secondary_type_id,mb_seen) VALUES($1,$2,$3)
 ON CONFLICT(release_group_id,secondary_type_id) DO UPDATE SET mb_seen=EXCLUDED.mb_seen`, rgID, secID, r.gen)
		return err

	case "release":
		id, ok := music.JSONInt(row, "id")
		if !ok {
			return nil
		}
		if ch.Op == "d" {
			if oldRG, okOld := music.JSONInt(ch.OldData, "release_group"); okOld {
				r.affectedRGs[oldRG] = true
			}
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
		barcode := music.Barcode(music.JSONString(row, "barcode"))
		if gid == "" || name == "" || !okRG {
			return nil
		}
		if hasOldData(ch) {
			oldGID := music.MBID(music.JSONString(ch.OldData, "gid"))
			oldName := music.JSONString(ch.OldData, "name")
			oldRG, _ := music.JSONInt(ch.OldData, "release_group")
			oldAC, _ := music.JSONInt(ch.OldData, "artist_credit")
			oldStatus, _ := music.JSONInt(ch.OldData, "status")
			oldLang, _ := music.JSONInt(ch.OldData, "language")
			oldBarcode := music.Barcode(music.JSONString(ch.OldData, "barcode"))
			if oldGID == gid && oldName == name && oldRG == rgID && oldAC == ac && oldStatus == status && oldLang == langID && oldBarcode == barcode {
				return nil
			}
			if oldRG > 0 {
				r.affectedRGs[oldRG] = true
			}
		}
		r.affectedRGs[rgID] = true
		var inserted bool
		err := tx.QueryRow(ctx, `INSERT INTO aiosources.mb_releases(id,gid,release_group_id,name,normalized,artist_credit,status,language_id,barcode,mb_seen) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
 ON CONFLICT(id) DO UPDATE SET gid=EXCLUDED.gid,release_group_id=EXCLUDED.release_group_id,name=EXCLUDED.name,normalized=EXCLUDED.normalized,artist_credit=EXCLUDED.artist_credit,status=EXCLUDED.status,language_id=EXCLUDED.language_id,barcode=EXCLUDED.barcode,mb_seen=EXCLUDED.mb_seen
 RETURNING (xmax = 0)`,
			id, gid, rgID, name, model.NormalizeTitle(name), ac, status, langID, barcode, r.gen).Scan(&inserted)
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
		if ch.Op == "d" {
			r.affectedReleases[relID] = true
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_release_labels WHERE id=$1`, id)
			return err
		}
		labelID, _ := music.JSONInt(row, "label")
		catNo := music.JSONString(row, "catalog_number")
		if hasOldData(ch) {
			oldRel, _ := music.JSONInt(ch.OldData, "release")
			oldLabel, _ := music.JSONInt(ch.OldData, "label")
			oldCat := music.JSONString(ch.OldData, "catalog_number")
			if oldRel == relID && oldLabel == labelID && oldCat == catNo {
				return nil
			}
			if oldRel > 0 && oldRel != relID {
				r.affectedReleases[oldRel] = true
			}
		}
		r.affectedReleases[relID] = true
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
		if ch.Op == "d" {
			r.affectedReleases[relID] = true
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_mediums WHERE id=$1`, id)
			return err
		}
		pos, _ := music.JSONInt(row, "position")
		fmtID, _ := music.JSONInt(row, "format")
		rawTracks, _ := music.JSONInt(row, "track_count")
		tracks := max(0, rawTracks)
		if hasOldData(ch) {
			oldRel, _ := music.JSONInt(ch.OldData, "release")
			oldPos, _ := music.JSONInt(ch.OldData, "position")
			oldFmt, _ := music.JSONInt(ch.OldData, "format")
			oldRawTracks, _ := music.JSONInt(ch.OldData, "track_count")
			if oldRel == relID && oldPos == pos && oldFmt == fmtID && max(0, oldRawTracks) == tracks {
				return nil
			}
			if oldRel > 0 && oldRel != relID {
				r.affectedReleases[oldRel] = true
			}
		}
		r.affectedReleases[relID] = true
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_mediums(id,release_id,position,format_id,track_count,mb_seen) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(id) DO UPDATE SET release_id=EXCLUDED.release_id,position=EXCLUDED.position,format_id=EXCLUDED.format_id,track_count=EXCLUDED.track_count,mb_seen=EXCLUDED.mb_seen`,
			id, relID, pos, fmtID, tracks, r.gen)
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
		if ch.Op == "d" {
			tag, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_urls WHERE id=$1`, id)
			if err == nil && tag.RowsAffected() > 0 {
				r.affectedURLs[id] = true
			}
			return err
		}
		dKind, dID, wd := musicExternalURL(row)
		if hasOldData(ch) {
			oldKind, oldDID, oldWD := musicExternalURL(ch.OldData)
			if oldKind == dKind && oldDID == dID && oldWD == wd {
				return nil
			}
		}
		if dID == "" && wd == "" {
			if ch.Op == "i" {
				return nil
			}
			tag, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_urls WHERE id=$1`, id)
			if err == nil && tag.RowsAffected() > 0 {
				r.affectedURLs[id] = true
			}
			return err
		}
		r.affectedURLs[id] = true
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
		if ch.Op == "d" {
			tag, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_entity_urls WHERE entity=$1 AND link_id=$2`, entity, linkID)
			if err == nil && tag.RowsAffected() > 0 {
				r.markAffectedURLEntity(entity, entityID)
			}
			return err
		}
		oldEntityID := 0
		if hasOldData(ch) {
			oldEntityID, _ = music.JSONInt(ch.OldData, "entity0")
			oldURLID, _ := music.JSONInt(ch.OldData, "entity1")
			if oldEntityID == entityID && oldURLID == urlID {
				return nil
			}
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.mb_urls WHERE id=$1)`, urlID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			tag, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_entity_urls WHERE entity=$1 AND link_id=$2`, entity, linkID)
			if err == nil && tag.RowsAffected() > 0 {
				r.markAffectedURLEntity(entity, entityID)
				if oldEntityID > 0 && oldEntityID != entityID {
					r.markAffectedURLEntity(entity, oldEntityID)
				}
			}
			return err
		}
		r.markAffectedURLEntity(entity, entityID)
		if oldEntityID > 0 && oldEntityID != entityID {
			r.markAffectedURLEntity(entity, oldEntityID)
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
		if hasOldData(ch) {
			oldGID := music.MBID(music.JSONString(ch.OldData, "gid"))
			oldTarget, _ := music.JSONInt(ch.OldData, "new_id")
			if oldGID == gid && oldTarget == target {
				return nil
			}
			if oldGID != "" && oldGID != gid {
				if _, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_redirects WHERE entity=$1 AND source_gid=$2`, entity, oldGID); err != nil {
					return err
				}
			}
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
		if ch.Op == "d" {
			r.affectedReleases[relID] = true
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_cover_art WHERE id=$1`, id)
			return err
		}
		ordering, _ := music.JSONInt(row, "ordering")
		if hasOldData(ch) {
			oldRel, _ := music.JSONInt(ch.OldData, "release")
			oldOrd, _ := music.JSONInt(ch.OldData, "ordering")
			if oldRel == relID && oldOrd == ordering {
				return nil
			}
			if oldRel != relID {
				r.affectedReleases[relID] = true
				if oldRel > 0 {
					r.affectedReleases[oldRel] = true
				}
			}
		} else {
			r.affectedReleases[relID] = true
		}
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_cover_art(id,release_id,ordering,mb_seen) VALUES($1,$2,$3,$4)
 ON CONFLICT(id) DO UPDATE SET release_id=EXCLUDED.release_id,ordering=EXCLUDED.ordering,mb_seen=EXCLUDED.mb_seen`, id, relID, ordering, r.gen)
		return err

	case "cover_art_type":
		id, ok := music.JSONInt64(row, "id")
		if !ok {
			return nil
		}
		oldTypeID, hasOldType := music.JSONInt(ch.OldData, "type_id")
		newTypeID, hasNewType := music.JSONInt(ch.NewData, "type_id")
		if hasOldData(ch) && hasOldType && hasNewType && oldTypeID == newTypeID {
			return nil
		}
		removingFront := (ch.Op == "d" && oldTypeID == 1) || (ch.Op == "u" && oldTypeID == 1 && newTypeID != 1)
		addingFront := ch.Op != "d" && newTypeID == 1
		if !removingFront && !addingFront {
			return nil
		}
		var relID int
		if err := tx.QueryRow(ctx, `SELECT release_id FROM aiosources.mb_cover_art WHERE id=$1`, id).Scan(&relID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		} else if err == nil && relID > 0 {
			r.affectedReleases[relID] = true
		}
		if removingFront {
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
		if ch.Op == "d" {
			r.affectedRGs[rgID] = true
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_rg_cover_art WHERE release_group_id=$1`, rgID)
			return err
		}
		if hasOldData(ch) {
			oldRG, _ := music.JSONInt(ch.OldData, "release_group")
			oldRel, _ := music.JSONInt(ch.OldData, "release")
			if oldRG == rgID && oldRel == relID {
				return nil
			}
			if oldRG > 0 && oldRG != rgID {
				if _, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_rg_cover_art WHERE release_group_id=$1`, oldRG); err != nil {
					return err
				}
				r.affectedRGs[oldRG] = true
			}
		}
		r.affectedRGs[rgID] = true
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.mb_rg_cover_art(release_group_id,release_id,mb_seen) VALUES($1,$2,$3)
 ON CONFLICT(release_group_id) DO UPDATE SET release_id=EXCLUDED.release_id,mb_seen=EXCLUDED.mb_seen`, rgID, relID, r.gen)
		return err
	}
	return nil
}

// markAffectedAliasEntity marks only entity types whose aliases are projected
// into aio_works (label aliases are stored in mb_aliases only).
func (r *musicReplicationState) markAffectedAliasEntity(entity string, entityID int) {
	switch entity {
	case "artist":
		r.affectedArtists[entityID] = true
	case "release_group":
		r.affectedRGs[entityID] = true
	case "release":
		r.affectedReleases[entityID] = true
	}
}

// markAffectedURLEntity marks only entity types whose external URLs are
// projected into aio_works (artist URLs are not projected onto release groups).
func (r *musicReplicationState) markAffectedURLEntity(entity string, entityID int) {
	switch entity {
	case "release_group":
		r.affectedRGs[entityID] = true
	case "release":
		r.affectedReleases[entityID] = true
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
