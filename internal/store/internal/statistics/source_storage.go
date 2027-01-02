package statistics

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// Keep source attribution aligned with the Storage page. Shared metadata and
// provider caches belong to their own categories, not to an individual source.
const SourceStorageRelations = `(c.relname IN ('torrents','source_torrent_counts','torrent_episode_keys','metadata_queue','staged_torrents','raw_records','pages','events','runs','collection_state','schedule_clocks','torrent_history','torrent_history_baselines','torrent_history_metadata') OR c.relname LIKE 'run\_%' ESCAPE '\')`

// Expand only identifier distributions, shared by source, run and metadata
// estimates. Callers precompute mcv_freq_sum once per pg_stats row so histogram
// expansion does not re-sum most_common_freqs for every bucket.
const storageDistributionSQL = ` CROSS JOIN LATERAL (
  SELECT value,frequency::double precision FROM unnest(s.most_common_vals::text::text[],s.most_common_freqs) common(value,frequency)
  UNION ALL
  SELECT value,(1-s.mcv_freq_sum-s.null_frac)
   /NULLIF(cardinality(s.histogram_bounds::text::text[]),0)
  FROM unnest(s.histogram_bounds::text::text[]) histogram(value)
 ) d`

// Estimate ownership of allocated tables, TOAST and indexes from PostgreSQL's
// ANALYZE distributions. This reads catalog statistics, never source records or
// response bodies. Sparse/unanalysed relations have no attributable estimate.
// Materialize sizes before expanding the distribution: one file-size lookup
// per relation, regardless of how many providers or runs it contains.
// Materializing pg_stats with a leakproof = ANY(name[]) filter prevents
// PostgreSQL from re-executing the security_barrier view per relation.
func SourceStorageEstimates(ctx context.Context, tx pgx.Tx) ([]model.SourceStorageEstimate, error) {
	rows, err := tx.Query(ctx, `WITH relations AS MATERIALIZED (
 SELECT pg_total_relation_size(c.oid) AS bytes,c.relname,a.attname FROM pg_class c
 JOIN pg_namespace n ON n.oid=c.relnamespace
 CROSS JOIN LATERAL (
  SELECT attname FROM pg_attribute WHERE attrelid=c.oid AND attnum>0 AND NOT attisdropped
  AND attname IN ('provider_id','run_id') ORDER BY (attname='provider_id') DESC LIMIT 1
 ) a WHERE n.nspname='aiosources' AND c.relkind='r' AND `+SourceStorageRelations+`
), stats AS MATERIALIZED (
 SELECT s.tablename,s.attname,s.null_frac,s.most_common_vals,s.most_common_freqs,s.histogram_bounds,
  COALESCE((SELECT sum(f) FROM unnest(s.most_common_freqs) f),0) AS mcv_freq_sum
 FROM pg_stats s
 WHERE s.schemaname='aiosources' AND NOT s.inherited AND s.attname IN ('provider_id','run_id')
  AND s.tablename=ANY(ARRAY(SELECT relname FROM relations))
), distributions AS (
 SELECT rel.bytes,rel.attname,d.value,d.frequency FROM relations rel
 JOIN stats s ON s.tablename=rel.relname AND s.attname=rel.attname
`+storageDistributionSQL+`
), attributed AS (
 SELECT CASE WHEN d.attname='provider_id' THEN d.value ELSE r.provider_id END AS provider_id,
 d.bytes*GREATEST(d.frequency,0) AS bytes
 FROM distributions d LEFT JOIN aiosources.runs r ON r.id=CASE WHEN d.attname='run_id' THEN d.value END
)
SELECT provider_id,sum(bytes)::bigint FROM attributed
WHERE provider_id IS NOT NULL AND provider_id<>'' GROUP BY provider_id ORDER BY provider_id`)
	if err != nil {
		return nil, postgres.Wrap("estimate source storage", err)
	}
	defer rows.Close()
	items := []model.SourceStorageEstimate{}
	for rows.Next() {
		var item model.SourceStorageEstimate
		if err := rows.Scan(&item.ProviderID, &item.Bytes); err != nil {
			return nil, postgres.Wrap("read source storage estimate", err)
		}
		items = append(items, item)
	}
	return items, postgres.Wrap("estimate source storage", rows.Err())
}
