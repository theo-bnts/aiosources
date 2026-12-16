package store

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Keep the advisory lock namespace and object IDs stable across releases.
// Global transaction lock order:
//
//	sourceDataLockID (5) -> historyCleanupLockID (4) -> catalogPublicationLockID (3)
//	-> catalogJournalOrderLockID (7) / catalogPolicyLockID (9)
//	-> recipient rows (aio_public_access, public_catalog_policy, shares, trusted_users)
//	-> aio_state -> aio_cache_state -> catalogEntityIndexLockID (8).
const (
	migrationLockNamespace    int32 = 1768843109
	migrationLockID           int32 = 1
	legacyImportLockID        int32 = 2
	catalogPublicationLockID  int32 = 3
	historyCleanupLockID      int32 = 4
	sourceDataLockID          int32 = 5
	catalogJournalOrderLockID int32 = 7
	catalogEntityIndexLockID  int32 = 8
	catalogPolicyLockID       int32 = 9
	trendingSnapshotLockID    int32 = 10
	databaseRestoreLockID     int32 = 11
)

const applicationSchema = "aiosources"
const minimumSchemaVersion = 112 // The first AIOSources 2.6.0 release.

//go:embed schema.sql
var initialSchema string

var errUpgradeRequired = errors.New("AIOSources 2.6 or later is required before upgrading to 2.7. Upgrade this installation to the latest 2.6 build first, then retry. Your existing data has not been changed")

var migrations = []struct {
	version int
	sql     string
}{
	{113, performanceSchema},
	{114, trackerSeedersSchema},
	{115, collectionStateSchema},
	{116, stremioDefaultsSchema},
	{117, softwareIconsSchema},
	{118, virustotalAndScopedRoutingSchema},
	{119, aioMetadataChangesSchema},
	{120, `
ALTER TABLE aiosources.aio_public_access ADD COLUMN seeders_enabled boolean NOT NULL DEFAULT true;
UPDATE aiosources.trusted_users SET permissions = permissions || '{"seeders_enabled":true}'::jsonb
 WHERE NOT (permissions ? 'seeders_enabled');
`},
	{121, gameCountsSchema},
	{122, timeoutDefaultsSchema},
	{123, decisionLookupSchema},
	{124, catalogReadSchema},
	{125, statsCountsSchema},
	{126, statsCountsV2Schema},
	// Public visitors must opt in to tracker seeder checks. Trusted accounts
	// keep their permission and the instance automatic-check setting.
	{127, `
ALTER TABLE aiosources.aio_public_access ALTER COLUMN seeders_enabled SET DEFAULT false;
UPDATE aiosources.aio_public_access SET seeders_enabled=false WHERE singleton AND seeders_enabled;
`},
	// Revisit only automatic misses affected by source encoding, identifier
	// formats, release labels or initial imports. Discovery and eligibility
	// stay in the normal worker. Keep existing decisions and queue versions.
	{128, `
INSERT INTO aiosources.aio_match_queue(provider_id,source_id)
SELECT m.provider_id,m.source_id
FROM aiosources.aio_matches m JOIN aiosources.torrents t USING(provider_id,source_id)
CROSS JOIN LATERAL (SELECT coalesce(t.fields->>'title',t.fields->>'name','') AS title) src
WHERE m.status='unmatched'
  AND NOT EXISTS (SELECT 1 FROM aiosources.aio_match_reviews r
    WHERE r.provider_id=m.provider_id AND r.source_id=m.source_id AND r.active)
  AND (m.reason IN ('source ID conflict','music information not ready','software information not ready','book information not ready')
    OR src.title ~ '[ÃÂâ]'
    OR (m.media_hint='' AND lower(coalesce(t.fields->>'media_type',t.fields->>'type')) IN ('music','audio','album','mp3','flac','lossless'))
    OR (m.media_hint='music' AND (src.title ~ '[._](19|20)[0-9]{2}[._]|[[:space:]][–—-][[:space:]]'
      OR t.fields ?| ARRAY['media_type','type','artist']))
    OR (m.media_hint='game' AND src.title ~* '(chd|cso|rvz|wbfs)$|\[win ')
    OR (m.media_hint='software' AND src.title ~ '^\s*[\[(]')
    OR (m.media_hint='book' AND (m.book_kind='audiobook' OR src.title ~* '(18|19|20|21)[0-9]{2}[ ._]+epub|k(bps|b/s)')))
ON CONFLICT DO NOTHING;
`},
}

func schemaChecksum(sql string) string {
	sum := sha256.Sum256([]byte(sql))
	digest := hex.EncodeToString(sum[:])
	// Migration 112 changed only an example in a SQL comment. Preserve the
	// published ledger entry for this exact revision, including on fresh installs.
	if digest == "493daae7ba7f78c049153e4695ca8f233211cdb302b0d431e0948cf3628db8f2" {
		return "9751a4df5f97615553e4a433c020c724f14c6ee2359654e9321994b5f6aeef09"
	}
	return digest
}

// LatestSchemaVersion is the newest schema this binary can migrate and read.
func LatestSchemaVersion() int { return migrations[len(migrations)-1].version }
func (s *Store) Migrate(ctx context.Context) error {
	return s.migrateThrough(ctx, LatestSchemaVersion())
}

func (s *Store) migrateThrough(ctx context.Context, version int) error {
	return s.migrateVersion(ctx, version, true)
}

func (s *Store) migrateRestoredSchema(ctx context.Context) error {
	return s.migrateVersion(ctx, LatestSchemaVersion(), false)
}

func (s *Store) migrateVersion(ctx context.Context, version int, recoverRestore bool) error {
	if version < minimumSchemaVersion || version > LatestSchemaVersion() {
		return errUpgradeRequired
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return databaseError("begin schema migration", err)
	}
	defer rollback(tx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1,$2)", migrationLockNamespace, migrationLockID); err != nil {
		return databaseError("lock schema migration", err)
	}
	if recoverRestore {
		if err = recoverInterruptedDatabaseRestore(ctx, tx); err != nil {
			return err
		}
	}
	var metadata, occupied, firstGeneration bool
	if err = tx.QueryRow(ctx, `SELECT to_regclass('aiosources.schema_migrations') IS NOT NULL,
 EXISTS(SELECT 1 FROM pg_class WHERE relnamespace=to_regnamespace('aiosources')),
 to_regclass('public.torrents') IS NOT NULL`).Scan(&metadata, &occupied, &firstGeneration); err != nil {
		return databaseError("inspect application schema", err)
	}
	if !metadata && (occupied || firstGeneration) {
		return errUpgradeRequired
	}
	if _, err = tx.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS aiosources;
CREATE TABLE IF NOT EXISTS aiosources.schema_migrations(version INTEGER PRIMARY KEY,checksum TEXT NOT NULL,applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return databaseError("initialize schema migration", err)
	}
	var installed int
	if err = tx.QueryRow(ctx, `SELECT COALESCE(max(version),0) FROM aiosources.schema_migrations`).Scan(&installed); err != nil {
		return databaseError("read installed schema version", err)
	}
	if installed > LatestSchemaVersion() {
		return errors.New("the database was upgraded by a newer application version")
	}
	if metadata && installed < minimumSchemaVersion {
		return errUpgradeRequired
	}
	if !metadata {
		if _, err = tx.Exec(ctx, initialSchema); err != nil {
			return databaseError("initialize application database", err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO aiosources.schema_migrations(version,checksum) VALUES($1,$2)`, minimumSchemaVersion, schemaChecksum(initialSchema)); err != nil {
			return databaseError("record schema baseline", err)
		}
		installed = minimumSchemaVersion
	} else if err = consolidateSchemaBaseline(ctx, tx); err != nil {
		return err
	}
	for _, m := range migrations {
		if m.version > version {
			break
		}
		checksum := schemaChecksum(m.sql)
		var previous string
		err = tx.QueryRow(ctx, `SELECT checksum FROM aiosources.schema_migrations WHERE version=$1`, m.version).Scan(&previous)
		if err == nil {
			if previous != checksum {
				return errors.New("application schema migration checksum mismatch")
			}
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return databaseError("read schema migration", err)
		}
		if m.version <= installed {
			return errors.New("application schema migration history is incomplete")
		}
		if _, err = tx.Exec(ctx, m.sql); err != nil {
			return databaseError("apply schema migration", err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO aiosources.schema_migrations(version,checksum) VALUES($1,$2)`, m.version, checksum); err != nil {
			return databaseError("record schema migration", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return databaseError("commit schema migration", err)
	}
	s.invalidateConfigCaches()
	return nil
}

// Verify the released 2.6 history once before replacing its obsolete entries by
// the baseline. Fingerprints retain integrity checking without shipping old SQL.
func consolidateSchemaBaseline(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `SELECT version,checksum FROM aiosources.schema_migrations WHERE version<=$1 ORDER BY version`, minimumSchemaVersion)
	if err != nil {
		return databaseError("read schema baseline", err)
	}
	defer rows.Close()
	const previousBaselineVersion = 89
	const expectedCount = minimumSchemaVersion - previousBaselineVersion + 1
	var history strings.Builder
	count := 0
	baseline := false
	for rows.Next() {
		var version int
		var checksum string
		if err = rows.Scan(&version, &checksum); err != nil {
			return databaseError("read schema baseline", err)
		}
		count++
		if version != previousBaselineVersion+count-1 && count != 1 {
			return errors.New("application schema migration history is incomplete")
		}
		if version == minimumSchemaVersion && checksum == schemaChecksum(initialSchema) {
			baseline = true
		}
		fmt.Fprintf(&history, "%d:%s\n", version, checksum)
	}
	if err = rows.Err(); err != nil {
		return databaseError("read schema baseline", err)
	}
	rows.Close()
	if baseline && count == 1 {
		return nil
	}
	const expected = "d22b0c37c4a3f3136c80b6375ad7ff96f295f827bdfa909ed2dc39c21742d81d"
	if count != expectedCount || schemaChecksum(history.String()) != expected {
		return errors.New("application schema baseline checksum mismatch")
	}
	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.schema_migrations WHERE version<$1`, minimumSchemaVersion); err != nil {
		return databaseError("consolidate schema baseline", err)
	}
	if _, err = tx.Exec(ctx, `UPDATE aiosources.schema_migrations SET checksum=$2 WHERE version=$1`, minimumSchemaVersion, schemaChecksum(initialSchema)); err != nil {
		return databaseError("record schema baseline", err)
	}
	return nil
}
