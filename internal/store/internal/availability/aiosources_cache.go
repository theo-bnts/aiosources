package availability

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func (s *Cache) AIOResource(ctx context.Context, service, account, key string) (model.AIOResource, bool, error) {
	v := model.AIOResource{Service: service, Account: account, Key: key}
	err := s.pool.QueryRow(ctx, `SELECT hashes,checked_at,last_attempt,retry FROM aiosources.aio_resources WHERE service=$1 AND account=$2 AND resource=$3`, service, account, key).Scan(&v.Hashes, &v.CheckedAt, &v.LastAttempt, &v.Retry)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, false, nil
	}
	return v, err == nil, postgres.Wrap("read availability resource", err)
}
func (s *Cache) SaveAIOResource(ctx context.Context, v model.AIOResource) error {
	if v.Service == "" || v.Account == "" || v.Key == "" || len(v.Hashes) > 10000 {
		return model.ErrInvalid
	}
	for _, h := range v.Hashes {
		if h == "" || len(h) > 128 {
			return model.ErrInvalid
		}
	}
	_, err := s.pool.Exec(ctx, `WITH generation AS MATERIALIZED(SELECT 1 FROM aiosources.aio_cache_state WHERE singleton AND cache_generation=$8 FOR SHARE)
INSERT INTO aiosources.aio_resources(service,account,resource,hashes,checked_at,last_attempt,retry) SELECT $1,$2,$3,$4,$5,$6,$7 FROM generation ON CONFLICT(service,account,resource) DO UPDATE SET hashes=EXCLUDED.hashes,checked_at=EXCLUDED.checked_at,last_attempt=EXCLUDED.last_attempt,retry=EXCLUDED.retry`, v.Service, v.Account, v.Key, v.Hashes, v.CheckedAt, v.LastAttempt, v.Retry, v.Generation)
	return postgres.Wrap("save availability resource", err)
}
func scanAvailabilityRows(rows pgx.Rows, operation string) ([]model.AIOAvailability, error) {
	defer rows.Close()
	out := []model.AIOAvailability{}
	for rows.Next() {
		var v model.AIOAvailability
		var files []byte
		if err := rows.Scan(&v.Hash, &v.Cached, &v.CheckedAt, &files); err != nil {
			return nil, postgres.Wrap(operation, err)
		}
		if err := json.Unmarshal(files, &v.Files); err != nil {
			return nil, postgres.Wrap(operation, err)
		}
		out = append(out, v)
	}
	return out, postgres.Wrap(operation, rows.Err())
}

func marshalAvailabilityFiles(files []model.AIOFile) ([]byte, error) {
	if files == nil {
		files = []model.AIOFile{}
	}
	if len(files) > 10000 {
		return nil, model.ErrInvalid
	}
	for i := range files {
		if files[i].Size < 0 || len(files[i].Path) > 4096 || len(files[i].Link) > 8192 {
			return nil, model.ErrInvalid
		}
	}
	return json.Marshal(files)
}

func (s *Cache) AIOAvailability(ctx context.Context, service, account string, hashes []string, after time.Time) ([]model.AIOAvailability, error) {
	rows, err := s.pool.Query(ctx, `SELECT hash,cached,checked_at,files FROM aiosources.aio_availability WHERE service=$1 AND account=$2 AND hash=ANY($3) AND checked_at>$4 AND checked_at<=now()`, service, account, hashes, after)
	if err != nil {
		return nil, postgres.Wrap("read availability", err)
	}
	return scanAvailabilityRows(rows, "read availability")
}
func (s *Cache) SaveAIOAvailability(ctx context.Context, service, account string, v model.AIOAvailability) error {
	if service == "" || account == "" || v.Hash == "" || len(v.Hash) > 128 {
		return model.ErrInvalid
	}
	b, err := marshalAvailabilityFiles(v.Files)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `WITH generation AS MATERIALIZED(SELECT 1 FROM aiosources.aio_cache_state WHERE singleton AND cache_generation=$7 FOR SHARE)
INSERT INTO aiosources.aio_availability(service,account,hash,cached,checked_at,files) SELECT $1,$2,$3,$4,$5,$6 FROM generation ON CONFLICT(service,account,hash) DO UPDATE SET cached=EXCLUDED.cached,checked_at=EXCLUDED.checked_at,files=EXCLUDED.files WHERE aiosources.aio_availability.checked_at<=EXCLUDED.checked_at`, service, account, v.Hash, v.Cached, v.CheckedAt, b, v.Generation)
	if err != nil {
		return postgres.Wrap("save availability", err)
	}
	if v.Shareable {
		return s.SaveSharedAvailability(ctx, service, v)
	}
	return nil
}

// SaveAIOAvailabilityBatch persists a batch of availability observations in one
// transaction using pgx.Batch instead of N sequential round-trips.
func (s *Cache) SaveAIOAvailabilityBatch(ctx context.Context, service, account string, items []model.AIOAvailability) error {
	if len(items) == 0 {
		return nil
	}
	if len(items) == 1 {
		return s.SaveAIOAvailability(ctx, service, account, items[0])
	}
	if service == "" || account == "" {
		return model.ErrInvalid
	}
	const accountSQL = `WITH generation AS MATERIALIZED(SELECT 1 FROM aiosources.aio_cache_state WHERE singleton AND cache_generation=$7 FOR SHARE)
INSERT INTO aiosources.aio_availability(service,account,hash,cached,checked_at,files) SELECT $1,$2,$3,$4,$5,$6 FROM generation ON CONFLICT(service,account,hash) DO UPDATE SET cached=EXCLUDED.cached,checked_at=EXCLUDED.checked_at,files=EXCLUDED.files WHERE aiosources.aio_availability.checked_at<=EXCLUDED.checked_at`
	const sharedSQL = `WITH generation AS MATERIALIZED(SELECT 1 FROM aiosources.aio_cache_state WHERE singleton AND cache_generation=$6 FOR SHARE)
INSERT INTO aiosources.aio_shared_availability(service,hash,cached,checked_at,files) SELECT $1,$2,$3,$4,$5 FROM generation ON CONFLICT(service,hash) DO UPDATE SET cached=EXCLUDED.cached,checked_at=EXCLUDED.checked_at,files=EXCLUDED.files,catalog_import_source='' WHERE aiosources.aio_shared_availability.catalog_import_source<>'' OR aiosources.aio_shared_availability.checked_at<=EXCLUDED.checked_at`

	var batch pgx.Batch
	for _, v := range items {
		if v.Hash == "" || len(v.Hash) > 128 {
			return model.ErrInvalid
		}
		if v.Shareable && (!model.IsDebridService(service) || !model.ValidInfoHash(v.Hash) || v.CheckedAt.IsZero()) {
			return model.ErrInvalid
		}
		b, err := marshalAvailabilityFiles(v.Files)
		if err != nil {
			return err
		}
		batch.Queue(accountSQL, service, account, v.Hash, v.Cached, v.CheckedAt, b, v.Generation)
		if v.Shareable {
			batch.Queue(sharedSQL, service, strings.ToLower(v.Hash), v.Cached, v.CheckedAt, b, v.Generation)
		}
	}
	return postgres.WithTx(ctx, s.pool, "save availability batch", func(tx pgx.Tx) error {
		return postgres.ExecBatch(ctx, tx, &batch, "save availability batch")
	})
}

func (s *Cache) ForgetAIOAvailability(ctx context.Context, service, account, hash string, observed time.Time) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM aiosources.aio_availability WHERE service=$1 AND account=$2 AND hash=$3 AND checked_at<=$4`, service, account, hash, observed)
	return postgres.Wrap("invalidate account availability", err)
}

func (s *Cache) AddAIOCleanup(ctx context.Context, v model.AIOCleanup) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO aiosources.aio_cleanup(account,hash,magnet_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, v.Account, v.Hash, v.ID)
	return postgres.Wrap("persist temporary magnet ownership", err)
}
func (s *Cache) AIOCleanup(ctx context.Context, account string) ([]model.AIOCleanup, error) {
	rows, err := s.worker.Query(ctx, `SELECT account,hash,magnet_id,failed FROM aiosources.aio_cleanup WHERE account=$1 ORDER BY created_at`, account)
	if err != nil {
		return nil, postgres.Wrap("read temporary magnet cleanup", err)
	}
	defer rows.Close()
	out := []model.AIOCleanup{}
	for rows.Next() {
		var v model.AIOCleanup
		if err = rows.Scan(&v.Account, &v.Hash, &v.ID, &v.Failed); err != nil {
			return nil, postgres.Wrap("read temporary magnet cleanup", err)
		}
		out = append(out, v)
	}
	return out, postgres.Wrap("read temporary magnet cleanup", rows.Err())
}
func (s *Cache) FinishAIOCleanup(ctx context.Context, v model.AIOCleanup, success bool) error {
	var err error
	if success {
		_, err = s.worker.Exec(ctx, `DELETE FROM aiosources.aio_cleanup WHERE account=$1 AND magnet_id=$2`, v.Account, v.ID)
	} else {
		_, err = s.worker.Exec(ctx, `UPDATE aiosources.aio_cleanup SET failed=TRUE WHERE account=$1 AND magnet_id=$2`, v.Account, v.ID)
	}
	return postgres.Wrap("finish temporary magnet cleanup", err)
}
func (s *Cache) ResetAIOCache(ctx context.Context) error {
	_, err := s.worker.Exec(ctx, `SELECT cache_generation FROM aiosources.aio_cache_state WHERE singleton FOR UPDATE;DELETE FROM aiosources.aio_availability;DELETE FROM aiosources.aio_shared_availability;DELETE FROM aiosources.aio_tracker_seeders;DELETE FROM aiosources.aio_resources;UPDATE aiosources.aio_cache_state SET cache_generation=cache_generation+1 WHERE singleton`)
	return postgres.Wrap("reset availability cache", err)
}

// Incident transitions and logs commit together, so restarts cannot
// forget an unresolved provider failure or repeatedly announce recovery.
func (s *Cache) AIOIncident(ctx context.Context, service string, active bool) error {
	name := model.ServiceName(service)
	if name == "" {
		return model.ErrInvalid
	}
	logService := service
	if service == "cleanup" {
		logService = "alldebrid"
	}
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin provider incident", err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, postgres.ProviderLockKey("aiosources-incident:"+service)); err != nil {
		return postgres.Wrap("lock provider incident", err)
	}
	var previous bool
	err = tx.QueryRow(ctx, `SELECT active FROM aiosources.aio_incidents WHERE service=$1`, service).Scan(&previous)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return postgres.Wrap("read provider incident", err)
	}
	if previous == active {
		return nil
	}
	if _, err = tx.Exec(ctx, `INSERT INTO aiosources.aio_incidents(service,active) VALUES($1,$2) ON CONFLICT(service) DO UPDATE SET active=EXCLUDED.active,updated_at=now()`, service, active); err != nil {
		return postgres.Wrap("save provider incident", err)
	}
	event, err := postgres.NewID()
	if err != nil {
		return err
	}
	level, title, message := "info", name+" recovered", name+" is responding again."
	if active {
		level = "error"
		title = name + " unavailable"
		message = name + " could not complete the operation. Check its credentials and status."
	}
	if service == "cleanup" {
		title = "AllDebrid cleanup recovered"
		message = "Temporary AllDebrid magnet cleanup is working again."
		if active {
			level = "warn"
			title = "AllDebrid cleanup needs attention"
			message = "A temporary AllDebrid magnet could not be deleted. Inspect the account before retrying."
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO aiosources.activity_logs(event_id,level,kind,title,message,service) VALUES($1,$2,'aiosources.incident',$3,$4,$5)`, "activity-"+event, level, title, message, logService); err != nil {
		return postgres.Wrap("record provider incident log", err)
	}
	return postgres.Wrap("record provider incident", tx.Commit(ctx))
}

func (s *Cache) AIOCacheGeneration(ctx context.Context) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `SELECT cache_generation FROM aiosources.aio_cache_state WHERE singleton`).Scan(&n)
	return n, postgres.Wrap("read cache generation", err)
}
