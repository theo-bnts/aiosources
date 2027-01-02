package store

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/statistics"
)

const optionalStorageEstimateTimeout = 5 * time.Second

// MeasureHealth reads relation sizes without traversing observations or holding
// collection leases. A failed measurement never substitutes zero for old data.
func (s *Store) MeasureHealth(ctx context.Context, disk model.HealthDisk) (*model.SystemHealth, error) {
	pool := s.workerPool()
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, postgres.Wrap("begin storage measurement", err)
	}
	defer postgres.Rollback(tx)
	report := &model.SystemHealth{Status: "healthy", Disk: disk}
	if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&report.CheckedAt); err != nil {
		return nil, postgres.Wrap("read storage measurement time", err)
	}
	report.NextCheckAt = report.CheckedAt.Add(time.Minute)
	report.Database.Categories = []model.HealthStorageCategory{{Key: "sources"}, {Key: "metadata"}, {Key: "debrid"}, {Key: "stremio"}, {Key: "sharing"}, {Key: "access"}, {Key: "logs"}, {Key: "other"}}
	if err := tx.QueryRow(ctx, `SELECT pg_database_size(current_database())`).Scan(&report.Database.TotalBytes); err != nil {
		return nil, postgres.Wrap("measure database storage", err)
	}
	rows, err := tx.Query(ctx, `SELECT CASE
WHEN `+statistics.SourceStorageRelations+` OR c.relname='run_catalog_entities' THEN 'sources'
WHEN c.relname IN (`+statistics.CatalogInformationRelations+`,`+statistics.CatalogQueueRelations+`,`+statistics.IdentificationRelations+`,'aio_state') THEN 'metadata'
WHEN c.relname IN ('aio_availability','aio_shared_availability','aio_tracker_seeders','aio_resources','aio_accepted_releases','aio_preparations','aio_cleanup','aio_incidents') THEN 'debrid'
WHEN c.relname='stremio_requests' THEN 'stremio'
WHEN c.relname IN ('catalog_journal','catalog_baselines','catalog_identity','catalog_retention','catalog_tracking','catalog_entity_changes','remote_checkpoints','shares','public_catalog_policy','trusted_catalog_policy') OR c.relname LIKE 'share_%' THEN 'sharing'
WHEN c.relname IN ('activity_logs','operation_runs','operation_events','operation_downloads') THEN 'logs'
WHEN c.relname IN ('aio_public_access','secrets','security_attempts','trusted_users','trusted_sessions') OR c.relname LIKE 'admin_%' THEN 'access'
ELSE 'other' END AS category,
CASE
 WHEN c.relname IN ('torrents','source_torrent_counts','torrent_episode_keys') THEN 'published'
 WHEN c.relname IN ('metadata_queue','staged_torrents') OR c.relname LIKE 'run\_%' ESCAPE '\' THEN 'imports'
 WHEN c.relname IN ('raw_records','pages','events','torrent_history','torrent_history_baselines','torrent_history_metadata') THEN 'source-history'
 WHEN c.relname IN (`+statistics.CatalogInformationRelations+`) THEN 'information'
 WHEN c.relname IN (`+statistics.IdentificationRelations+`) THEN 'identification'
 WHEN c.relname IN (`+statistics.CatalogQueueRelations+`) THEN 'information-queue'
 WHEN c.relname IN ('aio_availability','aio_shared_availability','aio_tracker_seeders','aio_resources','aio_accepted_releases') THEN 'availability'
 WHEN c.relname IN ('aio_cleanup','aio_incidents','aio_preparations') THEN 'debrid-operations'
 WHEN c.relname IN ('catalog_journal','catalog_baselines','catalog_entity_changes') THEN 'shared-snapshots'
 WHEN c.relname='stremio_requests' THEN 'stream-history'
 WHEN c.relname='activity_logs' THEN 'activity-history'
 WHEN c.relname IN ('operation_runs','operation_events','operation_downloads') THEN 'operation-history'
 ELSE 'state' END AS purpose,
COALESCE(SUM(pg_table_size(c.oid)),0)::bigint,COALESCE(SUM(pg_indexes_size(c.oid)),0)::bigint
FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
WHERE n.nspname='aiosources' AND c.relkind IN ('r','m') GROUP BY category,purpose`)
	if err != nil {
		return nil, postgres.Wrap("measure database relations", err)
	}
	for rows.Next() {
		var categoryKey string
		var part model.HealthStorageCategory
		if err := rows.Scan(&categoryKey, &part.Key, &part.TableBytes, &part.IndexBytes); err != nil {
			rows.Close()
			return nil, postgres.Wrap("read relation measurement", err)
		}
		part.Bytes = part.TableBytes + part.IndexBytes
		for i := range report.Database.Categories {
			if report.Database.Categories[i].Key == categoryKey {
				parent := &report.Database.Categories[i]
				parent.Bytes += part.Bytes
				parent.TableBytes += part.TableBytes
				parent.IndexBytes += part.IndexBytes
				parent.Details = append(parent.Details, part)
			}
		}
		report.Database.RelationBytes += part.Bytes
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, postgres.Wrap("read relation measurements", err)
	}
	slices.SortFunc(report.Database.Categories, func(a, b model.HealthStorageCategory) int {
		if order := cmp.Compare(b.Bytes, a.Bytes); order != 0 {
			return order
		}
		return cmp.Compare(a.Key, b.Key)
	})
	for i := range report.Database.Categories {
		slices.SortFunc(report.Database.Categories[i].Details, func(a, b model.HealthStorageCategory) int {
			if order := cmp.Compare(b.Bytes, a.Bytes); order != 0 {
				return order
			}
			return cmp.Compare(a.Key, b.Key)
		})
	}
	report.Database.OtherDatabaseBytes = report.Database.TotalBytes - report.Database.RelationBytes
	// Concurrent writes can grow relations between independent size calls. Keep
	// the raw measurements; a negative remainder is explicitly visible, not faked.
	report.Database.Available = true
	report.Database.MeasuredAt = &report.CheckedAt
	if err := tx.Commit(ctx); err != nil {
		return nil, postgres.Wrap("finish storage measurement", err)
	}
	// Source estimates are optional. A statistics permission, lock wait, or
	// timeout must not hide the independently measured database and disk sizes.
	runOptionalStorageEstimate(ctx, pool, optionalStorageEstimateTimeout, func(estimateCtx context.Context, estimateTx pgx.Tx) (func(), error) {
		estimates, err := statistics.SourceStorageEstimates(estimateCtx, estimateTx)
		if err != nil {
			return nil, err
		}
		return func() {
			report.SourceStorage = estimates
			report.SourceStorageAvailable = true
		}, nil
	})
	runOptionalStorageEstimate(ctx, pool, optionalStorageEstimateTimeout, func(estimateCtx context.Context, estimateTx pgx.Tx) (func(), error) {
		estimates, err := statistics.MetadataStorageEstimates(estimateCtx, estimateTx)
		if err != nil {
			return nil, err
		}
		return func() { report.MetadataStorage = estimates }, nil
	})
	runOptionalStorageEstimate(ctx, pool, optionalStorageEstimateTimeout, func(estimateCtx context.Context, estimateTx pgx.Tx) (func(), error) {
		imports, total, cancelled, err := statistics.ImportStorageEstimates(estimateCtx, estimateTx)
		if err != nil {
			return nil, err
		}
		return func() {
			report.RetainedImports, report.RetainedImportCount, report.CancelledImportCount = imports, total, cancelled
			report.ImportStorageAvailable = true
		}, nil
	})
	return report, nil
}

func runOptionalStorageEstimate(ctx context.Context, pool *pgxpool.Pool, timeout time.Duration, fn func(context.Context, pgx.Tx) (func(), error)) {
	if ctx.Err() != nil {
		return
	}
	estimateCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tx, err := pool.BeginTx(estimateCtx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return
	}
	defer postgres.Rollback(tx)
	if _, err := tx.Exec(estimateCtx, `SET LOCAL lock_timeout='2s'`); err != nil {
		return
	}
	apply, err := fn(estimateCtx, tx)
	if err != nil {
		return
	}
	if err := tx.Commit(estimateCtx); err == nil && apply != nil {
		apply()
	}
}
