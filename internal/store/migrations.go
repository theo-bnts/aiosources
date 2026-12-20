package store

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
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

var errUpgradeRequired = errors.New("AIOSources 2.6 or later is required before upgrading to 2.7. Upgrade this installation to the latest 2.6 build first, then retry. Your existing data has not been changed")

type migration struct {
	version int
	sql     string
}

//go:embed migrations/*.sql
var migrationFiles embed.FS

var initialSchema, migrations = loadMigrations()

// ReadDir sorts by filename. Four-digit prefixes enforce a continuous history
// and keep duplicate or missing versions from reaching a database. The exact
// bytes, including whitespace, form the checksum stored by previous releases.
func loadMigrations() (string, []migration) {
	entries, err := migrationFiles.ReadDir("migrations")
	if err != nil {
		panic(err)
	}
	if len(entries) < 2 {
		panic("incomplete embedded schema history")
	}
	history := make([]migration, len(entries))
	for i, entry := range entries {
		version := minimumSchemaVersion + i
		if !strings.HasPrefix(entry.Name(), fmt.Sprintf("%04d_", version)) {
			panic(fmt.Sprintf("expected migration %04d, found %s", version, entry.Name()))
		}
		data, err := migrationFiles.ReadFile("migrations/" + entry.Name())
		if err != nil {
			panic(err)
		}
		if len(data) == 0 {
			panic("empty migration " + entry.Name())
		}
		history[i] = migration{version: version, sql: string(data)}
	}
	return history[0].sql, history[1:]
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
		return postgres.Wrap("begin schema migration", err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1,$2)", migrationLockNamespace, migrationLockID); err != nil {
		return postgres.Wrap("lock schema migration", err)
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
		return postgres.Wrap("inspect application schema", err)
	}
	if !metadata && (occupied || firstGeneration) {
		return errUpgradeRequired
	}
	if _, err = tx.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS aiosources;
CREATE TABLE IF NOT EXISTS aiosources.schema_migrations(version INTEGER PRIMARY KEY,checksum TEXT NOT NULL,applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return postgres.Wrap("initialize schema migration", err)
	}
	var installed int
	if err = tx.QueryRow(ctx, `SELECT COALESCE(max(version),0) FROM aiosources.schema_migrations`).Scan(&installed); err != nil {
		return postgres.Wrap("read installed schema version", err)
	}
	if installed > LatestSchemaVersion() {
		return errors.New("the database was upgraded by a newer application version")
	}
	if metadata && installed < minimumSchemaVersion {
		return errUpgradeRequired
	}
	if !metadata {
		if _, err = tx.Exec(ctx, initialSchema); err != nil {
			return postgres.Wrap("initialize application database", err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO aiosources.schema_migrations(version,checksum) VALUES($1,$2)`, minimumSchemaVersion, schemaChecksum(initialSchema)); err != nil {
			return postgres.Wrap("record schema baseline", err)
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
			return postgres.Wrap("read schema migration", err)
		}
		if m.version <= installed {
			return errors.New("application schema migration history is incomplete")
		}
		if _, err = tx.Exec(ctx, m.sql); err != nil {
			return postgres.Wrap("apply schema migration", err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO aiosources.schema_migrations(version,checksum) VALUES($1,$2)`, m.version, checksum); err != nil {
			return postgres.Wrap("record schema migration", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return postgres.Wrap("commit schema migration", err)
	}
	s.invalidateConfigCaches()
	return nil
}

// Verify the released 2.6 history once before replacing its obsolete entries by
// the baseline. Fingerprints retain integrity checking without shipping old SQL.
func consolidateSchemaBaseline(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `SELECT version,checksum FROM aiosources.schema_migrations WHERE version<=$1 ORDER BY version`, minimumSchemaVersion)
	if err != nil {
		return postgres.Wrap("read schema baseline", err)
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
			return postgres.Wrap("read schema baseline", err)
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
		return postgres.Wrap("read schema baseline", err)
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
		return postgres.Wrap("consolidate schema baseline", err)
	}
	if _, err = tx.Exec(ctx, `UPDATE aiosources.schema_migrations SET checksum=$2 WHERE version=$1`, minimumSchemaVersion, schemaChecksum(initialSchema)); err != nil {
		return postgres.Wrap("record schema baseline", err)
	}
	return nil
}
