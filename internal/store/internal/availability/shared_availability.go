package availability

import (
	"context"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func (s *Cache) SharedAvailability(ctx context.Context, service string, hashes []string, after time.Time) ([]model.AIOAvailability, error) {
	rows, err := s.pool.Query(ctx, `SELECT hash,cached,checked_at,files FROM aiosources.aio_shared_availability WHERE service=$1 AND hash=ANY($2) AND checked_at>$3 AND checked_at<=now() AND (cached OR checked_at>now()-interval '15 minutes')`, service, hashes, after)
	if err != nil {
		return nil, postgres.Wrap("read shared availability", err)
	}
	return scanAvailabilityRows(rows, "read shared availability")
}
func (s *Cache) SaveSharedAvailability(ctx context.Context, service string, a model.AIOAvailability) error {
	if !model.IsDebridService(service) || !model.ValidInfoHash(a.Hash) || a.CheckedAt.IsZero() {
		return model.ErrInvalid
	}
	data, err := marshalAvailabilityFiles(a.Files)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `WITH generation AS MATERIALIZED(SELECT 1 FROM aiosources.aio_cache_state WHERE singleton AND cache_generation=$6 FOR SHARE)
INSERT INTO aiosources.aio_shared_availability(service,hash,cached,checked_at,files) SELECT $1,$2,$3,$4,$5 FROM generation ON CONFLICT(service,hash) DO UPDATE SET cached=EXCLUDED.cached,checked_at=EXCLUDED.checked_at,files=EXCLUDED.files,catalog_import_source='' WHERE aiosources.aio_shared_availability.catalog_import_source<>'' OR aiosources.aio_shared_availability.checked_at<=EXCLUDED.checked_at`, service, strings.ToLower(a.Hash), a.Cached, a.CheckedAt, data, a.Generation)
	return postgres.Wrap("save shared availability", err)
}
func (s *Cache) ForgetSharedAvailability(ctx context.Context, service, hash string, observed time.Time) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM aiosources.aio_shared_availability WHERE service=$1 AND hash=$2 AND checked_at<=$3`, service, hash, observed)
	return postgres.Wrap("invalidate shared availability", err)
}
