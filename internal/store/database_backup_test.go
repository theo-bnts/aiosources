package store

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/testutil"
)

func TestDatabaseExportRestoreRollbackAndCrashRecovery(t *testing.T) {
	ctx, endpoint := migratedDatabase(t)
	db, err := Open(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)

	tools := db.DatabaseBackupTools(ctx)
	testutil.SkipWithoutPostgresTools(t, tools.ExportAvailable && tools.ImportAvailable, tools.Reason)

	// Seed representative data across settings, torrents, works, matches and secrets.
	if err := db.SetSetting(ctx, "backup.test.marker", "before-mutation"); err != nil {
		t.Fatal(err)
	}
	if err := db.PutSecret(ctx, "backup-secret", []byte("ciphertext-v1")); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields)
 VALUES('fixture','t-1','{"title":"Backup.Sample.2026.1080p","info_hash":"0123456789abcdef0123456789abcdef01234567"}'::jsonb)`); err != nil {
		t.Fatal(err)
	}
	var workID int64
	if err := db.pool.QueryRow(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,display_title,years)
 VALUES('movie','777001','Backup Sample',ARRAY[2026]) RETURNING id`).Scan(&workID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
 SELECT t.provider_id,t.source_id,t.fields_fingerprint,$1,w.revision,'matched','fixture'
 FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.id=$1
 WHERE t.provider_id='fixture' AND t.source_id='t-1'`, workID); err != nil {
		t.Fatal(err)
	}

	// 1. Stream custom-format export directly via pg_dump.
	var dump bytes.Buffer
	headerSeen := false
	if err := db.ExportDatabase(ctx, &dump, func() error {
		headerSeen = true
		return nil
	}); err != nil {
		t.Fatalf("export database: %v", err)
	}
	if !headerSeen || !HasPGDumpMagic(dump.Bytes()) {
		t.Fatalf("expected PGDMP header callback and signature, got %d bytes", dump.Len())
	}

	tempDir := t.TempDir()
	archivePath := filepath.Join(tempDir, "valid.dump")
	if err := os.WriteFile(archivePath, dump.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := db.ValidateDatabaseArchive(ctx, archivePath); err != nil {
		t.Fatalf("valid archive rejected: %v", err)
	}

	// 2. Reject invalid non-PGDMP files and truncated dumps before touching PostgreSQL.
	badMagicPath := filepath.Join(tempDir, "not-a-dump.dump")
	if err := os.WriteFile(badMagicPath, []byte("SELECT 1;"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := db.ValidateDatabaseArchive(ctx, badMagicPath); !errors.Is(err, ErrInvalidDatabaseArchive) {
		t.Fatalf("expected ErrInvalidDatabaseArchive for plain text, got %v", err)
	}
	truncatedPath := filepath.Join(tempDir, "truncated.dump")
	if err := os.WriteFile(truncatedPath, dump.Bytes()[:64], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := db.ValidateDatabaseArchive(ctx, truncatedPath); !errors.Is(err, ErrInvalidDatabaseArchive) {
		t.Fatalf("expected ErrInvalidDatabaseArchive for truncated dump, got %v", err)
	}

	// 3. Mutate the live database after export.
	if err := db.SetSetting(ctx, "backup.test.marker", "after-mutation"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.aio_matches; DELETE FROM aiosources.torrents`); err != nil {
		t.Fatal(err)
	}

	// 4. Verify rollback keeps the mutated live state intact if vault verification fails.
	vaultFail := errors.New("simulated master key mismatch")
	err = db.RestoreDatabase(ctx, archivePath, tempDir, RestoreCallbacks{
		VerifyVault: func(context.Context) error { return vaultFail },
	})
	if !errors.Is(err, vaultFail) {
		t.Fatalf("expected vault failure error, got %v", err)
	}
	marker, err := db.Setting(ctx, "backup.test.marker")
	if err != nil || marker != "after-mutation" {
		t.Fatalf("expected rollback to keep live setting after-mutation, got %q %v", marker, err)
	}
	var torrentCount int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.torrents`).Scan(&torrentCount); err != nil || torrentCount != 0 {
		t.Fatalf("expected rollback to preserve live torrent count 0, got %d %v", torrentCount, err)
	}

	// 5. Full restore succeeds, restores original rows, cleans up backup schema and resets pools cleanly.
	var phases []string
	var swappedTransitions []bool
	err = db.RestoreDatabase(ctx, archivePath, tempDir, RestoreCallbacks{
		OnPhase:         func(phase string) { phases = append(phases, phase) },
		OnSchemaSwapped: func(swapped bool) { swappedTransitions = append(swappedTransitions, swapped) },
		VerifyVault:     func(context.Context) error { return nil },
		SyncAuth:        func(context.Context) error { return nil },
	})
	if err != nil {
		t.Fatalf("restore database: %v", err)
	}
	if len(phases) == 0 || phases[len(phases)-1] != "finalizing" {
		t.Fatalf("unexpected restore phases: %v", phases)
	}
	if len(swappedTransitions) != 2 || !swappedTransitions[0] || swappedTransitions[1] {
		t.Fatalf("unexpected schema swap transitions: %v", swappedTransitions)
	}
	marker, err = db.Setting(ctx, "backup.test.marker")
	if err != nil || marker != "before-mutation" {
		t.Fatalf("expected restored setting before-mutation, got %q %v", marker, err)
	}
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.torrents WHERE source_id='t-1'`).Scan(&torrentCount); err != nil || torrentCount != 1 {
		t.Fatalf("expected restored torrent t-1, got %d %v", torrentCount, err)
	}
	var matchCount int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_matches WHERE status='matched'`).Scan(&matchCount); err != nil || matchCount != 1 {
		t.Fatalf("expected restored match, got %d %v", matchCount, err)
	}
	secret, err := db.Secret(ctx, "backup-secret")
	if err != nil || string(secret) != "ciphertext-v1" {
		t.Fatalf("expected restored encrypted secret, got %q %v", string(secret), err)
	}
	var leftoverBackup bool
	if err := db.pool.QueryRow(ctx, `SELECT to_regnamespace($1) IS NOT NULL`, restoreBackupSchema).Scan(&leftoverBackup); err != nil || leftoverBackup {
		t.Fatalf("expected %s to be dropped after commit, got %v %v", restoreBackupSchema, leftoverBackup, err)
	}
	var importLogs int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.activity_logs WHERE kind='storage.database_imported'`).Scan(&importLogs); err != nil || importLogs != 1 {
		t.Fatalf("expected storage.database_imported activity entry, got %d %v", importLogs, err)
	}

	// Verify repeated queries through the reset pools hit no cached-plan OID errors.
	if _, err := db.StorageOverview(ctx); err != nil {
		t.Fatalf("post-restore storage overview: %v", err)
	}
	if _, err := db.Catalog.ListTorrents(ctx, model.ListOptions{Limit: 10}); err != nil {
		t.Fatalf("post-restore torrent list: %v", err)
	}

	// 6. Simulate a hard crash mid-restore (aiosources missing, aiosources_restore_prev intact)
	// and verify startup Migrate() recovers the previous schema automatically.
	if _, err := db.pool.Exec(ctx, `ALTER SCHEMA aiosources RENAME TO aiosources_restore_prev; CREATE SCHEMA aiosources`); err != nil {
		t.Fatal(err)
	}
	db.ResetPools()
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("crash recovery via Migrate failed: %v", err)
	}
	marker, err = db.Setting(ctx, "backup.test.marker")
	if err != nil || marker != "before-mutation" {
		t.Fatalf("expected crash recovery to reinstate before-mutation, got %q %v", marker, err)
	}

	// 7. Simulate a crash after pg_restore already recreated aiosources.schema_migrations
	// while the uncommitted-restore sentinel table still exists in aiosources_restore_prev.
	if _, err := db.pool.Exec(ctx, `ALTER SCHEMA aiosources RENAME TO aiosources_restore_prev;
CREATE TABLE aiosources_restore_prev._restore_in_progress();
CREATE SCHEMA aiosources;
CREATE TABLE aiosources.schema_migrations(version INTEGER PRIMARY KEY,checksum TEXT NOT NULL,applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	db.ResetPools()
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("partial-restore crash recovery via Migrate failed: %v", err)
	}
	marker, err = db.Setting(ctx, "backup.test.marker")
	if err != nil || marker != "before-mutation" {
		t.Fatalf("expected partial-restore crash recovery to reinstate before-mutation, got %q %v", marker, err)
	}
	var sentinelLeft bool
	if err := db.pool.QueryRow(ctx, `SELECT to_regclass('aiosources._restore_in_progress') IS NOT NULL`).Scan(&sentinelLeft); err != nil || sentinelLeft {
		t.Fatalf("expected restore sentinel table to be removed on recovery, left=%v err=%v", sentinelLeft, err)
	}
}

func TestTruncateUTF8(t *testing.T) {
	// 499 ASCII bytes + a 3-byte euro sign ('€') straddling the 500-byte boundary.
	input := strings.Repeat("a", 499) + "€tail"
	got := truncateUTF8(input, 500)
	if len(got) != 499 || got != strings.Repeat("a", 499) {
		t.Fatalf("truncateUTF8 split multi-byte rune: len=%d", len(got))
	}
	// Invalid UTF-8 bytes are stripped cleanly.
	invalid := "ok\xff\xfeend"
	if got := truncateUTF8(invalid, 100); got != "okend" {
		t.Fatalf("truncateUTF8 invalid bytes = %q, want %q", got, "okend")
	}
}

func TestParseBackupTOCAndBuildPostgresEnv(t *testing.T) {
	toc := strings.NewReader(`
; Archive created at 2026-11-25
7; 2615 16465 SCHEMA - aiosources aiosources
221; 1259 16466 TABLE aiosources schema_migrations aiosources
3901; 0 16466 TABLE DATA aiosources schema_migrations aiosources
`)
	hasTable, hasData := parseBackupTOC(toc)
	if !hasTable || !hasData {
		t.Fatalf("expected valid TOC detection, got table=%v data=%v", hasTable, hasData)
	}
	foreignTOC := strings.NewReader(`
221; 1259 16466 TABLE public users postgres
3901; 0 16466 TABLE DATA public users postgres
`)
	hasTable, hasData = parseBackupTOC(foreignTOC)
	if hasTable || hasData {
		t.Fatalf("expected foreign TOC rejection, got table=%v data=%v", hasTable, hasData)
	}

	env := buildPostgresEnv("postgresql://user:secret@db.internal:5433/aios?sslmode=require&sslcertmode=allow&pool_max_conns=32", nil)
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "PGSSLMODE=require") {
		t.Fatalf("expected PGSSLMODE=require in %v", env)
	}
	if !strings.Contains(joined, "PGSSLCERTMODE=allow") {
		t.Fatalf("expected PGSSLCERTMODE=allow in %v", env)
	}
	if strings.Contains(joined, "pool_max_conns") {
		t.Fatalf("pgx pool params must not be passed to libpq: %v", env)
	}
}

// exportToFile stages the current database as an archive that can be restored.
func exportToFile(t *testing.T, ctx context.Context, db *Store) string {
	t.Helper()
	var dump bytes.Buffer
	if err := db.ExportDatabase(ctx, &dump, nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "backup.dump")
	if err := os.WriteFile(path, dump.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func openBackupStore(t *testing.T, ctx context.Context, endpoint string) *Store {
	t.Helper()
	db, err := Open(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	tools := db.DatabaseBackupTools(ctx)
	testutil.SkipWithoutPostgresTools(t, tools.ExportAvailable && tools.ImportAvailable, tools.Reason)
	return db
}

func assertSetting(t *testing.T, ctx context.Context, db *Store, key, want string) {
	t.Helper()
	if got, err := db.Setting(ctx, key); err != nil || got != want {
		t.Fatalf("setting %s: got %q %v, want %q", key, got, err, want)
	}
}

// A reader of the previous tables delays their removal. The restored database
// must survive the next start, which finishes the cleanup once they are free.
func TestDatabaseRestoreSurvivesDelayedCleanup(t *testing.T) {
	ctx, endpoint := migratedDatabase(t)
	db := openBackupStore(t, ctx, endpoint)
	if err := db.SetSetting(ctx, "probe", "in-backup"); err != nil {
		t.Fatal(err)
	}
	archive := exportToFile(t, ctx, db)
	if err := db.SetSetting(ctx, "probe", "previous"); err != nil {
		t.Fatal(err)
	}
	reader, err := pgx.Connect(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close(ctx)
	tx, err := reader.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `SELECT count(*) FROM aiosources.torrents`); err != nil {
		t.Fatal(err)
	}
	if err = db.RestoreDatabase(ctx, archive, t.TempDir(), RestoreCallbacks{}); err != nil {
		t.Fatal(err)
	}
	assertSetting(t, ctx, db, "probe", "in-backup")
	if err = db.SetSetting(ctx, "after-restore", "kept"); err != nil {
		t.Fatal(err)
	}
	leftover := func() (exists bool) {
		t.Helper()
		if err := db.pool.QueryRow(ctx, `SELECT to_regnamespace($1) IS NOT NULL`, restoreBackupSchema).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		return exists
	}
	for _, blocked := range []bool{true, false} {
		if !blocked {
			if err = tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
		}
		db.ResetPools()
		if err = db.Migrate(ctx); err != nil {
			t.Fatalf("start with blocked cleanup=%v: %v", blocked, err)
		}
		assertSetting(t, ctx, db, "probe", "in-backup")
		assertSetting(t, ctx, db, "after-restore", "kept")
		if leftover() != blocked {
			t.Fatalf("previous schema present=%v with blocked cleanup=%v", !blocked, blocked)
		}
	}
}

// databaseProxy forwards PostgreSQL connections until it is stopped, which
// closes them and refuses new ones as a restarting server does.
type databaseProxy struct {
	mu      sync.Mutex
	address string
	target  string
	listen  net.Listener
	conns   []net.Conn
}

func (p *databaseProxy) start() error {
	listener, err := net.Listen("tcp", p.address)
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.listen, p.address = listener, listener.Addr().String()
	p.mu.Unlock()
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", p.target)
			if err != nil {
				client.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, client, server)
			p.mu.Unlock()
			for _, pair := range [][2]net.Conn{{client, server}, {server, client}} {
				go func() {
					_, _ = io.Copy(pair[0], pair[1])
					pair[0].Close()
				}()
			}
		}
	}()
	return nil
}

func (p *databaseProxy) stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.listen.Close()
	for _, conn := range p.conns {
		conn.Close()
	}
	p.conns = nil
}

func TestDatabaseRestoreRollbackWaitsForPostgreSQL(t *testing.T) {
	ctx, endpoint := migratedDatabase(t)
	target, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	proxy := &databaseProxy{address: "127.0.0.1:0", target: target.Host}
	if err = proxy.start(); err != nil {
		t.Fatal(err)
	}
	defer proxy.stop()
	proxied := *target
	proxied.Host = proxy.address
	db := openBackupStore(t, ctx, proxied.String())
	if err = db.SetSetting(ctx, "probe", "in-backup"); err != nil {
		t.Fatal(err)
	}
	archive := exportToFile(t, ctx, db)
	if err = db.SetSetting(ctx, "probe", "previous"); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("simulated verification failure")

	var swaps []bool
	restarted := make(chan error, 1)
	err = db.RestoreDatabase(ctx, archive, t.TempDir(), RestoreCallbacks{
		OnSchemaSwapped: func(swapped bool) { swaps = append(swaps, swapped) },
		VerifyVault: func(context.Context) error {
			proxy.stop()
			time.AfterFunc(time.Second, func() { restarted <- proxy.start() })
			return failure
		},
	})
	if restartErr := <-restarted; restartErr != nil {
		t.Fatal(restartErr)
	}
	if !errors.Is(err, failure) || !slices.Equal(swaps, []bool{true, false}) {
		t.Fatalf("temporary outage: err=%v swaps=%v", err, swaps)
	}
	assertSetting(t, ctx, db, "probe", "previous")

	// When PostgreSQL stays away, the caller must keep the application closed
	// and the next start finishes the rollback.
	defer func(previous time.Duration) { restoreRollbackTimeout = previous }(restoreRollbackTimeout)
	restoreRollbackTimeout = time.Second
	swaps = nil
	err = db.RestoreDatabase(ctx, archive, t.TempDir(), RestoreCallbacks{
		OnSchemaSwapped: func(swapped bool) { swaps = append(swaps, swapped) },
		VerifyVault:     func(context.Context) error { proxy.stop(); return failure },
	})
	if !errors.Is(err, ErrRestoreRollbackPending) || !strings.Contains(err.Error(), "Restart AIOSources") || !slices.Equal(swaps, []bool{true}) {
		t.Fatalf("lasting outage: err=%v swaps=%v", err, swaps)
	}
	if err = proxy.start(); err != nil {
		t.Fatal(err)
	}
	if err = db.RestoreDatabase(ctx, archive, t.TempDir(), RestoreCallbacks{}); !errors.Is(err, model.ErrBusy) {
		t.Fatalf("another restore replaced the preserved schema: %v", err)
	}
	if err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	assertSetting(t, ctx, db, "probe", "previous")
}

func TestDatabaseRestoreExplainsIncompatibleVersions(t *testing.T) {
	ctx, endpoint := migratedDatabase(t)
	db := openBackupStore(t, ctx, endpoint)
	exportWith := func(change, undo string) string {
		t.Helper()
		if _, err := db.pool.Exec(ctx, change); err != nil {
			t.Fatal(err)
		}
		archive := exportToFile(t, ctx, db)
		if _, err := db.pool.Exec(ctx, undo); err != nil {
			t.Fatal(err)
		}
		return archive
	}
	for _, test := range []struct{ name, archive, message string }{
		{"newer", exportWith(`INSERT INTO aiosources.schema_migrations VALUES(999,'future')`, `DELETE FROM aiosources.schema_migrations WHERE version=999`), "created by a newer AIOSources version"},
		{"older", exportWith(`UPDATE aiosources.schema_migrations SET version=version-1000`, `UPDATE aiosources.schema_migrations SET version=version+1000`), "created before AIOSources 2.6"},
	} {
		if err := db.RestoreDatabase(ctx, test.archive, t.TempDir(), RestoreCallbacks{}); !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), test.message) {
			t.Fatalf("%s backup: %v", test.name, err)
		}
	}
}

// A backup holds sessions and revocation counters from its own date. Restoring
// it must not reopen access revoked since then, now or at the next change.
func TestDatabaseRestoreKeepsRevokedAccessClosed(t *testing.T) {
	ctx, endpoint := migratedDatabase(t)
	db := openBackupStore(t, ctx, endpoint)
	user, err := db.SaveTrustedUser(ctx, model.TrustedUser{Email: "reader@example.test", Enabled: true}, "synthetic-verifier")
	if err != nil {
		t.Fatal(err)
	}
	granted := model.TrustedGrant{UserID: user.ID, Generation: user.Generation}
	token := bytes.Repeat([]byte{1}, 32)
	if _, _, err = db.CreateTrustedSession(ctx, granted, token, time.Hour); err != nil {
		t.Fatal(err)
	}
	archive := exportToFile(t, ctx, db)
	for range 2 {
		if user, err = db.SaveTrustedUser(ctx, user, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, enabled := range []bool{true, false} {
		access, err := db.PublicAccess(ctx)
		if err != nil {
			t.Fatal(err)
		}
		access.Enabled, access.TorznabEnabled, access.StremioEnabled, access.CatalogEnabled = enabled, !enabled, !enabled, !enabled
		if err = db.SetPublicAccess(ctx, access); err != nil {
			t.Fatal(err)
		}
	}
	revoked, err := db.PublicAccess(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.RestoreDatabase(ctx, archive, t.TempDir(), RestoreCallbacks{
		SyncAuth: func(ctx context.Context) error {
			return db.SyncRestoredAdminAuth(ctx, []byte("synthetic-verifier"), nil)
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = db.TrustedSession(ctx, token); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("session from the backup: %v", err)
	}
	for _, generation := range []int64{granted.Generation, granted.Generation + 1} {
		if _, err = db.TrustedUser(ctx, model.TrustedGrant{UserID: user.ID, Generation: generation}); !errors.Is(err, ErrAuthentication) {
			t.Fatalf("revoked link %d after the restore: %v", generation, err)
		}
	}
	if _, err = db.TrustedUser(ctx, model.TrustedGrant{UserID: user.ID, Generation: user.Generation}); err != nil {
		t.Fatalf("link valid before the restore: %v", err)
	}
	access, err := db.PublicAccess(ctx)
	if err != nil || access.Generation != revoked.Generation || access.TorznabGeneration != revoked.TorznabGeneration || access.StremioGeneration != revoked.StremioGeneration || access.CatalogGeneration != revoked.CatalogGeneration || access.CatalogGeneration == 1 {
		t.Fatalf("public counters went back: got %+v %v, want %+v", access, err, revoked)
	}
}
