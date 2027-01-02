package statistics

import (
	"cmp"
	"context"
	"math"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// Dedicated per-catalog metadata relations grouped by catalog type. Shared
// catalog tables (aio_works, aio_titles) are attributed proportionally via
// PostgreSQL ANALYZE distributions on aio_works.media_type so measurement never
// scans catalog rows or takes collection leases.
const (
	CatalogQueueRelations       = `'aio_inventory','aio_metadata_jobs','aio_metadata_changes','aio_season_requests'`
	IdentificationRelations     = `'aio_matches','aio_match_queue','aio_match_reviews','aio_trending_snapshots','aio_trending_state','aio_release_correspondence_queue','aio_release_groups','aio_release_group_members','aio_release_correspondence_exclusions','aio_correspondence_counts','decision_epochs'`
	CatalogInformationRelations = gameMetadataRelations + "," + softwareMetadataRelations + "," + musicMetadataRelations + "," + bookMetadataRelations + "," + sharedMetadataRelations + "," + videoInformationRelations
	sharedMetadataRelations     = `'aio_works','aio_titles'`
	videoInformationRelations   = `'tmdb_state','aio_seasons','aio_episodes','aio_video_counts'`
	videoMetadataRelations      = videoInformationRelations + "," + CatalogQueueRelations
	gameMetadataRelations       = `'igdb_state'`
	softwareMetadataRelations   = `'sw_sync_state','sw_source_entries','sw_icons','sw_catalog','sw_aliases','sw_external_ids'`
	musicMetadataRelations      = `'mb_state','mb_lookups','mb_artists','mb_aliases','mb_artist_credits','mb_artist_credit_names','mb_labels','mb_release_groups','mb_release_group_secondary_types','mb_releases','mb_release_years','mb_release_labels','mb_mediums','mb_urls','mb_entity_urls','mb_redirects','mb_cover_art','mb_rg_cover_art','mb_replication_queue','mb_replication_deletes'`
	bookMetadataRelations       = `'ol_import_references','ol_redirects','ol_authors','ol_editions','ol_import_state','ol_changes_state','ol_change_jobs','ol_change_job_counts','ol_deleted'`
)

var canonicalMetadataStorageOrder = []string{"videos", "games", "software", "music", "books"}

func MetadataStorageEstimates(ctx context.Context, tx pgx.Tx) ([]model.MetadataStorageEstimate, error) {
	byType := make(map[string]*model.MetadataStorageEstimate, len(canonicalMetadataStorageOrder))
	for _, kind := range canonicalMetadataStorageOrder {
		byType[kind] = &model.MetadataStorageEstimate{Type: kind}
	}

	rows, err := tx.Query(ctx, `SELECT CASE
 WHEN c.relname IN (`+videoMetadataRelations+`) THEN 'videos'
 WHEN c.relname IN (`+gameMetadataRelations+`) THEN 'games'
 WHEN c.relname IN (`+softwareMetadataRelations+`) THEN 'software'
 WHEN c.relname IN (`+musicMetadataRelations+`) THEN 'music'
 WHEN c.relname IN (`+bookMetadataRelations+`) THEN 'books'
 WHEN c.relname IN (`+sharedMetadataRelations+`) THEN 'shared'
 ELSE '' END AS kind,
COALESCE(SUM(pg_table_size(c.oid)),0)::bigint,
COALESCE(SUM(pg_indexes_size(c.oid)),0)::bigint
FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
WHERE n.nspname='aiosources' AND c.relkind IN ('r','m') AND c.relname IN (
 `+CatalogInformationRelations+`,`+CatalogQueueRelations+`
) GROUP BY kind`)
	if err != nil {
		return nil, postgres.Wrap("measure metadata catalog storage", err)
	}
	var sharedTable, sharedIndex int64
	for rows.Next() {
		var kind string
		var tableBytes, indexBytes int64
		if err := rows.Scan(&kind, &tableBytes, &indexBytes); err != nil {
			rows.Close()
			return nil, postgres.Wrap("read metadata catalog storage", err)
		}
		if kind == "shared" {
			sharedTable += tableBytes
			sharedIndex += indexBytes
			continue
		}
		if entry, ok := byType[kind]; ok {
			entry.TableBytes += tableBytes
			entry.IndexBytes += indexBytes
			entry.Bytes = entry.TableBytes + entry.IndexBytes
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, postgres.Wrap("read metadata catalog storage", err)
	}

	// Apportion shared aio_works and aio_titles allocation across metadata types
	// using PostgreSQL's pg_stats distribution on aio_works.media_type.
	if sharedTable > 0 || sharedIndex > 0 {
		if statsTx, err := tx.Begin(ctx); err == nil {
			shares := map[string]float64{}
			var totalShare float64
			srows, qerr := statsTx.Query(ctx, `WITH stats AS MATERIALIZED (
 SELECT s.null_frac,s.most_common_vals,s.most_common_freqs,s.histogram_bounds,
  COALESCE((SELECT sum(f) FROM unnest(s.most_common_freqs) f),0) AS mcv_freq_sum
 FROM pg_stats s
 WHERE s.schemaname='aiosources' AND s.tablename='aio_works' AND s.attname='media_type' AND NOT s.inherited
)
SELECT CASE d.value
 WHEN 'movie' THEN 'videos'
 WHEN 'tv' THEN 'videos'
 WHEN 'game' THEN 'games'
 WHEN 'software' THEN 'software'
 WHEN 'music' THEN 'music'
 WHEN 'book' THEN 'books'
 ELSE '' END AS kind,
SUM(GREATEST(d.frequency,0))::double precision
FROM stats s`+storageDistributionSQL+`
GROUP BY kind`)
			if qerr == nil {
				for srows.Next() {
					var kind string
					var share float64
					if scanErr := srows.Scan(&kind, &share); scanErr == nil && share > 0 {
						if _, ok := byType[kind]; ok {
							shares[kind] += share
							totalShare += share
						}
					}
				}
				qerr = srows.Err()
				srows.Close()
			}
			if qerr == nil {
				if commitErr := statsTx.Commit(ctx); commitErr == nil && totalShare > 0 {
					for kind, share := range shares {
						entry := byType[kind]
						ratio := share / totalShare
						entry.TableBytes += int64(math.Round(float64(sharedTable) * ratio))
						entry.IndexBytes += int64(math.Round(float64(sharedIndex) * ratio))
						entry.Bytes = entry.TableBytes + entry.IndexBytes
						entry.Estimated = true
					}
				}
			} else {
				postgres.Rollback(statsTx)
			}
		}
	}

	items := make([]model.MetadataStorageEstimate, 0, len(canonicalMetadataStorageOrder))
	for _, kind := range canonicalMetadataStorageOrder {
		items = append(items, *byType[kind])
	}
	// Preserve the canonical order for categories of equal size.
	slices.SortStableFunc(items, func(a, b model.MetadataStorageEstimate) int {
		return cmp.Compare(b.Bytes, a.Bytes)
	})
	return items, nil
}
