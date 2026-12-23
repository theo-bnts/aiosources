package store

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/software"
	"github.com/theo-bnts/aiosources/internal/store/internal/metadata"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/settings"
)

func (s *Store) AIOConfigCached(ctx context.Context) (model.AIOConfig, error) {
	value, err := s.aioConfigCache.Get(ctx, time.Second, s.AIOConfig)
	if err != nil {
		return model.AIOConfig{}, err
	}
	return cloneAIOConfig(value), nil
}

func (s *Store) AIOConfig(ctx context.Context) (model.AIOConfig, error) {
	return settings.ReadAIOConfig(ctx, s.pool)
}

func (s *Store) SetAIOConfig(ctx context.Context, c model.AIOConfig) error {
	return s.SetAIOConfigAndSecrets(ctx, c, nil)
}

// SetAIOConfigAndSecrets publishes migrated encrypted credentials and their
// references atomically. A stale revision never leaves unreferenced secrets.
func (s *Store) SetAIOConfigAndSecrets(ctx context.Context, c model.AIOConfig, encrypted map[string][]byte) error {
	expected := c.Revision
	c.Revision++
	if expected < 1 || len(c.Trackers) > 1000 || len(c.OpenLibraryLanguages) > 100 || len(c.MusicBrainzLanguages) > 100 || len(c.MusicBrainzTypes) > 10 || len(c.SoftwarePlatforms) > 10 {
		return model.ErrInvalid
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin AIOSources configuration", err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", postgres.ProviderLockKey("aiosources.config.v2")); err != nil {
		return postgres.Wrap("lock AIOSources configuration", err)
	}
	old, err := settings.ReadAIOConfig(ctx, tx)
	if err != nil {
		return err
	}
	if old.Revision != expected {
		return model.ErrConflict
	}
	refs := c.SecretReferences()
	for _, t := range c.Trackers {
		refs = append(refs, t.AnnounceSecret, t.PasskeySecret)
	}
	for name, ciphertext := range encrypted {
		if len(ciphertext) == 0 {
			return model.ErrInvalid
		}
		referenced := false
		for _, ref := range refs {
			referenced = referenced || ref == name
		}
		if !referenced {
			return model.ErrInvalid
		}
		tag, err := tx.Exec(ctx, `INSERT INTO aiosources.secrets(name,ciphertext) VALUES($1,$2) ON CONFLICT DO NOTHING`, name, ciphertext)
		if err != nil {
			return postgres.Wrap("create migrated announce secret", err)
		}
		if tag.RowsAffected() != 1 {
			return model.ErrConflict
		}
	}
	if err = postgres.LockSecretReferences(ctx, tx, refs, nil, "lock configured secret"); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO aiosources.settings(key,value) SELECT 'aiosources.config.v2',$1 WHERE $2::bigint=1 OR EXISTS(SELECT 1 FROM aiosources.settings WHERE key='aiosources.config.v2') ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value WHERE (aiosources.settings.value::jsonb->>'revision')::bigint=$2`, string(b), expected)
	if err != nil {
		return postgres.Wrap("save AIOSources configuration", err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrConflict
	}
	if books.SelectionFromConfig(old).Key() != books.SelectionFromConfig(c).Key() {
		if err = metadata.PrepareBookImportTx(ctx, tx, c); err != nil {
			return err
		}
	}
	if music.SelectionFromConfig(old).Key() != music.SelectionFromConfig(c).Key() {
		if err = metadata.PrepareMusicImportTx(ctx, tx, c); err != nil {
			return err
		}
	}
	if software.SelectionFromConfig(old).Key() != software.SelectionFromConfig(c).Key() {
		if err = metadata.PrepareSoftwareImportTx(ctx, tx, c, !old.SoftwareIncludeNVD && c.SoftwareIncludeNVD); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return postgres.Wrap("commit AIOSources configuration", err)
	}
	s.aioConfigCache.Invalidate()
	return nil
}

const videoScheduleColumns = `(SELECT count(*) FROM aiosources.aio_metadata_jobs),
 EXISTS(SELECT 1 FROM aiosources.aio_metadata_jobs WHERE next_attempt<=now()),
 last_sync,changes_through,inventory_date,sync_retry_at,sync_failures,sync_error,
 recovery_started_at,applied_through,provider_retry_at`
const aioUpdateStatusColumns = videoScheduleColumns + `,last_match,
 (SELECT count(*) FROM aiosources.aio_cleanup WHERE NOT failed),
 (SELECT count(*) FROM aiosources.aio_cleanup WHERE failed)`

const aioVideoCount = `SELECT COALESCE(sum(count),0)::bigint AS total FROM aiosources.aio_video_counts`
const videoBreakdownQuery = `SELECT COALESCE(sum(count),0)::bigint AS total, COALESCE(sum(count) FILTER (WHERE media_type='movie'),0)::bigint AS movies FROM aiosources.aio_video_counts`

const correspondenceCountsQuery = `SELECT
 COALESCE(sum(groups) FILTER (WHERE kind='groups'),0)::bigint AS groups,
 COALESCE(sum(members) FILTER (WHERE kind='groups'),0)::bigint AS members,
 COALESCE(sum(enriched) FILTER (WHERE kind='groups'),0)::bigint AS enriched,
 COALESCE(sum(pending) FILTER (WHERE kind='queue'),0)::bigint AS pending
FROM aiosources.aio_correspondence_counts`

// Metadata, correspondence and checkpoint totals read quickly without
// rescanning torrents; identification decision counts come from the shared
// singleflight/cached decisionCounts helper.
const aioStatusMetaQuery = `WITH video_counts AS MATERIALIZED (
` + aioVideoCount + `
), correspondence_counts AS MATERIALIZED (
` + correspondenceCountsQuery + `
) SELECT
video_counts.total+(SELECT works FROM aiosources.ol_import_state WHERE singleton)+(SELECT works FROM aiosources.igdb_state WHERE singleton)+(SELECT works FROM aiosources.sw_sync_state WHERE singleton)+(SELECT works FROM aiosources.mb_state WHERE singleton),video_counts.total,
correspondence_counts.pending,correspondence_counts.groups,correspondence_counts.members,correspondence_counts.enriched,
` + aioUpdateStatusColumns + ` FROM aiosources.aio_state CROSS JOIN video_counts CROSS JOIN correspondence_counts`

func videoScheduleTargets(v *model.AIOStatus) []any {
	return []any{&v.Pending, &v.MetadataDue, &v.LastSync, &v.ChangesThrough, &v.InventoryDate, &v.SyncRetryAt, &v.SyncFailures, &v.SyncError, &v.RecoveryStartedAt, &v.AppliedThrough, &v.ProviderRetryAt}
}

func aioUpdateStatusTargets(v *model.AIOStatus) []any {
	return append(videoScheduleTargets(v), &v.LastMatch, &v.CleanupPending, &v.CleanupFailed)
}

func (s *Store) VideoSchedule(ctx context.Context) (model.AIOStatus, error) {
	var v model.AIOStatus
	err := s.pool.QueryRow(ctx, `SELECT `+videoScheduleColumns+` FROM aiosources.aio_state`).Scan(videoScheduleTargets(&v)...)
	return v, postgres.Wrap("read video update schedule", err)
}

func (s *Store) VideoCounts(ctx context.Context) (model.AIOStatus, error) {
	var v model.AIOStatus
	err := s.pool.QueryRow(ctx, videoBreakdownQuery).Scan(&v.VideoWorks, &v.VideoMovies)
	return v, postgres.Wrap("count video catalog entries", err)
}

// IdentificationSummary uses the same queue existence checks as the scheduler.
// It can be displayed before the independent torrent coverage scan completes.
func (s *Store) IdentificationSummary(ctx context.Context) (model.AIOStatus, error) {
	var v model.AIOStatus
	err := s.pool.QueryRow(ctx, `SELECT last_match,
 CASE WHEN EXISTS(SELECT 1 FROM aiosources.aio_works) THEN 1 ELSE 0 END,
 CASE WHEN EXISTS(SELECT 1 FROM aiosources.aio_match_queue) THEN 1 ELSE 0 END,
 c.pending,c.groups,c.members,c.enriched
 FROM aiosources.aio_state CROSS JOIN (`+correspondenceCountsQuery+`) c`).Scan(
		&v.LastMatch, &v.Works, &v.MatchingPending, &v.CorrespondencesPending,
		&v.CorrespondenceGroups, &v.CorrespondenceMembers, &v.CorrespondenceEnriched)
	return v, postgres.Wrap("read identification summary", err)
}

func (s *Store) IdentificationCoverage(ctx context.Context) (model.AIOStatus, error) {
	var v model.AIOStatus
	counts, err := s.decisionCounts(ctx)
	if err != nil {
		return v, err
	}
	v.Matched = counts.totals.matched
	v.MatchedByType = counts.matchedByType
	v.Ambiguous = counts.totals.ambiguous
	v.Unmatched = counts.totals.unmatched
	v.MatchingPending = counts.totals.pending
	return v, nil
}

func (s *Store) AIOStatus(ctx context.Context) (model.AIOStatus, error) {
	v, err := s.IdentificationCoverage(ctx)
	if err != nil {
		return v, err
	}
	targets := append([]any{&v.Works, &v.VideoWorks, &v.CorrespondencesPending, &v.CorrespondenceGroups, &v.CorrespondenceMembers, &v.CorrespondenceEnriched}, aioUpdateStatusTargets(&v)...)
	err = s.pool.QueryRow(ctx, aioStatusMetaQuery).Scan(targets...)
	return v, postgres.Wrap("read AIOSources status", err)
}

// Information pages need exact metadata counts and checkpoints, without deriving
// identification decisions for every imported torrent. Keep those scans scoped
// to Identification, which actually displays their results.
func (s *Store) AIOInformationStatus(ctx context.Context) (model.AIOStatus, error) {
	var v model.AIOStatus
	targets := append([]any{&v.Works, &v.VideoWorks, &v.VideoMovies}, aioUpdateStatusTargets(&v)...)
	err := s.pool.QueryRow(ctx, `WITH video_counts AS (`+videoBreakdownQuery+`)
SELECT video_counts.total+(SELECT works FROM aiosources.ol_import_state WHERE singleton)+(SELECT works FROM aiosources.igdb_state WHERE singleton)+(SELECT works FROM aiosources.sw_sync_state WHERE singleton)+(SELECT works FROM aiosources.mb_state WHERE singleton),video_counts.total,video_counts.movies,`+aioUpdateStatusColumns+`
FROM aiosources.aio_state CROSS JOIN video_counts`).Scan(targets...)
	return v, postgres.Wrap("read information statistics", err)
}

// Every automatic identification starts again under the saved thresholds.
const restartMatchingSQL = `UPDATE aiosources.aio_state SET metadata_generation=metadata_generation+1,last_match=NULL,
 matching_policy=(SELECT values FROM aiosources.runtime_settings WHERE section='matching')`

// ApplyMatchingPolicy queues the automatic identifications made with other
// thresholds than the saved ones. Manual reviews remain authoritative.
func (s *Store) ApplyMatchingPolicy(ctx context.Context) error {
	err := postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		return postgres.WithTx(ctx, s.workerPool(), "apply identification policy", func(tx pgx.Tx) error {
			// Wait for the running batch: it may still decide with the previous thresholds.
			if _, err := tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE`); err != nil {
				return postgres.Wrap("lock identification policy", err)
			}
			_, err := tx.Exec(ctx, `
DELETE FROM aiosources.aio_release_groups;
DELETE FROM aiosources.aio_release_correspondence_queue;
DELETE FROM aiosources.aio_matches m WHERE NOT EXISTS(SELECT 1 FROM aiosources.aio_match_reviews r WHERE r.provider_id=m.provider_id AND r.source_id=m.source_id AND r.active);
INSERT INTO aiosources.aio_match_queue(provider_id,source_id)
 SELECT t.provider_id,t.source_id FROM aiosources.torrents t WHERE NOT EXISTS(
 SELECT 1 FROM aiosources.aio_match_reviews r WHERE r.provider_id=t.provider_id AND r.source_id=t.source_id AND r.active)
 ORDER BY t.provider_id,t.source_id
 ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1;
`+restartMatchingSQL)
			return postgres.Wrap("queue identification policy review", err)
		})
	})
	if err != nil {
		return err
	}
	s.invalidateDecisionCounts()
	return nil
}

func (s *Store) ResetAIOMapping(ctx context.Context) error {
	err := postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		return postgres.WithTx(ctx, s.workerPool(), "reset correspondence", func(tx pgx.Tx) error {
			for _, statement := range []string{
				`SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE`,
				`DELETE FROM aiosources.aio_release_groups`,
				`DELETE FROM aiosources.aio_release_correspondence_queue`,
				`DELETE FROM aiosources.aio_matches`,
				`DELETE FROM aiosources.aio_match_queue`,
				`INSERT INTO aiosources.aio_match_queue(provider_id,source_id) SELECT provider_id,source_id FROM aiosources.torrents ORDER BY provider_id,source_id`,
				restartMatchingSQL,
			} {
				if _, err := tx.Exec(ctx, statement); err != nil {
					return postgres.Wrap("reset correspondence", err)
				}
			}
			return nil
		})
	})
	if err != nil {
		return err
	}
	s.invalidateDecisionCounts()
	return nil
}
func (s *Store) ResetAIOMetadata(ctx context.Context) error {
	return s.resetInformation(ctx, "metadata")
}

// A dedicated connection holds the session lock for the whole worker pass.
func (s *Store) AIOLock(ctx context.Context, name string) (func(), bool, error) {
	conn, err := pgx.ConnectConfig(ctx, s.pool.Config().ConnConfig.Copy())
	if err != nil {
		return nil, false, err
	}
	key := postgres.ProviderLockKey("aiosources:" + name)
	var locked bool
	if err = conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", key).Scan(&locked); err != nil || !locked {
		closeConnection(conn)
		return nil, false, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			// Confirm release before returning: closing the client socket alone
			// can leave a successor seeing the old server session's lock.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", key)
			closeConnection(conn)
		})
	}, true, nil
}
func (s *Store) Ping(ctx context.Context) error {
	return postgres.Wrap("check database", s.pool.Ping(ctx))
}
