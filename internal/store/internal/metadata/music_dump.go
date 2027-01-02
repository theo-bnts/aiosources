package metadata

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func (s *Music) SaveMusicDumpBatch(ctx context.Context, generation int64, b music.DumpTableBatch) error {
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin music dump batch", err)
	}
	defer postgres.Rollback(tx)

	batch := &pgx.Batch{}
	for _, r := range b.Lookups {
		batch.Queue(`INSERT INTO aiosources.mb_lookups(kind,id,name) VALUES($1,$2,$3) ON CONFLICT(kind,id) DO UPDATE SET name=EXCLUDED.name`, r.Kind, r.ID, r.Name)
	}
	for _, r := range b.Languages {
		batch.Queue(`INSERT INTO aiosources.mb_lookups(kind,id,name) VALUES('language',$1,$2) ON CONFLICT(kind,id) DO UPDATE SET name=EXCLUDED.name`, r.ID, r.Code)
	}
	for _, r := range b.Artists {
		batch.Queue(`INSERT INTO aiosources.mb_artists(id,gid,name,sort_name,normalized,mb_seen) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(id) DO UPDATE SET gid=EXCLUDED.gid,name=EXCLUDED.name,sort_name=EXCLUDED.sort_name,normalized=EXCLUDED.normalized,mb_seen=EXCLUDED.mb_seen`,
			r.ID, r.GID, r.Name, r.SortName, model.NormalizeTitle(r.Name), generation)
	}
	for _, r := range b.Aliases {
		batch.Queue(`INSERT INTO aiosources.mb_aliases(entity,id,entity_id,name,normalized,locale,mb_seen) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(entity,id) DO UPDATE SET entity_id=EXCLUDED.entity_id,name=EXCLUDED.name,normalized=EXCLUDED.normalized,locale=EXCLUDED.locale,mb_seen=EXCLUDED.mb_seen`,
			r.Entity, r.ID, r.EntityID, r.Name, model.NormalizeTitle(r.Name), r.Locale, generation)
	}
	for _, r := range b.ArtistCredits {
		batch.Queue(`INSERT INTO aiosources.mb_artist_credits(id,name,normalized,mb_seen) VALUES($1,$2,$3,$4)
 ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,normalized=EXCLUDED.normalized,mb_seen=EXCLUDED.mb_seen`,
			r.ID, r.Name, model.NormalizeTitle(r.Name), generation)
	}
	for _, r := range b.CreditNames {
		batch.Queue(`INSERT INTO aiosources.mb_artist_credit_names(artist_credit,position,artist_id,name,join_phrase,mb_seen) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(artist_credit,position) DO UPDATE SET artist_id=EXCLUDED.artist_id,name=EXCLUDED.name,join_phrase=EXCLUDED.join_phrase,mb_seen=EXCLUDED.mb_seen`,
			r.ArtistCredit, r.Position, r.ArtistID, r.Name, r.JoinPhrase, generation)
	}
	for _, r := range b.ReleaseGroups {
		batch.Queue(`INSERT INTO aiosources.mb_release_groups(id,gid,name,normalized,artist_credit,primary_type,mb_seen) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(id) DO UPDATE SET gid=EXCLUDED.gid,name=EXCLUDED.name,normalized=EXCLUDED.normalized,artist_credit=EXCLUDED.artist_credit,primary_type=EXCLUDED.primary_type,mb_seen=EXCLUDED.mb_seen`,
			r.ID, r.GID, r.Name, model.NormalizeTitle(r.Name), r.ArtistCredit, r.PrimaryType, generation)
	}
	for _, r := range b.SecondaryTypes {
		batch.Queue(`INSERT INTO aiosources.mb_release_group_secondary_types(release_group_id,secondary_type_id,mb_seen) VALUES($1,$2,$3)
 ON CONFLICT(release_group_id,secondary_type_id) DO UPDATE SET mb_seen=EXCLUDED.mb_seen`, r.ReleaseGroupID, r.SecondaryTypeID, generation)
	}
	for _, r := range b.Releases {
		batch.Queue(`INSERT INTO aiosources.mb_releases(id,gid,release_group_id,name,normalized,artist_credit,status,language_id,barcode,mb_seen) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
 ON CONFLICT(id) DO UPDATE SET gid=EXCLUDED.gid,release_group_id=EXCLUDED.release_group_id,name=EXCLUDED.name,normalized=EXCLUDED.normalized,artist_credit=EXCLUDED.artist_credit,status=EXCLUDED.status,language_id=EXCLUDED.language_id,barcode=EXCLUDED.barcode,mb_seen=EXCLUDED.mb_seen`,
			r.ID, r.GID, r.ReleaseGroupID, r.Name, model.NormalizeTitle(r.Name), r.ArtistCredit, r.Status, r.LanguageID, r.Barcode, generation)
	}
	for _, r := range b.ReleaseDates {
		batch.Queue(`INSERT INTO aiosources.mb_release_years(release_id,year,mb_seen,occurrences) VALUES($1,$2,$3,1)
 ON CONFLICT(release_id,year) DO UPDATE SET mb_seen=EXCLUDED.mb_seen,
 occurrences=CASE WHEN aiosources.mb_release_years.mb_seen=EXCLUDED.mb_seen THEN aiosources.mb_release_years.occurrences+1 ELSE 1 END`, r.ReleaseID, r.Year, generation)
	}
	for _, r := range b.Labels {
		batch.Queue(`INSERT INTO aiosources.mb_labels(id,gid,name,normalized,mb_seen) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(id) DO UPDATE SET gid=EXCLUDED.gid,name=EXCLUDED.name,normalized=EXCLUDED.normalized,mb_seen=EXCLUDED.mb_seen`,
			r.ID, r.GID, r.Name, model.NormalizeTitle(r.Name), generation)
	}
	for _, r := range b.ReleaseLabels {
		batch.Queue(`INSERT INTO aiosources.mb_release_labels(id,release_id,label_id,catalog_number,catalog_normalized,mb_seen) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(id) DO UPDATE SET release_id=EXCLUDED.release_id,label_id=EXCLUDED.label_id,catalog_number=EXCLUDED.catalog_number,catalog_normalized=EXCLUDED.catalog_normalized,mb_seen=EXCLUDED.mb_seen`,
			r.ID, r.ReleaseID, r.LabelID, r.CatalogNumber, music.CatalogNumber(r.CatalogNumber), generation)
	}
	for _, r := range b.Mediums {
		batch.Queue(`INSERT INTO aiosources.mb_mediums(id,release_id,position,format_id,track_count,mb_seen) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(id) DO UPDATE SET release_id=EXCLUDED.release_id,position=EXCLUDED.position,format_id=EXCLUDED.format_id,track_count=EXCLUDED.track_count,mb_seen=EXCLUDED.mb_seen`,
			r.ID, r.ReleaseID, r.Position, r.FormatID, r.TrackCount, generation)
	}
	for _, r := range b.URLs {
		batch.Queue(`INSERT INTO aiosources.mb_urls(id,discogs_kind,discogs_id,wikidata_id,mb_seen) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(id) DO UPDATE SET discogs_kind=EXCLUDED.discogs_kind,discogs_id=EXCLUDED.discogs_id,wikidata_id=EXCLUDED.wikidata_id,mb_seen=EXCLUDED.mb_seen`,
			r.ID, r.DiscogsKind, r.DiscogsID, r.WikidataID, generation)
	}
	for _, r := range b.EntityURLs {
		batch.Queue(`INSERT INTO aiosources.mb_entity_urls(entity,link_id,entity_id,url_id,mb_seen) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(entity,link_id) DO UPDATE SET entity_id=EXCLUDED.entity_id,url_id=EXCLUDED.url_id,mb_seen=EXCLUDED.mb_seen`,
			r.Entity, r.LinkID, r.EntityID, r.URLID, generation)
	}
	for _, r := range b.Redirects {
		batch.Queue(`INSERT INTO aiosources.mb_redirects(entity,source_gid,target_id,mb_seen) VALUES($1,$2,$3,$4)
 ON CONFLICT(entity,source_gid) DO UPDATE SET target_id=EXCLUDED.target_id,mb_seen=EXCLUDED.mb_seen`,
			r.Entity, r.SourceGID, r.TargetID, generation)
	}
	for _, r := range b.CoverArts {
		batch.Queue(`INSERT INTO aiosources.mb_cover_art(id,release_id,ordering,mb_seen) VALUES($1,$2,$3,$4)
 ON CONFLICT(id) DO UPDATE SET release_id=EXCLUDED.release_id,ordering=EXCLUDED.ordering,
  is_front=CASE WHEN aiosources.mb_cover_art.mb_seen=EXCLUDED.mb_seen THEN aiosources.mb_cover_art.is_front ELSE FALSE END,
  mb_seen=EXCLUDED.mb_seen`,
			r.ID, r.ReleaseID, r.Ordering, generation)
	}
	for _, r := range b.CoverArtTypes {
		batch.Queue(`INSERT INTO aiosources.mb_cover_art(id,release_id,is_front,mb_seen) VALUES($1,0,TRUE,$2)
 ON CONFLICT(id) DO UPDATE SET is_front=TRUE,mb_seen=EXCLUDED.mb_seen`, r.CoverArtID, generation)
	}
	for _, r := range b.RGCoverArts {
		batch.Queue(`INSERT INTO aiosources.mb_rg_cover_art(release_group_id,release_id,mb_seen) VALUES($1,$2,$3)
 ON CONFLICT(release_group_id) DO UPDATE SET release_id=EXCLUDED.release_id,mb_seen=EXCLUDED.mb_seen`,
			r.ReleaseGroupID, r.ReleaseID, generation)
	}

	if err = postgres.ExecBatch(ctx, tx, batch, "save music dump batch"); err != nil {
		return err
	}
	var updated int64
	switch {
	case b.TableDone && b.Table != "":
		tag, execErr := tx.Exec(ctx, `UPDATE aiosources.mb_state SET
 position=position+$1,imported=imported+$2,skipped=skipped+$3,
 dump_tables_done=CASE WHEN $4=ANY(dump_tables_done) THEN dump_tables_done ELSE array_append(dump_tables_done,$4) END,
 dump_table='',dump_line=0
 WHERE singleton AND generation=$5`, b.Read, b.Len(), b.Skipped, b.Table, generation)
		err = execErr
		updated = tag.RowsAffected()
	case b.Table != "" && b.EndLine > 0:
		tag, execErr := tx.Exec(ctx, `UPDATE aiosources.mb_state SET
 position=position+$1,imported=imported+$2,skipped=skipped+$3,
 dump_table=$4,dump_line=$5
 WHERE singleton AND generation=$6`, b.Read, b.Len(), b.Skipped, b.Table, b.EndLine, generation)
		err = execErr
		updated = tag.RowsAffected()
	default:
		tag, execErr := tx.Exec(ctx, `UPDATE aiosources.mb_state SET
 position=position+$1,imported=imported+$2,skipped=skipped+$3
 WHERE singleton AND generation=$4`, b.Read, b.Len(), b.Skipped, generation)
		err = execErr
		updated = tag.RowsAffected()
	}
	if err != nil {
		return postgres.Wrap("advance music dump progress", err)
	}
	if updated != 1 {
		return model.ErrConflict
	}
	return postgres.Wrap("commit music dump batch", tx.Commit(ctx))
}

// PruneUnlinkedMusicURLs removes entity_url links whose url_id is not a kept
// Discogs/Wikidata URL in bounded batches so mb_entity_urls stays small after
// streaming a dump without holding a single multi-million-row transaction.
func (s *Music) pruneUnlinkedMusicURLs(ctx context.Context) error {
	const batchSize = 50000
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		tag, err := s.worker.Exec(ctx, `DELETE FROM aiosources.mb_entity_urls WHERE ctid IN (
 SELECT eu.ctid FROM aiosources.mb_entity_urls eu
 WHERE NOT EXISTS(SELECT 1 FROM aiosources.mb_urls u WHERE u.id=eu.url_id)
 LIMIT $1
)`, batchSize)
		if err != nil {
			return postgres.Wrap("prune non-external music urls", err)
		}
		if tag.RowsAffected() < batchSize {
			return nil
		}
	}
}

func (s *Music) pruneMusicDumpRows(ctx context.Context, generation int64, includeCovers bool) error {
	pool := s.worker
	pruneTables := []string{
		"mb_artists", "mb_aliases", "mb_artist_credits", "mb_artist_credit_names",
		"mb_labels", "mb_release_groups", "mb_release_group_secondary_types",
		"mb_releases", "mb_release_years", "mb_release_labels", "mb_mediums",
		"mb_urls", "mb_entity_urls", "mb_redirects",
	}
	if includeCovers {
		pruneTables = append(pruneTables, "mb_cover_art", "mb_rg_cover_art")
	} else {
		if _, err := pool.Exec(ctx, `TRUNCATE aiosources.mb_cover_art,aiosources.mb_rg_cover_art`); err != nil {
			return postgres.Wrap("clear music cover art", err)
		}
	}
	const pruneBatch = 20000
	for _, table := range pruneTables {
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			tag, err := pool.Exec(ctx, `DELETE FROM aiosources.`+table+` WHERE ctid IN (SELECT ctid FROM aiosources.`+table+` WHERE mb_seen<$1 LIMIT $2)`, generation, pruneBatch)
			if err != nil {
				return postgres.Wrap("prune "+table, err)
			}
			if tag.RowsAffected() < pruneBatch {
				break
			}
		}
	}
	return s.pruneUnlinkedMusicURLs(ctx)
}

// FinishMusicDump removes stale works and publishes the snapshot and its cursor.
func (s *Music) FinishMusicDump(ctx context.Context, generation int64, header music.DumpHeader, snapshot string, snapshotAt *time.Time, sel music.ImportSelection) error {
	pool := s.worker
	if _, err := pool.Exec(ctx, moveMergedMusicAlertsSQL); err != nil {
		return postgres.Wrap("move release alerts", err)
	}
	if err := s.pruneStaleCatalogWorks(ctx, generation, staleMusicWorksSpec); err != nil {
		return err
	}

	var wasComplete bool
	if err := pool.QueryRow(ctx, `SELECT complete FROM aiosources.mb_state WHERE singleton`).Scan(&wasComplete); err != nil {
		return postgres.Wrap("read music completion state", err)
	}
	if err := s.transact(ctx, "music torrents queue", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `WITH backfill AS (
 INSERT INTO aiosources.settings(key,value) VALUES('musicbrainz.matching.v1','1') ON CONFLICT DO NOTHING RETURNING 1
)
INSERT INTO aiosources.aio_match_queue(provider_id,source_id)
 SELECT t.provider_id,t.source_id FROM aiosources.torrents t
 WHERE (NOT $1::boolean OR EXISTS(SELECT 1 FROM backfill)) AND (
  lower(COALESCE(t.fields->>'media_type',t.fields->>'type','')) IN ('music','audio','album','flac','mp3','lossless')
  OR t.fields ?| ARRAY['musicbrainz','musicbrainz_id','mbid','musicbrainz_release_group_id','discogs','discogs_id','discogs_master_id','barcode','upc','ean','catalog_number','catno','artist','album']
  OR COALESCE(t.fields->'categories',t.fields->'category','null')::text ~ '\m(3000|3010|3040|3050|3060)\M'
  OR concat_ws(' ',t.fields->>'category_name',t.fields->>'subcategory_name') ~* '(musi[cq]|flac|lossless|albums?|mp3)'
  OR t.fields->>'title' ~* '\m(FLAC|ALAC|LOSSLESS|MP3|320\s?kbps|24bit|16bit|SACD|DSD|WEB-FLAC)\M'
	 ) ORDER BY t.provider_id,t.source_id ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`, wasComplete)
		return postgres.Wrap("queue music torrents for matching", err)
	}); err != nil {
		return err
	}

	changesThrough := snapshotAt
	if !header.Timestamp.IsZero() {
		ts := header.Timestamp
		changesThrough = &ts
	}
	tag, err := pool.Exec(ctx, `UPDATE aiosources.mb_state SET
 complete=TRUE,
 phase='idle',
 works=(SELECT count(*) FROM aiosources.aio_works WHERE media_type='music' AND musicbrainz_id<>''),
 releases=(SELECT count(*) FROM aiosources.mb_releases),
 artists=(SELECT count(*) FROM aiosources.mb_artists),
 labels=(SELECT count(*) FROM aiosources.mb_labels),
 covers=(SELECT count(*) FROM aiosources.aio_works WHERE media_type='music' AND musicbrainz_id<>'' AND poster_path<>''),
 snapshot=$1,
 snapshot_at=$2,
 replication_sequence=$3,
 schema_sequence=$4,
 last_import=now(),
 last_sync=now(),
 changes_through=COALESCE($5,now()),
 last_packet_at=NULL,
 needs_export=FALSE,
 recovery_reason='',
 schema_unsupported=FALSE,
 `+clearMusicDumpCheckpointSQL+`,
 `+catalogSettledSQL+`
 WHERE singleton AND selection=$6 AND generation=$7`, snapshot, snapshotAt, header.ReplicationSequence, header.SchemaSequence, changesThrough, sel.Key(), generation)
	if err != nil {
		return postgres.Wrap("complete music catalog import", err)
	}
	if tag.RowsAffected() != 1 {
		return model.ErrConflict
	}
	return s.queueWaitingTorrents(ctx, "music information not ready")
}
