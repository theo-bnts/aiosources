package availability

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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
	return postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		_, err := s.pool.Exec(ctx, `WITH generation AS MATERIALIZED(SELECT 1 FROM aiosources.aio_cache_state WHERE singleton AND cache_generation=$8 FOR SHARE)
INSERT INTO aiosources.aio_resources(service,account,resource,hashes,checked_at,last_attempt,retry) SELECT $1,$2,$3,$4,$5,$6,$7 FROM generation ON CONFLICT(service,account,resource) DO UPDATE SET hashes=EXCLUDED.hashes,checked_at=EXCLUDED.checked_at,last_attempt=EXCLUDED.last_attempt,retry=EXCLUDED.retry`, v.Service, v.Account, v.Key, v.Hashes, v.CheckedAt, v.LastAttempt, v.Retry, v.Generation)
		return postgres.Wrap("save availability resource", err)
	})
}

// AIOResources returns the oldest resources accepted by due that miss a usable
// answer, up to limit. Rows are filtered as they arrive because most of them
// are waiting. Each answer is read by its key: as a join, outdated statistics
// make PostgreSQL compare every resource with every answer.
func (s *Cache) AIOResources(ctx context.Context, service, account string, window model.AvailabilityWindow, limit int, due func(model.AIOResource) bool) ([]model.AIOResource, error) {
	rows, err := s.worker.Query(ctx, `SELECT r.resource,r.hashes,r.checked_at,r.last_attempt,r.retry FROM aiosources.aio_resources r WHERE r.service=$5 AND r.account=$6 AND r.checked_at>$1 AND EXISTS(SELECT 1 FROM unnest(r.hashes) h WHERE (SELECT `+usableSQL+` FROM aiosources.aio_availability a WHERE a.service=$5 AND a.account=$6 AND a.hash=h) IS NOT TRUE) ORDER BY r.last_attempt`, windowArgs(window, service, account)...)
	if err != nil {
		return nil, postgres.Wrap("read availability resources", err)
	}
	defer rows.Close()
	out := []model.AIOResource{}
	for len(out) < limit && rows.Next() {
		v := model.AIOResource{Service: service, Account: account}
		if err = rows.Scan(&v.Key, &v.Hashes, &v.CheckedAt, &v.LastAttempt, &v.Retry); err != nil {
			return nil, postgres.Wrap("read availability resources", err)
		}
		if due(v) {
			out = append(out, v)
		}
	}
	return out, postgres.Wrap("read availability resources", rows.Err())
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

func (s *Cache) AIOAvailability(ctx context.Context, service, account string, hashes []string, window model.AvailabilityWindow) ([]model.AIOAvailability, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.hash,a.cached,a.checked_at,a.files FROM aiosources.aio_availability a WHERE a.service=$5 AND a.account=$6 AND a.hash=ANY($7) AND `+usableSQL, windowArgs(window, service, account, hashes)...)
	if err != nil {
		return nil, postgres.Wrap("read availability", err)
	}
	return scanAvailabilityRows(rows, "read availability")
}
func (s *Cache) SaveAIOAvailability(ctx context.Context, service, account string, v model.AIOAvailability) error {
	return s.SaveAIOAvailabilityBatch(ctx, service, account, []model.AIOAvailability{v})
}

// SaveAIOAvailabilityBatch persists availability observations in canonical hash
// order with pure-database retries. Account and shared writes share one
// transaction whenever shared rows are written or multiple items are supplied.
func (s *Cache) SaveAIOAvailabilityBatch(ctx context.Context, service, account string, items []model.AIOAvailability) error {
	if len(items) == 0 {
		return nil
	}
	if service == "" || account == "" {
		return model.ErrInvalid
	}
	const accountSQL = `WITH generation AS MATERIALIZED(SELECT 1 FROM aiosources.aio_cache_state WHERE singleton AND cache_generation=$7 FOR SHARE)
INSERT INTO aiosources.aio_availability(service,account,hash,cached,checked_at,files) SELECT $1,$2,$3,$4,$5,$6 FROM generation ON CONFLICT(service,account,hash) DO UPDATE SET cached=EXCLUDED.cached,checked_at=EXCLUDED.checked_at,files=EXCLUDED.files WHERE aiosources.aio_availability.checked_at<=EXCLUDED.checked_at`

	type preparedAvailability struct {
		item      model.AIOAvailability
		lowerHash string
		filesJSON []byte
	}
	prepared := make([]preparedAvailability, len(items))
	for i, v := range items {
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
		prepared[i] = preparedAvailability{
			item:      v,
			lowerHash: strings.ToLower(v.Hash),
			filesJSON: b,
		}
	}
	if len(prepared) == 1 && !prepared[0].item.Shareable {
		entry := prepared[0]
		v := entry.item
		return postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
			_, err := s.pool.Exec(ctx, accountSQL, service, account, v.Hash, v.Cached, v.CheckedAt, entry.filesJSON, v.Generation)
			return postgres.Wrap("save availability", err)
		})
	}
	slices.SortStableFunc(prepared, func(a, b preparedAvailability) int {
		return strings.Compare(a.lowerHash, b.lowerHash)
	})
	return postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		var batch pgx.Batch
		for _, entry := range prepared {
			v := entry.item
			batch.Queue(accountSQL, service, account, v.Hash, v.Cached, v.CheckedAt, entry.filesJSON, v.Generation)
		}
		for _, entry := range prepared {
			v := entry.item
			if v.Shareable {
				batch.Queue(sharedAvailabilityUpsertSQL, service, entry.lowerHash, v.Cached, v.CheckedAt, entry.filesJSON, v.Generation)
			}
		}
		return postgres.WithTx(ctx, s.pool, "save availability batch", func(tx pgx.Tx) error {
			return postgres.ExecBatch(ctx, tx, &batch, "save availability batch")
		})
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
	return postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		return postgres.WithTx(ctx, s.worker, "reset availability cache", func(tx pgx.Tx) error {
			for _, statement := range []string{
				`SELECT cache_generation FROM aiosources.aio_cache_state WHERE singleton FOR UPDATE`,
				`DELETE FROM aiosources.aio_availability`,
				`DELETE FROM aiosources.aio_shared_availability`,
				`DELETE FROM aiosources.aio_tracker_seeders`,
				`DELETE FROM aiosources.aio_resources`,
				`DELETE FROM aiosources.aio_accepted_releases`,
				`UPDATE aiosources.aio_cache_state SET cache_generation=cache_generation+1 WHERE singleton`,
			} {
				if _, err := tx.Exec(ctx, statement); err != nil {
					return postgres.Wrap("reset availability cache", err)
				}
			}
			return nil
		})
	})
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
