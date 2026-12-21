package availability

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const sharedAvailabilityUpsertSQL = `WITH generation AS MATERIALIZED(SELECT 1 FROM aiosources.aio_cache_state WHERE singleton AND cache_generation=$6 FOR SHARE)
INSERT INTO aiosources.aio_shared_availability(service,hash,cached,checked_at,files) SELECT $1,$2,$3,$4,$5 FROM generation ON CONFLICT(service,hash) DO UPDATE SET cached=EXCLUDED.cached,checked_at=EXCLUDED.checked_at,files=EXCLUDED.files,catalog_import_source='' WHERE aiosources.aio_shared_availability.catalog_import_source<>'' OR aiosources.aio_shared_availability.checked_at<=EXCLUDED.checked_at`

func (s *Cache) SharedAvailability(ctx context.Context, service string, hashes []string, after time.Time) ([]model.AIOAvailability, error) {
	rows, err := s.pool.Query(ctx, `SELECT hash,cached,checked_at,files FROM aiosources.aio_shared_availability WHERE service=$1 AND hash=ANY($2) AND checked_at>$3 AND checked_at<=now() AND (cached OR checked_at>now()-interval '15 minutes')`, service, hashes, after)
	if err != nil {
		return nil, postgres.Wrap("read shared availability", err)
	}
	return scanAvailabilityRows(rows, "read shared availability")
}

func (s *Cache) SaveSharedAvailability(ctx context.Context, service string, a model.AIOAvailability) error {
	return s.SaveSharedAvailabilityBatch(ctx, service, []model.AIOAvailability{a})
}

// SaveSharedAvailabilityBatch persists shared availability observations in
// canonical hash order with pure-database retries on deadlocks/serialization errors.
func (s *Cache) SaveSharedAvailabilityBatch(ctx context.Context, service string, items []model.AIOAvailability) error {
	if len(items) == 0 {
		return nil
	}
	if !model.IsDebridService(service) {
		return model.ErrInvalid
	}
	type preparedShared struct {
		item      model.AIOAvailability
		lowerHash string
		filesJSON []byte
	}
	prepared := make([]preparedShared, len(items))
	for i, a := range items {
		if !model.ValidInfoHash(a.Hash) || a.CheckedAt.IsZero() {
			return model.ErrInvalid
		}
		data, err := marshalAvailabilityFiles(a.Files)
		if err != nil {
			return err
		}
		prepared[i] = preparedShared{
			item:      a,
			lowerHash: strings.ToLower(a.Hash),
			filesJSON: data,
		}
	}
	if len(prepared) == 1 {
		p := prepared[0]
		return postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
			_, err := s.pool.Exec(ctx, sharedAvailabilityUpsertSQL, service, p.lowerHash, p.item.Cached, p.item.CheckedAt, p.filesJSON, p.item.Generation)
			return postgres.Wrap("save shared availability", err)
		})
	}
	slices.SortStableFunc(prepared, func(a, b preparedShared) int {
		return strings.Compare(a.lowerHash, b.lowerHash)
	})
	return postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		var batch pgx.Batch
		for _, p := range prepared {
			batch.Queue(sharedAvailabilityUpsertSQL, service, p.lowerHash, p.item.Cached, p.item.CheckedAt, p.filesJSON, p.item.Generation)
		}
		return postgres.WithTx(ctx, s.pool, "save shared availability batch", func(tx pgx.Tx) error {
			return postgres.ExecBatch(ctx, tx, &batch, "save shared availability batch")
		})
	})
}
func (s *Cache) ForgetSharedAvailability(ctx context.Context, service, hash string, observed time.Time) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM aiosources.aio_shared_availability WHERE service=$1 AND hash=$2 AND checked_at<=$3`, service, hash, observed)
	return postgres.Wrap("invalidate shared availability", err)
}
