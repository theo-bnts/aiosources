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
const minimumSchemaVersion = 89 // The first AIOSources 2.3.0 release.

//go:embed schema.sql
var initialSchema string

var errUpgradeRequired = errors.New("AIOSources 2.3 or later is required before upgrading to 2.6. Upgrade this installation to the latest 2.3 build first, then retry. Your existing data has not been changed")

var migrations = []struct {
	version int
	sql     string
}{
	{90, storageControlsSchema},
	{91, directCatalogSchema},
	{92, compoundMatchingSchema},
	{93, `COMMENT ON SCHEMA aiosources IS 'AIOSources application data';`},
	{94, localizedPostersSchema},
	{95, gamesSchema},
	{96, trustedUsersSchema},
	{97, usersAccessSchema},
	{98, accessLimitsSchema},
	{99, connectionTimeoutsSchema},
	{100, releaseCorrespondencesSchema},
	{101, originalLanguageSchema},
	{102, musicSchema},
	{103, softwareSchema},
	{104, repairCatalogSyncCheckpoints},
	{105, trendingIndexSchema},
	{106, trendingEpisodeKeySchema},
	{107, trendingSnapshotSchema},
	{108, diagnosticStatusIndexSchema},
	{109, metadataFiltersSchema},
	{110, trendingAccessSchema},
	{111, releaseAlertsSchema},
	{112, stabilitySchema},
	{113, performanceSchema},
	{114, trackerSeedersSchema},
	{115, collectionStateSchema},
	{116, stremioDefaultsSchema},
	{117, softwareIconsSchema},
}

// Older workers could advance the visible MusicBrainz snapshot before the
// import committed, or leave changed software staging behind saved cursors.
const repairCatalogSyncCheckpoints = `
ALTER TABLE aiosources.mb_release_years ADD COLUMN occurrences INTEGER;
UPDATE aiosources.mb_state SET needs_export=TRUE,recovery_reason=''
 WHERE phase IN ('dump','covers','projecting','cleanup','recovery')
 OR (snapshot<>'' AND (last_import IS NULL OR snapshot_at>last_import));
UPDATE aiosources.sw_sync_state SET needs_full_import=TRUE
 WHERE phase<>'idle' OR (error<>'' AND position>0);
`

func schemaChecksum(sql string) string {
	sum := sha256.Sum256([]byte(sql))
	digest := hex.EncodeToString(sum[:])
	// Migration 106 changed only an example in a SQL comment. Preserve the
	// published ledger entry for this exact revision, including on fresh installs.
	if digest == "35a039d3acf4ef2e5c3f39dfa050126ef8850c26f98334a1ceb23943ded85ade" {
		return "fffe71a655b2aa71c33160a9bb072e7ddaf77f151cb8a053b13fd186d7e6f7f8"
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
	if !metadata && version >= 97 {
		if _, err = tx.Exec(ctx, `UPDATE aiosources.aio_public_access SET search_enabled=true,stremio_enabled=true,torznab_enabled=true,catalog_enabled=true WHERE singleton`); err != nil {
			return databaseError("initialize access permissions", err)
		}
	}
	if !metadata && version >= 110 {
		if _, err = tx.Exec(ctx, `UPDATE aiosources.aio_public_access SET trending_enabled=true WHERE singleton`); err != nil {
			return databaseError("initialize trending access permission", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return databaseError("commit schema migration", err)
	}
	s.invalidateConfigCaches()
	return nil
}

// Verify the released 2.3 history once before replacing its obsolete entries by
// the baseline. Fingerprints retain integrity checking without shipping old SQL.
func consolidateSchemaBaseline(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `SELECT version,checksum FROM aiosources.schema_migrations WHERE version<=$1 ORDER BY version`, minimumSchemaVersion)
	if err != nil {
		return databaseError("read schema baseline", err)
	}
	defer rows.Close()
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
		if version != count && count != 1 {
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
	const expected = "4a927ac47f3ff42ad7f4a9c0c6637d8e1b567e9e6c02a06a400c76462cafdc5f"
	if count != minimumSchemaVersion || schemaChecksum(history.String()) != expected {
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
