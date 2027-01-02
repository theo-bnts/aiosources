package store

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const (
	restoreBackupSchema = "aiosources_restore_prev"
	pgDumpMagic         = "PGDMP"
)

// restoreRollbackTimeout leaves PostgreSQL time to finish a crash recovery that
// interrupted a restore.
var restoreRollbackTimeout = 5 * time.Minute

var (
	// ErrBackupToolUnavailable indicates pg_dump or pg_restore is missing or
	// incompatible with the connected PostgreSQL server major version.
	ErrBackupToolUnavailable = errors.New("PostgreSQL backup tools are unavailable")
	// ErrInvalidDatabaseArchive indicates the supplied file is not a valid
	// PostgreSQL custom archive containing an AIOSources schema.
	ErrInvalidDatabaseArchive = errors.New("invalid AIOSources database backup archive")
	// ErrRestoreRollbackPending indicates a failed restore whose previous schema
	// is preserved but only comes back at the next start.
	ErrRestoreRollbackPending = errors.New("previous database schema is waiting for a restart")
)

// BackupError pairs a sentinel error with a safe, user-facing explanation that
// never discloses database credentials, hostnames or raw SQL errors.
type BackupError struct {
	Sentinel error
	Message  string
}

func (e *BackupError) Error() string { return e.Message }
func (e *BackupError) Unwrap() error { return e.Sentinel }

// RestoreCallbacks coordinates application-level validation, authentication
// synchronization and progress reporting around a full schema restore.
type RestoreCallbacks struct {
	OnPhase         func(phase string)
	OnSchemaSwapped func(swapped bool)
	VerifyVault     func(ctx context.Context) error
	SyncAuth        func(ctx context.Context) error
}

var pgToolVersionRE = regexp.MustCompile(`\(PostgreSQL\)\s+(\d+)(?:\.(\d+))?`)

// buildPostgresEnv converts the configured DSN into libpq environment variables
// so credentials never appear in child command-line arguments and pgx-only pool
// query parameters never confuse libpq.
func buildPostgresEnv(databaseURL string, cfg *pgx.ConnConfig) []string {
	env := []string{
		"PGCONNECT_TIMEOUT=15",
		"PGPASSFILE=/dev/null",
		"PGSERVICEFILE=/dev/null",
		"PGAPPNAME=aiosources-database-backup",
		"LC_ALL=C",
		"LANG=C",
	}
	if cfg != nil {
		if cfg.Host != "" {
			env = append(env, "PGHOST="+cfg.Host)
		}
		if cfg.Port != 0 {
			env = append(env, "PGPORT="+strconv.Itoa(int(cfg.Port)))
		}
		if cfg.Database != "" {
			env = append(env, "PGDATABASE="+cfg.Database)
		}
		if cfg.User != "" {
			env = append(env, "PGUSER="+cfg.User)
		}
		if cfg.Password != "" {
			env = append(env, "PGPASSWORD="+cfg.Password)
		}
	}
	sslEnvMap := map[string]string{
		"sslmode":         "PGSSLMODE",
		"sslrootcert":     "PGSSLROOTCERT",
		"sslcert":         "PGSSLCERT",
		"sslkey":          "PGSSLKEY",
		"sslcertmode":     "PGSSLCERTMODE",
		"sslnegotiation":  "PGSSLNEGOTIATION",
		"channel_binding": "PGCHANNELBINDING",
	}
	if parsed, err := url.Parse(databaseURL); err == nil && (parsed.Scheme == "postgres" || parsed.Scheme == "postgresql") {
		query := parsed.Query()
		for param, envKey := range sslEnvMap {
			if value := strings.TrimSpace(query.Get(param)); value != "" {
				env = append(env, envKey+"="+value)
			}
		}
	} else {
		for _, field := range strings.Fields(databaseURL) {
			key, value, ok := strings.Cut(field, "=")
			if !ok {
				continue
			}
			if envKey, known := sslEnvMap[key]; known {
				value = strings.Trim(value, `"'`)
				if value != "" {
					env = append(env, envKey+"="+value)
				}
			}
		}
	}
	return env
}

// commandEnv constructs a minimal, clean environment for PostgreSQL child tools,
// deliberately omitting inherited PG* variables, DATABASE_URL, ADMIN_PASSWORD
// and MASTER_KEY.
func commandEnv(dbEnv []string, tempDir string) []string {
	env := make([]string, 0, len(dbEnv)+8)
	hasHome := false
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		switch key {
		case "PATH", "SSL_CERT_FILE", "SSL_CERT_DIR", "TZ":
			env = append(env, entry)
		case "HOME":
			hasHome = true
			env = append(env, entry)
		}
	}
	if !hasHome {
		env = append(env, "HOME=/tmp")
	}
	if tempDir != "" {
		env = append(env, "TMPDIR="+tempDir)
	}
	env = append(env, dbEnv...)
	return env
}

func (s *Store) serverMajorVersion(ctx context.Context) (int, error) {
	var raw string
	if err := s.pool.QueryRow(ctx, `SHOW server_version_num`).Scan(&raw); err != nil {
		return 0, postgres.Wrap("read PostgreSQL server version", err)
	}
	num, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || num < 10000 {
		return 0, errors.New("could not determine PostgreSQL server version")
	}
	return num / 10000, nil
}

type pgToolInfo struct {
	path    string
	version string
	major   int
}

func probePostgresTool(ctx context.Context, path string) (pgToolInfo, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, path, "--version")
	cmd.Env = commandEnv([]string{"LC_ALL=C", "LANG=C"}, "")
	out, err := cmd.Output()
	if err != nil {
		return pgToolInfo{}, err
	}
	matches := pgToolVersionRE.FindStringSubmatch(string(out))
	if len(matches) < 2 {
		return pgToolInfo{}, errors.New("unrecognized PostgreSQL client version")
	}
	major, err := strconv.Atoi(matches[1])
	if err != nil || major <= 0 {
		return pgToolInfo{}, errors.New("invalid PostgreSQL client version")
	}
	version := "PostgreSQL " + matches[1]
	if len(matches) >= 3 && matches[2] != "" {
		version += "." + matches[2]
	}
	return pgToolInfo{path: path, version: version, major: major}, nil
}

func candidateToolPaths(name string) []string {
	seen := map[string]bool{}
	var paths []string
	add := func(p string) {
		if p == "" {
			return
		}
		cleaned := filepath.Clean(p)
		if !seen[cleaned] {
			seen[cleaned] = true
			paths = append(paths, cleaned)
		}
	}
	if found, err := exec.LookPath(name); err == nil {
		add(found)
	}
	for _, fixed := range []string{"/usr/bin/" + name, "/usr/local/bin/" + name} {
		if info, err := os.Stat(fixed); err == nil && !info.IsDir() {
			add(fixed)
		}
	}
	for _, pattern := range []string{
		"/usr/lib/postgresql/*/bin/" + name,
		"/opt/homebrew/opt/postgresql@*/bin/" + name,
		"/usr/local/opt/postgresql@*/bin/" + name,
	} {
		matches, _ := filepath.Glob(pattern)
		sort.Sort(sort.Reverse(sort.StringSlice(matches)))
		for _, match := range matches {
			add(match)
		}
	}
	return paths
}

func locatePostgresTool(ctx context.Context, name string, minMajor int) (pgToolInfo, error) {
	var best pgToolInfo
	for _, candidate := range candidateToolPaths(name) {
		info, err := probePostgresTool(ctx, candidate)
		if err != nil {
			continue
		}
		if info.major >= minMajor {
			return info, nil
		}
		if info.major > best.major {
			best = info
		}
	}
	if best.major > 0 {
		return pgToolInfo{}, &BackupError{
			Sentinel: ErrBackupToolUnavailable,
			Message:  fmt.Sprintf("Installed %s (%s) is older than the PostgreSQL %d server.", name, best.version, minMajor),
		}
	}
	return pgToolInfo{}, &BackupError{
		Sentinel: ErrBackupToolUnavailable,
		Message:  fmt.Sprintf("%s is not installed on this server.", name),
	}
}

// DatabaseBackupTools inspects pg_dump and pg_restore availability against the
// connected PostgreSQL server version.
func (s *Store) DatabaseBackupTools(ctx context.Context) model.DatabaseBackupTools {
	serverMajor, err := s.serverMajorVersion(ctx)
	if err != nil {
		return model.DatabaseBackupTools{Reason: "Could not verify PostgreSQL server version."}
	}
	dumpTool, dumpErr := locatePostgresTool(ctx, "pg_dump", serverMajor)
	restoreTool, restoreErr := locatePostgresTool(ctx, "pg_restore", serverMajor)
	result := model.DatabaseBackupTools{
		ExportAvailable: dumpErr == nil,
		ImportAvailable: restoreErr == nil,
	}
	if dumpErr == nil {
		result.Version = dumpTool.version
	} else if restoreErr == nil {
		result.Version = restoreTool.version
	}
	switch {
	case dumpErr != nil && restoreErr != nil:
		result.Reason = dumpErr.Error()
	case dumpErr != nil:
		result.Reason = dumpErr.Error()
	case restoreErr != nil:
		result.Reason = restoreErr.Error()
	}
	return result
}

type boundedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if remaining := b.max - b.buf.Len(); remaining > 0 {
		if len(p) > remaining {
			_, _ = b.buf.Write(p[:remaining])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *boundedBuffer) String() string { return strings.TrimSpace(b.buf.String()) }

// ExportDatabase streams a compressed PostgreSQL custom-format dump (-Fc) of
// the aiosources schema directly to dst without staging to disk. onHeader is
// invoked only after pg_dump successfully produces its PGDMP signature so HTTP
// callers can still return JSON errors on startup/connection failures.
func (s *Store) ExportDatabase(ctx context.Context, dst io.Writer, onHeader func() error) error {
	if s.Restoring() {
		return model.ErrBusy
	}
	serverMajor, err := s.serverMajorVersion(ctx)
	if err != nil {
		return err
	}
	dumpTool, err := locatePostgresTool(ctx, "pg_dump", serverMajor)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(
		ctx,
		dumpTool.path,
		"--schema="+applicationSchema,
		"--format=custom",
		"--compress=1",
		"--no-owner",
		"--no-privileges",
		"--lock-wait-timeout=30000",
	)
	cmd.Env = commandEnv(s.connEnv, "")
	cmd.WaitDelay = 5 * time.Second
	stderr := &boundedBuffer{max: 16 << 10}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return errors.New("could not open pg_dump stream")
	}
	if err := cmd.Start(); err != nil {
		return &BackupError{Sentinel: ErrBackupToolUnavailable, Message: "Could not start pg_dump."}
	}

	var magic [5]byte
	if _, err := io.ReadFull(stdout, magic[:]); err != nil {
		_ = cmd.Wait()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		slog.Warn("Database export failed before streaming started", "stderr_bytes", len(stderr.String()))
		return errors.New("database export could not start")
	}
	if string(magic[:]) != pgDumpMagic {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return errors.New("pg_dump produced an unexpected output format")
	}
	if onHeader != nil {
		if err := onHeader(); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return err
		}
	}
	if _, err := dst.Write(magic[:]); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	buf := make([]byte, 64<<10)
	_, copyErr := io.CopyBuffer(dst, stdout, buf)
	waitErr := cmd.Wait()
	if copyErr != nil {
		return copyErr
	}
	if waitErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		slog.Warn("Database export finished with pg_dump error", "stderr_bytes", len(stderr.String()))
		return errors.New("database export did not complete cleanly")
	}
	return nil
}

// HasPGDumpMagic verifies the 5-byte PostgreSQL custom archive signature.
func HasPGDumpMagic(header []byte) bool {
	return len(header) >= len(pgDumpMagic) && string(header[:len(pgDumpMagic)]) == pgDumpMagic
}

// ValidateDatabaseArchive inspects a staged PostgreSQL custom archive with
// pg_restore --list before modifying the live database.
func (s *Store) ValidateDatabaseArchive(ctx context.Context, archivePath string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return &BackupError{Sentinel: ErrInvalidDatabaseArchive, Message: "Could not read the uploaded backup file."}
	}
	var magic [5]byte
	_, readErr := io.ReadFull(file, magic[:])
	_ = file.Close()
	if readErr != nil || !HasPGDumpMagic(magic[:]) {
		return &BackupError{Sentinel: ErrInvalidDatabaseArchive, Message: "The selected file is not a PostgreSQL custom backup archive (.dump)."}
	}
	serverMajor, err := s.serverMajorVersion(ctx)
	if err != nil {
		return err
	}
	restoreTool, err := locatePostgresTool(ctx, "pg_restore", serverMajor)
	if err != nil {
		return err
	}
	listCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(listCtx, restoreTool.path, "--list", archivePath)
	cmd.Env = commandEnv([]string{"LC_ALL=C", "LANG=C"}, "")
	cmd.WaitDelay = 5 * time.Second
	var stdout bytes.Buffer
	stderr := &boundedBuffer{max: 8 << 10}
	cmd.Stdout = &stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &BackupError{
			Sentinel: ErrInvalidDatabaseArchive,
			Message:  "The backup archive is unreadable, corrupted, or was created by an unsupported PostgreSQL version.",
		}
	}
	hasMigrationsTable, hasMigrationsData := parseBackupTOC(&stdout)
	if !hasMigrationsTable || !hasMigrationsData {
		return &BackupError{
			Sentinel: ErrInvalidDatabaseArchive,
			Message:  "This archive does not contain a valid AIOSources database schema (aiosources.schema_migrations).",
		}
	}
	return nil
}

func parseBackupTOC(r io.Reader) (hasMigrationsTable, hasMigrationsData bool) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ";") {
			continue
		}
		// Standard pg_restore --list entry:
		//   <dumpId>; <tableOid> <oid> <desc> <namespace> <tag> <owner>
		// Multi-word descriptions such as "TABLE DATA" are matched explicitly.
		parts := strings.Fields(line)
		if len(parts) < 6 {
			continue
		}
		if parts[3] == "TABLE" && parts[4] == applicationSchema && parts[5] == "schema_migrations" {
			hasMigrationsTable = true
		}
		if len(parts) >= 7 && parts[3] == "TABLE" && parts[4] == "DATA" && parts[5] == applicationSchema && parts[6] == "schema_migrations" {
			hasMigrationsData = true
		}
	}
	return hasMigrationsTable, hasMigrationsData
}

// recoverInterruptedDatabaseRestore runs inside Migrate() on startup so a hard
// process crash mid-restore automatically reinstates the previous schema, even
// if pg_restore already recreated aiosources.schema_migrations before failing.
func recoverInterruptedDatabaseRestore(ctx context.Context, tx pgx.Tx) error {
	var backupMigrations, currentMigrations, restoreInProgress bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('aiosources_restore_prev.schema_migrations') IS NOT NULL,
 to_regclass('aiosources.schema_migrations') IS NOT NULL,
 to_regclass('aiosources_restore_prev._restore_in_progress') IS NOT NULL`).Scan(&backupMigrations, &currentMigrations, &restoreInProgress); err != nil {
		return postgres.Wrap("inspect interrupted database restore", err)
	}
	if !backupMigrations || (!restoreInProgress && currentMigrations) {
		return nil
	}
	var owned bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1,$2)`, postgres.MigrationLockNamespace, postgres.DatabaseRestoreLockID).Scan(&owned); err != nil {
		return postgres.Wrap("lock interrupted database restore recovery", err)
	}
	if !owned {
		return model.ErrBusy
	}
	if _, err := tx.Exec(ctx, `DROP SCHEMA IF EXISTS aiosources CASCADE;
DROP TABLE IF EXISTS `+restoreBackupSchema+`._restore_in_progress;
ALTER SCHEMA `+restoreBackupSchema+` RENAME TO aiosources`); err != nil {
		return postgres.Wrap("recover interrupted database restore", err)
	}
	slog.Warn("Recovered previous AIOSources database schema after an interrupted restore")
	return nil
}

// rollBackDatabaseRestore reinstates the previous schema of a failed restore.
// PostgreSQL may still refuse connections after the crash that caused the
// failure, so attempts continue until restoreRollbackTimeout.
func (s *Store) rollBackDatabaseRestore() error {
	ctx, cancel := context.WithTimeout(context.Background(), restoreRollbackTimeout)
	defer cancel()
	config := s.pool.Config().ConnConfig.Copy()
	config.RuntimeParams["application_name"] = "aiosources-database-restore"
	config.ConnectTimeout = 10 * time.Second
	attempt := func() error {
		conn, err := pgx.ConnectConfig(ctx, config)
		if err != nil {
			return postgres.Wrap("connect for database restore rollback", err)
		}
		defer closeConnection(conn)
		tx, err := conn.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin database restore rollback", err)
		}
		defer postgres.Rollback(tx)
		if _, err = tx.Exec(ctx, `SET LOCAL lock_timeout='15s'`); err != nil {
			return postgres.Wrap("configure database restore rollback", err)
		}
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1,$2)`, postgres.MigrationLockNamespace, postgres.MigrationLockID); err != nil {
			return postgres.Wrap("lock database restore rollback", err)
		}
		if err = recoverInterruptedDatabaseRestore(ctx, tx); err != nil {
			return err
		}
		return postgres.Wrap("commit database restore rollback", tx.Commit(ctx))
	}
	for delay := 100 * time.Millisecond; ; delay = min(2*delay, 5*time.Second) {
		s.ResetPools()
		err := attempt()
		if err == nil {
			s.ResetPools()
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(delay):
		}
	}
}

// dropRestoreBackupSchema removes the previous schema of a committed restore.
// Another session may still read its tables; a later start then tries again.
func dropRestoreBackupSchema(ctx context.Context, db interface {
	Begin(context.Context) (pgx.Tx, error)
}) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin previous schema cleanup", err)
	}
	defer postgres.Rollback(tx)
	var removable bool
	if err = tx.QueryRow(ctx, `SELECT to_regnamespace('`+restoreBackupSchema+`') IS NOT NULL
 AND to_regclass('`+restoreBackupSchema+`._restore_in_progress') IS NULL
 AND to_regclass('aiosources.schema_migrations') IS NOT NULL
 AND pg_try_advisory_xact_lock($1,$2)`, postgres.MigrationLockNamespace, postgres.DatabaseRestoreLockID).Scan(&removable); err != nil || !removable {
		return postgres.Wrap("inspect previous schema", err)
	}
	if _, err = tx.Exec(ctx, `SET LOCAL lock_timeout='2s'; DROP SCHEMA `+restoreBackupSchema+` CASCADE`); err != nil {
		return postgres.Wrap("remove previous schema", err)
	}
	return postgres.Wrap("commit previous schema cleanup", tx.Commit(ctx))
}

// RestoreDatabase replaces the aiosources schema from a validated PostgreSQL
// custom archive. The existing schema is renamed aside first so any restore,
// migration, vault or authentication failure rolls back cleanly without data loss.
func (s *Store) RestoreDatabase(ctx context.Context, archivePath, tempDir string, callbacks RestoreCallbacks) (err error) {
	reportPhase := func(phase string) {
		if callbacks.OnPhase != nil {
			callbacks.OnPhase(phase)
		}
	}
	setSwapped := func(swapped bool) {
		if callbacks.OnSchemaSwapped != nil {
			callbacks.OnSchemaSwapped(swapped)
		}
	}

	reportPhase("validating")
	if err := s.ValidateDatabaseArchive(ctx, archivePath); err != nil {
		return err
	}
	serverMajor, err := s.serverMajorVersion(ctx)
	if err != nil {
		return err
	}
	restoreTool, err := locatePostgresTool(ctx, "pg_restore", serverMajor)
	if err != nil {
		return err
	}
	if !s.restoring.CompareAndSwap(false, true) {
		return model.ErrBusy
	}
	defer s.restoring.Store(false)

	// Cancel and wait for any coalesced background snapshot queries before
	// swapping schemas so they cannot hold table locks or write across the swap.
	s.drainBackgroundRefreshes()

	adminConfig := s.pool.Config().ConnConfig.Copy()
	adminConfig.RuntimeParams["application_name"] = "aiosources-database-restore"
	adminConn, err := pgx.ConnectConfig(ctx, adminConfig)
	if err != nil {
		return postgres.Wrap("connect for database restore", err)
	}
	defer closeConnection(adminConn)

	var restoreOwned bool
	if err := adminConn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1,$2)`, postgres.MigrationLockNamespace, postgres.DatabaseRestoreLockID).Scan(&restoreOwned); err != nil {
		return postgres.Wrap("acquire database restore lock", err)
	}
	if !restoreOwned {
		return model.ErrBusy
	}

	// Guard against active imports, concurrent optional index changes and a
	// previous schema that an interrupted restore still has to reinstate.
	var runningRuns, indexing, interrupted bool
	if err := adminConn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.runs WHERE status='running'),
 EXISTS(SELECT 1 FROM pg_locks l JOIN pg_stat_activity a USING(pid) WHERE l.locktype='advisory' AND l.classid=$1 AND l.objid=$2 AND l.granted AND a.datname=current_database() AND a.application_name='aiosources-storage-indexes'),
 to_regclass('`+restoreBackupSchema+`._restore_in_progress') IS NOT NULL`, postgres.MigrationLockNamespace, postgres.SourceDataLockID).Scan(&runningRuns, &indexing, &interrupted); err != nil {
		return postgres.Wrap("check restore preconditions", err)
	}
	if runningRuns || indexing || interrupted {
		return model.ErrBusy
	}

	// Ensure pg_trgm is installed before restoring GIN trigram indexes without
	// requiring superuser privileges when it already exists.
	var hasTrgm bool
	if err := adminConn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_extension WHERE extname='pg_trgm')`).Scan(&hasTrgm); err != nil {
		return postgres.Wrap("check pg_trgm extension", err)
	}
	if !hasTrgm {
		if _, err := adminConn.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS pg_trgm WITH SCHEMA public`); err != nil {
			return postgres.Wrap("install pg_trgm extension", err)
		}
	}

	swapped := false
	setSwapped(true)
	defer func() {
		if swapped {
			// The rollback takes the restore lock held by this connection.
			closeConnection(adminConn)
			if rollbackErr := s.rollBackDatabaseRestore(); rollbackErr != nil {
				slog.Error("Database restore rollback failed; the previous schema comes back at the next start")
				// Requests stay blocked: this process must not use the restored schema.
				err = &BackupError{
					Sentinel: ErrRestoreRollbackPending,
					Message:  "The database restore failed and the previous database could not be put back yet. Restart AIOSources to put it back; no data was lost.",
				}
				return
			}
		}
		setSwapped(false)
	}()

	// Drop pooled connections before renaming the schema so no idle session
	// retains stale OIDs or open table references.
	s.ResetPools()

	tx, err := adminConn.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin schema swap", err)
	}
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='15s'`); err != nil {
		postgres.Rollback(tx)
		return postgres.Wrap("configure schema swap timeout", err)
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1,$2)`, postgres.MigrationLockNamespace, postgres.MigrationLockID); err != nil {
		postgres.Rollback(tx)
		return postgres.Wrap("lock schema for restore", err)
	}
	if _, err := tx.Exec(ctx, `DROP SCHEMA IF EXISTS `+restoreBackupSchema+` CASCADE;
ALTER SCHEMA aiosources RENAME TO `+restoreBackupSchema+`;
CREATE TABLE `+restoreBackupSchema+`._restore_in_progress();
CREATE SCHEMA aiosources;
COMMENT ON SCHEMA aiosources IS 'AIOSources application data'`); err != nil {
		postgres.Rollback(tx)
		return postgres.Wrap("prepare target schema for restore", err)
	}
	// A lost connection can hide a successful commit, so any failure from here
	// inspects the schemas again.
	swapped = true
	if err := tx.Commit(ctx); err != nil {
		return postgres.Wrap("commit schema swap", err)
	}

	reportPhase("restoring")
	if err := s.runPGRestore(ctx, restoreTool.path, archivePath, tempDir); err != nil {
		return err
	}

	// Discard any pooled connections before running migrations and validation
	// against the freshly restored schema OIDs.
	s.ResetPools()

	reportPhase("migrating")
	if err := s.migrateRestoredSchema(ctx); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		if errors.Is(err, errUpgradeRequired) {
			return &BackupError{
				Sentinel: model.ErrInvalid,
				Message:  "This backup was created before AIOSources 2.6 and cannot be restored here. Restore it with the latest 2.6 version and export it again; the previous database has been restored.",
			}
		}
		if errors.Is(err, errNewerSchema) {
			return &BackupError{
				Sentinel: model.ErrInvalid,
				Message:  "This backup was created by a newer AIOSources version and cannot be restored here. Update AIOSources first; the previous database has been restored.",
			}
		}
		return &BackupError{
			Sentinel: model.ErrInvalid,
			Message:  "The backup schema could not be migrated for this AIOSources version. The previous database has been restored.",
		}
	}

	reportPhase("verifying")
	if callbacks.VerifyVault != nil {
		if err := callbacks.VerifyVault(ctx); err != nil {
			return err
		}
	}

	reportPhase("finalizing")
	if callbacks.SyncAuth != nil {
		if err := callbacks.SyncAuth(ctx); err != nil {
			return err
		}
	}

	// Commit point: once migration, vault and authentication checks have all
	// succeeded, removing the marker stops any later start from reinstating the
	// previous schema, even if its cleanup has to wait.
	commitCtx, commitCancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	defer commitCancel()
	if _, err := adminConn.Exec(commitCtx, `DROP TABLE `+restoreBackupSchema+`._restore_in_progress`); err != nil {
		return postgres.Wrap("commit restored database", err)
	}
	swapped = false
	if err := dropRestoreBackupSchema(commitCtx, adminConn); err != nil {
		slog.Warn("Restored database committed; cleanup of the previous schema will be retried at the next start")
	}
	s.ResetPools()

	// Refresh planner statistics across restored application tables without
	// failing the completed restore if ANALYZE is interrupted. Run each table in
	// its own statement so completed tables keep their stats on timeout.
	analyzeCtx, analyzeCancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	defer analyzeCancel()
	if tableRows, err := adminConn.Query(analyzeCtx, `SELECT tablename FROM pg_tables WHERE schemaname='aiosources' ORDER BY tablename`); err == nil {
		var tables []string
		for tableRows.Next() {
			var name string
			if scanErr := tableRows.Scan(&name); scanErr == nil {
				tables = append(tables, name)
			}
		}
		tableRows.Close()
		for _, table := range tables {
			if analyzeCtx.Err() != nil {
				break
			}
			_, _ = adminConn.Exec(analyzeCtx, `ANALYZE aiosources.`+pgx.Identifier{table}.Sanitize())
		}
	}

	_ = s.Activity.RecordActivity(commitCtx, "info", "storage.database_imported", "", "", nil)
	return nil
}

func (s *Store) runPGRestore(ctx context.Context, restorePath, archivePath, tempDir string) error {
	dbName := s.databaseName
	if dbName == "" && s.pool != nil {
		dbName = s.pool.Config().ConnConfig.User
	}
	if dbName == "" {
		dbName = "postgres"
	}
	args := []string{
		"--no-owner",
		"--no-privileges",
		"--exit-on-error",
		"--schema=" + applicationSchema,
		"--jobs=2",
		"--dbname=" + dbName,
		archivePath,
	}
	cmd := exec.CommandContext(ctx, restorePath, args...)
	cmd.Env = commandEnv(slices.Clone(s.connEnv), tempDir)
	cmd.WaitDelay = 5 * time.Second
	stderr := &boundedBuffer{max: 16 << 10}
	cmd.Stderr = stderr
	cmd.Stdout = io.Discard
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		slog.Warn("pg_restore failed during database import", "stderr_bytes", len(stderr.String()))
		return &BackupError{
			Sentinel: model.ErrInvalid,
			Message:  "PostgreSQL could not restore the backup archive. Check that the dump is complete and matches PostgreSQL compatibility; the previous database has been restored.",
		}
	}
	return nil
}
