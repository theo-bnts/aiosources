package store

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func DefaultAIOConfig() model.AIOConfig {
	return model.AIOConfig{
		Revision:                 1,
		IGDBMinutes:              15,
		IGDBRequestsPerSecond:    3,
		IGDBReconcileDays:        7,
		SoftwareMinutes:          360,
		SoftwareIncludeNVD:       true,
		SoftwareExcludePlugins:   true,
		SoftwareIncludeOS:        false,
		SoftwareIncludeIcons:     true,
		SoftwarePlatforms:        []string{"windows", "macos", "linux", "android", "ios"},
		OpenLibraryMinutes:       15,
		OpenLibraryRelevantOnly:  true,
		OpenLibraryLanguages:     []string{},
		MusicBrainzMinutes:       60,
		MusicBrainzOfficialOnly:  true,
		MusicBrainzExcludeSpoken: true,
		MusicBrainzIncludeCovers: true,
		MusicBrainzTypes:         []string{"album", "ep", "single"},
		MusicBrainzLanguages:     []string{},
		AutoSync:                 true,
		AutoMatch:                true,
		AutoSeeders:              true,
		AutoCache:                true,
		SyncMinutes:              15,
		MatchSeconds:             30,
		TMDBRequestsPerSecond:    35,
		CacheMinutes:             4320,
		ResponseSeconds:          20,
		Trackers:                 map[string]model.AIOTracker{},
	}
}
func (s *Store) AIOConfigCached(ctx context.Context) (model.AIOConfig, error) {
	value, err := s.aioConfigCache.Get(ctx, time.Second, s.AIOConfig)
	if err != nil {
		return model.AIOConfig{}, err
	}
	return cloneAIOConfig(value), nil
}

func (s *Store) AIOConfig(ctx context.Context) (model.AIOConfig, error) {
	return readAIOConfig(ctx, s.pool)
}

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// A query already holding a transaction must read configuration through that
// transaction instead of waiting for another connection from the same pool.
func readAIOConfig(ctx context.Context, reader rowQuerier) (model.AIOConfig, error) {
	c := DefaultAIOConfig()
	var v string
	err := reader.QueryRow(ctx, "SELECT value FROM aiosources.settings WHERE key=$1", "aiosource.config.v2").Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return c, postgres.Wrap("read application setting", err)
	}
	if err = json.Unmarshal([]byte(v), &c); err != nil {
		return c, errors.New("invalid AIOSources configuration")
	}
	if c.Trackers == nil {
		c.Trackers = map[string]model.AIOTracker{}
	}
	if c.OpenLibraryLanguages == nil {
		c.OpenLibraryLanguages = []string{}
	}
	if len(c.MusicBrainzTypes) == 0 {
		c.MusicBrainzTypes = []string{"album", "ep", "single"}
	}
	if c.MusicBrainzLanguages == nil {
		c.MusicBrainzLanguages = []string{}
	}
	if len(c.SoftwarePlatforms) == 0 {
		c.SoftwarePlatforms = []string{"windows", "macos", "linux", "android", "ios"}
	}
	return c, nil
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
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", postgres.ProviderLockKey("aiosource.config.v2")); err != nil {
		return postgres.Wrap("lock AIOSources configuration", err)
	}
	old, err := readAIOConfig(ctx, tx)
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
	tag, err := tx.Exec(ctx, `INSERT INTO aiosources.settings(key,value) SELECT 'aiosource.config.v2',$1 WHERE $2::bigint=1 OR EXISTS(SELECT 1 FROM aiosources.settings WHERE key='aiosource.config.v2') ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value WHERE (aiosources.settings.value::jsonb->>'revision')::bigint=$2`, string(b), expected)
	if err != nil {
		return postgres.Wrap("save AIOSources configuration", err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrConflict
	}
	if BookSelectionKey(old) != BookSelectionKey(c) {
		if err = prepareBookImport(ctx, tx, c); err != nil {
			return err
		}
	}
	if MusicSelectionKey(old) != MusicSelectionKey(c) {
		if err = prepareMusicImport(ctx, tx, c); err != nil {
			return err
		}
	}
	if SoftwareSelectionKey(old) != SoftwareSelectionKey(c) {
		if err = prepareSoftwareImport(ctx, tx, c, !old.SoftwareIncludeNVD && c.SoftwareIncludeNVD); err != nil {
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
func (s *Store) ResetAIOMapping(ctx context.Context) error {
	_, err := s.workerPool().Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE;DELETE FROM aiosources.aio_release_groups;DELETE FROM aiosources.aio_release_correspondence_queue;DELETE FROM aiosources.aio_matches;DELETE FROM aiosources.aio_match_queue;INSERT INTO aiosources.aio_match_queue(provider_id,source_id) SELECT provider_id,source_id FROM aiosources.torrents;UPDATE aiosources.aio_state SET metadata_generation=metadata_generation+1,last_match=NULL`)
	if err != nil {
		return postgres.Wrap("reset correspondence", err)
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
	key := postgres.ProviderLockKey("aiosource:" + name)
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

func (s *Store) AIOCandidateGeneration(ctx context.Context) (int64, error) {
	var n int64
	err := s.workerPool().QueryRow(ctx, `SELECT metadata_generation FROM aiosources.aio_state`).Scan(&n)
	return n, postgres.Wrap("read candidate generation", err)
}
