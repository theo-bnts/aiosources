package performance

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const snapshot = "performance_snapshot"

type database struct {
	owner
	lock    *os.File
	running bool
}

func (db *database) data() string { return filepath.Join(db.Area, "postgres") }

func (db *database) uri(name string) string {
	u := url.URL{Scheme: "postgresql", User: url.UserPassword("performance_owner", db.Password),
		Host: "127.0.0.1:" + strconv.Itoa(db.Port), Path: "/" + name}
	return u.String()
}

// Neither libpq nor children of the runner may inherit a deployment database,
// credentials, service file or application settings from the invoking shell.
func cleanEnvironment() []string {
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "PG") {
			continue
		}
		switch key {
		case "DATABASE_URL", "ADMIN_PASSWORD", "DATA_DIR", "PROVIDERS_DIR", "BIND", "PUBLIC_URL", "TEST_DATABASE_URL":
			continue
		}
		env = append(env, entry)
	}
	return env
}

func (db *database) childEnv(extra ...string) []string {
	env := append(cleanEnvironment(), "PERFORMANCE_WORKSPACE="+db.Root, "PERFORMANCE_DATABASE_URL="+db.uri(snapshot))
	return append(env, extra...)
}

func (db *database) pgEnv(name string) []string {
	return append(cleanEnvironment(), "LC_ALL=C", "LANG=C", "PGHOST=127.0.0.1", "PGPORT="+strconv.Itoa(db.Port),
		"PGUSER=performance_owner", "PGPASSWORD="+db.Password, "PGDATABASE="+name, "PGCONNECT_TIMEOUT=10", "PGOPTIONS=")
}

func (db *database) pg(ctx context.Context, name string, timeout time.Duration, program string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	log, err := os.OpenFile(filepath.Join(db.Area, "database.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.CommandContext(ctx, filepath.Join(db.PGBin, program), args...)
	cmd.Env = db.pgEnv(name)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("private database operation %s: %w", program, err)
	}
	return nil
}

func (db *database) initialize(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(db.Root, "prepared.json")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("retained database is missing; prepare a new snapshot")
	}
	f, err := os.CreateTemp(db.Root, ".init-password-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(db.Password)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	// Data checksums default to on in PostgreSQL 19. Override default local/host
	// trust auth because the ephemeral cluster listens on loopback TCP.
	if err := db.pg(ctx, "postgres", 30*time.Minute, "initdb", "-D", db.data(), "-U", "performance_owner",
		"--pwfile", f.Name(), "--auth=scram-sha-256", "--encoding=UTF8",
		"--locale-provider=builtin", "--builtin-locale=C.UTF-8"); err != nil {
		return err
	}
	config, err := os.OpenFile(filepath.Join(db.data(), "postgresql.conf"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	// Rely on PostgreSQL 19 defaults (io_method=worker with dynamic io_min_workers=2..
	// io_max_workers=8, shared_buffers=128MB, work_mem=4MB, maintenance_work_mem=64MB,
	// max_wal_size=1GB, wal_compression=off, max_connections=100, jit=off,
	// default_toast_compression=lz4, max_locks_per_transaction=128, log_lock_waits=on).
	// Only bind settings required for an isolated ephemeral loopback cluster are overridden.
	_, err = fmt.Fprintf(config, `
listen_addresses='127.0.0.1'
port=%d
unix_socket_directories=''
`, db.Port)
	return errors.Join(err, config.Close())
}

func (db *database) start(ctx context.Context) error {
	if info, err := os.Lstat(db.data()); errors.Is(err, os.ErrNotExist) {
		if err := db.initialize(ctx); err != nil {
			return err
		}
	} else if err != nil || !info.IsDir() {
		return errors.New("invalid temporary database directory")
	}
	if _, err := os.Lstat(filepath.Join(db.data(), "postmaster.pid")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("refusing to share a running PostgreSQL session")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Finish the bounded start even on interruption, so cleanup knows whether
	// we own a running server. Never stop a pre-existing cluster.
	if err := db.pg(context.WithoutCancel(ctx), "postgres", 45*time.Second, "pg_ctl", "-D", db.data(),
		"-l", filepath.Join(db.Area, "postgres.log"), "start", "-w", "-t", "30"); err != nil {
		return err
	}
	db.running = true
	return ctx.Err()
}

func (db *database) close() error {
	defer db.lock.Close()
	if db.running {
		return db.pg(context.Background(), "postgres", 40*time.Second, "pg_ctl", "-D", db.data(), "stop", "-m", "fast", "-w", "-t", "30")
	}
	return nil
}

type dataset struct {
	Hash string `json:"sha256"`
	Size int64  `json:"archive_bytes"`
}

type pgCommand struct {
	name    string
	timeout time.Duration
	program string
	args    []string
}

// The dump contains only the application schema. Trigram indexes require
// pg_trgm before restore, and index-only scans require the visibility map.
func restorePlan(dump string) []pgCommand {
	return []pgCommand{
		{"postgres", 30 * time.Minute, "createdb", []string{snapshot}},
		{snapshot, 30 * time.Minute, "psql", []string{"-X", "-v", "ON_ERROR_STOP=1", "-c", "CREATE EXTENSION IF NOT EXISTS pg_trgm WITH SCHEMA public"}},
		{snapshot, time.Hour, "pg_restore", []string{"--no-owner", "--no-privileges", "--exit-on-error", "--jobs=2", "--dbname=" + snapshot, dump}},
		{snapshot, time.Hour, "psql", []string{"-X", "-v", "ON_ERROR_STOP=1", "-c", "VACUUM (ANALYZE)"}},
	}
}

func (db *database) prepare(ctx context.Context, dump string) error {
	path := filepath.Join(db.Root, "dataset.json")
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return errors.New("workspace already holds a dataset")
	}
	info, err := os.Stat(dump)
	if err != nil {
		return err
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(db.Area, &stat); err != nil {
		return err
	}
	free := stat.Bavail * uint64(stat.Bsize)
	if free < 8<<30 || free/8 < uint64(info.Size()) {
		return errors.New("not enough space for restore, indexes and WAL")
	}
	digest, err := digestFile(dump)
	if err != nil {
		return err
	}
	for _, op := range restorePlan(dump) {
		if err := db.pg(ctx, op.name, op.timeout, op.program, op.args...); err != nil {
			return err
		}
	}
	if err := privateJSON(path, dataset{digest, info.Size()}); err != nil {
		return err
	}
	return db.invoke(ctx, "isolation", 15*time.Minute, db.childEnv(), "node", "tools/performance/bootstrap.mts")
}
