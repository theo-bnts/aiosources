package statistics

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/retention"
)

// ANALYZE distributions attribute allocated preparation/resume-state space to
// runs. The only source-row access is an indexed existence check per run, never
// a count or payload scan. Unknown estimates remain null; they are not zeros.
func ImportStorageEstimates(ctx context.Context, tx pgx.Tx) ([]model.ImportStorageEstimate, int64, int64, error) {
	rows, err := tx.Query(ctx, `WITH RECURSIVE `+retention.DistinctRunIDsCTE("staged_runs", "staged_torrents")+`,
 relations AS MATERIALIZED (
 SELECT c.relname,pg_total_relation_size(c.oid) AS bytes FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname='aiosources' AND c.relkind='r' AND (c.relname='staged_torrents' OR c.relname LIKE 'run\_%' ESCAPE '\')
), stats AS MATERIALIZED (
 SELECT s.tablename,s.null_frac,s.most_common_vals,s.most_common_freqs,s.histogram_bounds,
  COALESCE((SELECT sum(f) FROM unnest(s.most_common_freqs) f),0) AS mcv_freq_sum
 FROM pg_stats s
 WHERE s.schemaname='aiosources' AND NOT s.inherited AND s.attname='run_id'
  AND s.tablename=ANY(ARRAY(SELECT relname FROM relations))
), sizes AS MATERIALIZED (
 SELECT d.value AS run_id,sum(rel.bytes*GREATEST(d.frequency,0))::bigint AS bytes
 FROM relations rel JOIN stats s ON s.tablename=rel.relname
`+storageDistributionSQL+` GROUP BY d.value
), retained AS (
 SELECT r.id,r.provider_id,r.provider_name,r.status,r.created_at,s.bytes
 FROM staged_runs sr
 JOIN aiosources.runs r ON r.id=sr.run_id
 LEFT JOIN sizes s ON s.run_id=r.id
 WHERE r.status<>'succeeded'
)
SELECT *,count(*) OVER(),count(*) FILTER(WHERE status='cancelled') OVER()
 FROM retained ORDER BY bytes DESC NULLS LAST,created_at,id LIMIT 20`)
	if err != nil {
		return nil, 0, 0, postgres.Wrap("estimate retained imports", err)
	}
	defer rows.Close()
	items := []model.ImportStorageEstimate{}
	var total, cancelled int64
	for rows.Next() {
		var item model.ImportStorageEstimate
		if err := rows.Scan(&item.RunID, &item.ProviderID, &item.ProviderName, &item.Status, &item.CreatedAt, &item.Bytes, &total, &cancelled); err != nil {
			return nil, 0, 0, postgres.Wrap("read retained import estimate", err)
		}
		items = append(items, item)
	}
	return items, total, cancelled, postgres.Wrap("estimate retained imports", rows.Err())
}
