package store

import (
	"context"
	"slices"

	"github.com/theo-bnts/aiosources/internal/store/internal/metadata"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/software"
	"github.com/theo-bnts/aiosources/internal/store/internal/catalog"
	"github.com/theo-bnts/aiosources/internal/store/internal/operations"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// Capture relationships before deleting metadata. Availability belongs to a
// hash, not a source occurrence or a metadata provider, so every copy of a
// selected hash must be invalidated without clearing unrelated observations.
func (s *Store) resetInformation(ctx context.Context, scope string) (err error) {
	defer func() { err = postgres.BusyOnLockTimeout(err) }()
	types, services, resources := []string{"book"}, []string{"openlibrary"}, []string{"book", "ebook", "audiobook", "openlibrary"}
	if scope == "videos" || scope == "metadata" {
		videoResources := []string{"movie", "tv", "series", "anime", "imdb", "tmdb", "tvdb", "mal", "kitsu", "anilist"}
		if scope == "videos" {
			types, services, resources = []string{"movie", "tv"}, []string{"tmdb"}, videoResources
		} else {
			types, services, resources = append(types, "movie", "tv"), append(services, "tmdb"), append(resources, videoResources...)
		}
	} else if scope == "games" {
		types, services, resources = []string{"game"}, []string{"igdb"}, []string{"game", "igdb"}
	} else if scope == "software" {
		types, services, resources = []string{"software"}, []string{"software"}, []string{"software"}
	} else if scope == "music" {
		types, services, resources = []string{"music"}, []string{"musicbrainz"}, []string{"music", "musicbrainz"}
	} else if scope != "books" {
		return model.ErrInvalid
	}
	if scope == "metadata" {
		types = append(types, "game", "software", "music")
		services = append(services, "igdb", "software", "musicbrainz")
		resources = append(resources, "game", "igdb", "software", "music", "musicbrainz")
	}
	tx, err := s.workerPool().Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin information reset", err)
	}
	defer postgres.Rollback(tx)
	if err = limitResetLockWait(ctx, tx); err != nil {
		return err
	}
	// Retention takes this fence before catalog publication and metadata locks.
	if err = postgres.LockHistoryCleanup(ctx, tx, "lock information reset"); err != nil {
		return err
	}
	if err = postgres.JoinCatalogPolicy(ctx, tx); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE;
SELECT cache_generation FROM aiosources.aio_cache_state WHERE singleton FOR UPDATE;
SELECT aiosources.lock_catalog_entity_writes();
CREATE TEMP TABLE reset_information_records(provider_id TEXT,source_id TEXT,occurrence_id TEXT,hash TEXT,PRIMARY KEY(provider_id,source_id)) ON COMMIT DROP;
CREATE TEMP TABLE reset_information_candidates(provider_id TEXT,source_id TEXT,PRIMARY KEY(provider_id,source_id)) ON COMMIT DROP;
CREATE TEMP TABLE reset_information_hashes(hash TEXT PRIMARY KEY) ON COMMIT DROP;
CREATE TEMP TABLE reset_information_operations(id TEXT PRIMARY KEY) ON COMMIT DROP;`); err != nil {
		return postgres.Wrap("lock information reset", err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO reset_information_records
SELECT t.provider_id,t.source_id,t.occurrence_id,t.search_info_hash
FROM aiosources.torrents t LEFT JOIN aiosources.aio_matches m USING(provider_id,source_id)
LEFT JOIN aiosources.aio_works w ON w.id=m.work_id LEFT JOIN aiosources.aio_match_reviews r USING(provider_id,source_id)
WHERE w.media_type=ANY($1::text[]) OR (r.active AND r.media_type=ANY($1::text[]));
`, types); err != nil {
		return postgres.Wrap("select related identifications", err)
	}
	// Include undecided automatic results and explicit exclusions, even if no
	// work remains attached. Reuse the identification classifier; do not infer a
	// book from an unrelated numeric source category or copy source payloads.
	if _, err = tx.Exec(ctx, `INSERT INTO reset_information_candidates
SELECT t.provider_id,t.source_id FROM (
 SELECT hash FROM aiosources.aio_availability UNION SELECT hash FROM aiosources.aio_shared_availability
 UNION SELECT hash FROM aiosources.aio_tracker_seeders UNION SELECT hash FROM aiosources.aio_preparations
) cached JOIN aiosources.torrents t ON t.search_info_hash=cached.hash
UNION SELECT provider_id,source_id FROM aiosources.aio_match_reviews WHERE media_type=''
UNION SELECT provider_id,source_id FROM aiosources.aio_matches WHERE work_id IS NULL
ON CONFLICT DO NOTHING`); err != nil {
		return postgres.Wrap("select related cache observations", err)
	}
	// Typed decisions were handled above. Only unresolved source records need
	// bibliographic parsing; do not reread every already identified video when
	// removing books (or every identified book when removing videos).
	if _, err = tx.Exec(ctx, `DELETE FROM reset_information_candidates c WHERE
 EXISTS(SELECT 1 FROM aiosources.aio_matches m JOIN aiosources.aio_works w ON w.id=m.work_id WHERE m.provider_id=c.provider_id AND m.source_id=c.source_id)
 OR EXISTS(SELECT 1 FROM aiosources.aio_match_reviews r WHERE r.provider_id=c.provider_id AND r.source_id=c.source_id AND r.active AND r.media_type<>'');
 ANALYZE reset_information_candidates;`); err != nil {
		return postgres.Wrap("prepare unresolved information records", err)
	}
	if err = selectResetInformationRecords(ctx, tx, types); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `ANALYZE reset_information_records;`); err != nil {
		return postgres.Wrap("analyze related cache records", err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO reset_information_hashes
SELECT hash FROM reset_information_records WHERE hash IS NOT NULL
UNION SELECT unnest(hashes) FROM aiosources.aio_resources WHERE split_part(resource,':',1)=ANY($1::text[])
ON CONFLICT DO NOTHING`, resources); err != nil {
		return postgres.Wrap("select related cache hashes", err)
	}
	if _, err = tx.Exec(ctx, `ANALYZE reset_information_hashes;`); err != nil {
		return postgres.Wrap("analyze related cache hashes", err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO reset_information_operations
SELECT r.id FROM aiosources.operation_runs r WHERE (r.kind='metadata' AND r.service=ANY($1::text[]))
OR (r.kind IN ('cache','download') AND split_part(r.resource,':',1)=ANY($2::text[]))
OR EXISTS(SELECT 1 FROM aiosources.operation_downloads d WHERE d.run_id=r.id AND (
 EXISTS(SELECT 1 FROM aiosources.aio_works w WHERE w.id=d.work_id AND w.media_type=ANY($3::text[]))
 OR d.input->>'occurrence_id' IN(SELECT occurrence_id FROM reset_information_records)))
OR ($4 AND r.kind='matching')`, services, resources, types, scope == "metadata"); err != nil {
		return postgres.Wrap("select related operation history", err)
	}
	// A live preparation owns its operation's advisory lock. Refuse the entire
	// reset before deleting anything, rather than lose its continuation or events.
	rows, err := tx.Query(ctx, `SELECT DISTINCT r.lock_key FROM aiosources.operation_runs r
JOIN reset_information_operations selected ON selected.id=r.id
WHERE r.kind IN ('cache','download') ORDER BY r.lock_key`)
	if err != nil {
		return postgres.Wrap("read related operation locks", err)
	}
	keys := []int64{}
	for rows.Next() {
		var key int64
		if err = rows.Scan(&key); err != nil {
			rows.Close()
			return postgres.Wrap("read related operation locks", err)
		}
		keys = append(keys, key)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return postgres.Wrap("read related operation locks", err)
	}
	if err = operations.TryLockKeys(ctx, tx, keys, "lock related operation"); err != nil {
		return err
	}
	queries := []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM aiosources.activity_logs WHERE service=ANY($1::text[]) OR run_id IN(SELECT id FROM reset_information_operations)`, []any{services}},
		{`DELETE FROM aiosources.operation_events WHERE run_id IN(SELECT id FROM reset_information_operations)`, nil},
		{`DELETE FROM aiosources.operation_runs WHERE id IN(SELECT id FROM reset_information_operations)`, nil},
		{`DELETE FROM aiosources.aio_availability WHERE hash IN(SELECT hash FROM reset_information_hashes)`, nil},
		{`DELETE FROM aiosources.aio_shared_availability WHERE hash IN(SELECT hash FROM reset_information_hashes)`, nil},
		{`DELETE FROM aiosources.aio_tracker_seeders WHERE hash IN(SELECT hash FROM reset_information_hashes)`, nil},
		{`DELETE FROM aiosources.aio_resources r WHERE split_part(resource,':',1)=ANY($1::text[]) OR EXISTS(SELECT 1 FROM reset_information_hashes h WHERE h.hash=ANY(r.hashes))`, []any{resources}},
		{`DELETE FROM aiosources.stremio_requests WHERE $1 AND kind<>'manifest' AND media_type IN ('movie','series','anime')`, []any{scope == "videos" || scope == "metadata"}},
		{`DELETE FROM aiosources.aio_match_reviews r WHERE r.media_type=ANY($1::text[]) OR (r.media_type='' AND (r.provider_id,r.source_id) IN(SELECT provider_id,source_id FROM reset_information_records))`, []any{types}},
		{`DELETE FROM aiosources.aio_release_correspondence_exclusions WHERE (provider_id,source_id) IN(SELECT provider_id,source_id FROM reset_information_records)`, nil},
		{`DELETE FROM aiosources.aio_release_groups g WHERE g.work_id IN(SELECT id FROM aiosources.aio_works WHERE media_type=ANY($1::text[]))`, []any{types}},
		{`DELETE FROM aiosources.aio_release_correspondence_queue WHERE scope='work' AND scope_key IN(SELECT id::text FROM aiosources.aio_works WHERE media_type=ANY($1::text[]))`, []any{types}},
		{`DELETE FROM aiosources.aio_matches WHERE (provider_id,source_id) IN(SELECT provider_id,source_id FROM reset_information_records)`, nil},
		{`INSERT INTO aiosources.aio_match_queue(provider_id,source_id) SELECT provider_id,source_id FROM reset_information_records ORDER BY provider_id,source_id ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`, nil},
		{`DELETE FROM aiosources.aio_works WHERE media_type=ANY($1::text[])`, []any{types}},
	}
	// Provider object ownership is retained: resetting local observations must
	// never orphan temporary objects or delete files from a debrid account.
	for _, query := range queries {
		if _, err = tx.Exec(ctx, query.sql, query.args...); err != nil {
			return postgres.Wrap("remove related information data", err)
		}
	}
	if scope == "books" || scope == "metadata" {
		if _, err = tx.Exec(ctx, `TRUNCATE aiosources.ol_authors,aiosources.ol_editions,aiosources.ol_redirects;
UPDATE aiosources.ol_import_state SET snapshot='',etag='',position=0,imported=0,works=0,editions=0,authors=0,skipped=0,last_sync=NULL,checked_at=NULL,retry_at=NULL,error='',complete=FALSE WHERE singleton;`+metadata.ResetBookChangesSQL); err != nil {
			return postgres.Wrap("reset book information", err)
		}
	}
	if scope == "videos" || scope == "metadata" {
		if _, err = tx.Exec(ctx, `TRUNCATE aiosources.aio_metadata_jobs,aiosources.aio_metadata_changes,aiosources.aio_season_requests,aiosources.aio_inventory;
DELETE FROM aiosources.catalog_entity_changes WHERE kind='metadata';
UPDATE aiosources.aio_state SET last_sync=NULL,changes_through=NULL,inventory_date='',
sync_retry_at=CASE WHEN provider_retry_at>now() THEN provider_retry_at END,
sync_failures=0,sync_error='',recovery_started_at=NULL,applied_through=NULL;`); err != nil {
			return postgres.Wrap("reset video information", err)
		}
	}
	if scope == "games" || scope == "metadata" {
		if _, err = tx.Exec(ctx, `UPDATE aiosources.igdb_state SET complete=FALSE,works=0,main_games=0,dlc=0,expansions=0,processed=0,total=0,phase='initial',after_id=0,generation=generation+1,started_at=NULL,last_sync=NULL,changes_through=NULL,last_reconciliation=NULL,retry_at=NULL,sync_failures=0,error='' WHERE singleton`); err != nil {
			return postgres.Wrap("reset game information", err)
		}
	}
	if scope == "software" || scope == "metadata" {
		if _, err = tx.Exec(ctx, `TRUNCATE aiosources.sw_source_entries,aiosources.sw_icons,aiosources.sw_catalog,aiosources.sw_aliases,aiosources.sw_external_ids;
UPDATE aiosources.sw_sync_state SET complete=FALSE,works=0,nvd_entries=0,winget_entries=0,homebrew_entries=0,icons=0,icons_indexed=0,winget_icons_indexed=0,caskflow_icons_indexed=0,imported=0,position=0,filtered=0,skipped=0,phase='idle',generation=generation+1,nvd_snapshot='',nvd_snapshot_sha256='',nvd_snapshot_at=NULL,nvd_changes_through=NULL,winget_etag='',winget_synced_at=NULL,homebrew_etag='',homebrew_synced_at=NULL,icons_etag='',icons_synced_at=NULL,winget_icons_etag='',winget_icons_synced_at=NULL,caskflow_icons_etag='',caskflow_icons_synced_at=NULL,last_import=NULL,last_sync=NULL,needs_full_import=FALSE,recovery_reason='',retry_at=NULL,sync_failures=0,checked_at=NULL,error='' WHERE singleton`); err != nil {
			return postgres.Wrap("reset software information", err)
		}
	}
	if scope == "music" || scope == "metadata" {
		if _, err = tx.Exec(ctx, `TRUNCATE aiosources.mb_lookups,aiosources.mb_artists,aiosources.mb_aliases,aiosources.mb_artist_credits,aiosources.mb_artist_credit_names,aiosources.mb_labels,aiosources.mb_release_groups,aiosources.mb_release_group_secondary_types,aiosources.mb_releases,aiosources.mb_release_years,aiosources.mb_release_labels,aiosources.mb_mediums,aiosources.mb_urls,aiosources.mb_entity_urls,aiosources.mb_redirects,aiosources.mb_cover_art,aiosources.mb_rg_cover_art;
UPDATE aiosources.mb_state SET complete=FALSE,works=0,releases=0,artists=0,labels=0,covers=0,imported=0,position=0,filtered=0,skipped=0,phase='idle',snapshot='',snapshot_at=NULL,replication_sequence=0,schema_sequence=0,generation=generation+1,last_import=NULL,last_sync=NULL,changes_through=NULL,last_packet_at=NULL,needs_export=FALSE,recovery_reason='',schema_unsupported=FALSE,retry_at=NULL,sync_failures=0,checked_at=NULL,error='' WHERE singleton`); err != nil {
			return postgres.Wrap("reset music information", err)
		}
	}
	if scope == "metadata" {
		if _, err = tx.Exec(ctx, `DELETE FROM aiosources.aio_release_groups;DELETE FROM aiosources.aio_release_correspondence_queue;DELETE FROM aiosources.aio_release_correspondence_exclusions;
DELETE FROM aiosources.aio_matches;DELETE FROM aiosources.aio_match_reviews;
INSERT INTO aiosources.aio_match_queue(provider_id,source_id) SELECT provider_id,source_id FROM aiosources.torrents ORDER BY provider_id,source_id
ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1;
UPDATE aiosources.aio_state SET last_match=NULL;`); err != nil {
			return postgres.Wrap("reset identification", err)
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.aio_trending_snapshots;DELETE FROM aiosources.aio_trending_state;UPDATE aiosources.aio_state SET metadata_generation=metadata_generation+1,cache_generation=cache_generation+1;UPDATE aiosources.aio_cache_state SET cache_generation=cache_generation+1 WHERE singleton;`); err != nil {
		return postgres.Wrap("advance information generation", err)
	}
	if err = postgres.Notify(ctx, tx); err != nil {
		return postgres.Wrap("notify information reset", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return postgres.Wrap("commit information reset", err)
	}
	s.invalidateDecisionCounts()
	return nil
}

func selectResetInformationRecords(ctx context.Context, tx pgx.Tx, types []string) error {
	// Execute the joins once, then fetch a bounded batch from the cursor.
	// Replanning and rescanning the source/match tables for every keyset page
	// made maintenance quadratic on large catalogs. No source payloads are
	// retained between batches and the surrounding transaction owns the fence.
	if _, err := tx.Exec(ctx, `SET LOCAL cursor_tuple_fraction=1.0;
DECLARE reset_information_cursor NO SCROLL CURSOR FOR
SELECT `+catalog.RecordColumns+`,COALESCE(CASE WHEN r.active THEN NULLIF(r.media_type,'') END,w.media_type,NULLIF(m.media_hint,''),''),m.provider_id IS NOT NULL
FROM reset_information_candidates c JOIN aiosources.torrents t USING(provider_id,source_id)
LEFT JOIN aiosources.aio_match_reviews r USING(provider_id,source_id) LEFT JOIN aiosources.aio_matches m USING(provider_id,source_id)
LEFT JOIN aiosources.aio_works w ON w.id=m.work_id`); err != nil {
		return postgres.Wrap("prepare related cache records", err)
	}
	for {
		rows, err := tx.Query(ctx, `FETCH FORWARD 1000 FROM reset_information_cursor`)
		if err != nil {
			return postgres.Wrap("read related cache records", err)
		}
		providers, sources := []string{}, []string{}
		count := 0
		for rows.Next() {
			var kind string
			var decision bool
			record, err := catalog.ScanRecord(rows, &kind, &decision)
			if err != nil {
				rows.Close()
				return postgres.Wrap("read related cache records", err)
			}
			count++
			if kind == "" {
				if books.ParseRecord(record).Kind != "" {
					kind = "book"
				} else if record.IGDB != "" || record.GameHints.Kind == "game" {
					kind = "game"
				} else if software.ParseRecord(record).Kind != "" {
					kind = "software"
				} else if music.ParseRecord(record).Kind != "" {
					kind = "music"
				} else if decision || record.IMDb != "" || record.TMDB != "" || record.TVDB != "" || record.MAL != "" {
					kind = "movie"
				}
			}
			if slices.Contains(types, kind) {
				providers, sources = append(providers, record.Provider), append(sources, record.SourceID)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return postgres.Wrap("read related cache records", err)
		}
		if len(providers) > 0 {
			if _, err = tx.Exec(ctx, `INSERT INTO reset_information_records
SELECT t.provider_id,t.source_id,t.occurrence_id,t.search_info_hash FROM aiosources.torrents t
WHERE (provider_id,source_id) IN(SELECT * FROM unnest($1::text[],$2::text[])) ON CONFLICT DO NOTHING`, providers, sources); err != nil {
				return postgres.Wrap("select related cache records", err)
			}
		}
		if count < 1000 {
			_, err = tx.Exec(ctx, `CLOSE reset_information_cursor`)
			return postgres.Wrap("close related cache records", err)
		}
	}
}

// Video maintenance removes its dependent history, reviews and observations
// while preserving the book catalog and its independent data.
func (s *Store) ResetVideoInformation(ctx context.Context) error {
	return s.resetInformation(ctx, "videos")
}

func (s *Store) ResetBookInformation(ctx context.Context) error {
	return s.resetInformation(ctx, "books")
}

func (s *Store) ResetGameInformation(ctx context.Context) error {
	return s.resetInformation(ctx, "games")
}

func (s *Store) ResetSoftwareInformation(ctx context.Context) error {
	return s.resetInformation(ctx, "software")
}

func (s *Store) ResetMusicInformation(ctx context.Context) error {
	return s.resetInformation(ctx, "music")
}
