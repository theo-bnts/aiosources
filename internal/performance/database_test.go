package performance

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func realDir(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestDefaultWorkspaceUsesApplicationName(t *testing.T) {
	root := t.TempDir()
	if filepath.Join(root, DefaultWorkspace) != filepath.Join(root, ".aiosources", "performance") {
		t.Fatal(DefaultWorkspace)
	}
}

func TestRestoreInstallsTrigramsBeforeIndexesAndVacuumsBeforeMeasurements(t *testing.T) {
	plan := restorePlan("/sample.dump")
	var programs []string
	for i, cmd := range plan {
		programs = append(programs, cmd.program)
		if i > 0 && cmd.name != "performance_snapshot" {
			t.Fatalf("wrong restore target %s", cmd.name)
		}
	}
	if !slices.Equal(programs, []string{"createdb", "psql", "pg_restore", "psql"}) ||
		!slices.Contains(plan[1].args, "CREATE EXTENSION IF NOT EXISTS pg_trgm WITH SCHEMA public") ||
		!slices.Contains(plan[2].args, "--dbname=performance_snapshot") ||
		!slices.Contains(plan[3].args, "VACUUM (ANALYZE)") {
		t.Fatal(plan)
	}
}

func TestPrivateWritesAreAtomicAndPreserveExistingDataOnError(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "baseline.json")
	if err := privateJSON(path, map[string]int{"version": 1}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	if err := privateJSON(path, make(chan int)); err == nil {
		t.Fatal("invalid value written")
	}
	var data map[string]int
	if err := readJSON(path, &data); err != nil || data["version"] != 1 {
		t.Fatal(data, err)
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
}

func rejectWorkspace(t *testing.T, root, reason string) {
	t.Helper()
	db, err := openWorkspace(t.Context(), root, "")
	if err == nil {
		defer db.close()
		t.Fatal("unsafe workspace accepted")
	}
	if !strings.Contains(err.Error(), reason) {
		t.Fatalf("want %q, got %v", reason, err)
	}
}

func TestUnownedDirectoriesAreNotModified(t *testing.T) {
	root := realDir(t)
	path := filepath.Join(root, "existing")
	if err := os.WriteFile(path, []byte("retained"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	rejectWorkspace(t, root, "unowned")
	if info, err := os.Stat(root); err != nil || info.Mode().Perm() != 0755 {
		t.Fatal(info, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "retained" {
		t.Fatal(string(got), err)
	}
}

func TestOwnerMismatchRejectedBeforeDatabaseCommands(t *testing.T) {
	root := realDir(t)
	if err := privateJSON(filepath.Join(root, "owner.json"), owner{Root: root, UID: os.Getuid() + 1}); err != nil {
		t.Fatal(err)
	}
	rejectWorkspace(t, root, "owner mismatch")
}

func TestSymlinkWorkspaceIsNotFollowed(t *testing.T) {
	parent := realDir(t)
	target, link := filepath.Join(parent, "target"), filepath.Join(parent, "link")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	rejectWorkspace(t, link, "symbolic link")
	rejectWorkspace(t, filepath.Join(link, "child"), "symbolic link")
	if contents, err := os.ReadDir(target); err != nil || len(contents) != 0 {
		t.Fatal(contents, err)
	}
}

func TestWorkspaceRetainsOwnershipAndExcludesConcurrentSessions(t *testing.T) {
	root, bin := realDir(t), realDir(t)
	t.Setenv("TMPDIR", realDir(t))
	if err := os.WriteFile(filepath.Join(bin, "pg_config"), []byte("#!/bin/sh\necho 'PostgreSQL 19.0'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := openWorkspace(t.Context(), root, bin)
	if err != nil {
		t.Fatal(err)
	}
	rejectWorkspace(t, root, "acquire")
	if err := db.close(); err != nil {
		t.Fatal(err)
	}
	db2, err := openWorkspace(t.Context(), root, "")
	if err != nil {
		t.Fatal(err)
	}
	if db2.owner != db.owner {
		t.Fatal("ownership changed on reopen")
	}
	if err := db2.close(); err != nil {
		t.Fatal(err)
	}
	if err := privateJSON(filepath.Join(db.Area, "owner.json"), marker{"foreign", os.Getuid()}); err != nil {
		t.Fatal(err)
	}
	rejectWorkspace(t, root, "temporary database owner mismatch")
}

func TestChildrenDoNotInheritDeploymentSettings(t *testing.T) {
	for _, name := range []string{"PGHOST", "PGSERVICE", "PGPASSFILE", "TEST_DATABASE_URL", "DATABASE_URL", "ADMIN_PASSWORD", "DATA_DIR", "PROVIDERS_DIR", "PUBLIC_URL", "BIND"} {
		t.Setenv(name, "external-setting")
	}
	db := database{owner: owner{Root: t.TempDir(), Password: "synthetic", Port: 5433}}
	for _, env := range [][]string{db.childEnv(), db.pgEnv(snapshot), db.applicationEnv("temporary")} {
		if strings.Contains(strings.Join(env, "\n"), "external-setting") {
			t.Fatal("leaked deployment setting")
		}
	}
	if !slices.Contains(db.pgEnv(snapshot), "PGHOST=127.0.0.1") || db.uri(snapshot) != "postgresql://performance_owner:synthetic@127.0.0.1:5433/performance_snapshot" {
		t.Fatal("unexpected local connection")
	}
}

func TestInterruptedProcessStopsAndKeepsLogPrivate(t *testing.T) {
	db := database{owner: owner{Root: t.TempDir()}}
	err := db.invoke(t.Context(), "trial", 100*time.Millisecond, db.childEnv(), "sh", "-c", "sleep 30")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(db.Root, "trial.log")); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
}

func TestBaselineProtectedOnFailedRun(t *testing.T) {
	db := database{owner: owner{Root: t.TempDir()}}
	baseline := filepath.Join(db.Root, "baseline.json")
	candidate := filepath.Join(db.Root, "candidate.json")
	if err := privateJSON(baseline, sampleReport(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := loadBaseline(baseline, baseline); err == nil {
		t.Fatal("baseline overwrite allowed")
	}
	before, err := loadBaseline(baseline, candidate)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.saveReport(io.Discard, candidate, *sampleReport(t, 6000), before, true); !errors.Is(err, ErrRegression) {
		t.Fatal(err)
	}
	got, err := loadBaseline(baseline, candidate)
	if err != nil {
		t.Fatal(err)
	}
	checkReasons(t, got, before)
	var saved report
	if err := readJSON(candidate, &saved); err != nil || len(saved.Failures) == 0 {
		t.Fatal("missing failed report", err)
	}
}

func TestIncompatibleBaselineRejectedBeforeStartingDatabase(t *testing.T) {
	db := database{owner: owner{Root: realDir(t), Area: realDir(t)}}
	baseline := sampleReport(t)
	profile, err := environment(t.Context(), 3)
	if err != nil {
		t.Fatal(err)
	}
	profile["pg_major"] = 18.0
	baseline.Environment = profile
	opt := Options{Label: "candidate", Samples: 3, Baseline: filepath.Join(db.Root, "baseline.json")}
	if err := privateJSON(opt.Baseline, baseline); err != nil {
		t.Fatal(err)
	}
	if err := privateJSON(filepath.Join(db.Root, "dataset.json"), dataset{Hash: baseline.Dataset}); err != nil {
		t.Fatal(err)
	}
	if err := db.measure(t.Context(), opt, io.Discard); !errors.Is(err, ErrBaselineEnvironment) {
		t.Fatalf("expected incompatible PostgreSQL profile, got %v", err)
	}
	if entries, err := os.ReadDir(db.Area); err != nil || len(entries) != 0 {
		t.Fatalf("database area modified: %v, %v", entries, err)
	}
}

func TestCheckPostgresRequiresVersion19(t *testing.T) {
	oldBin, newBin := realDir(t), realDir(t)
	if err := os.WriteFile(filepath.Join(oldBin, "pg_config"), []byte("#!/bin/sh\necho 'PostgreSQL 18.7'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newBin, "pg_config"), []byte("#!/bin/sh\necho 'PostgreSQL 19.0'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := checkPostgres(t.Context(), oldBin); !errors.Is(err, ErrPostgresTools) {
		t.Fatalf("expected PostgreSQL 18.7 rejection, got %v", err)
	}
	if err := checkPostgres(t.Context(), newBin); err != nil {
		t.Fatalf("expected PostgreSQL 19.0 acceptance, got %v", err)
	}
}

func TestEnvironmentReflectsPostgreSQL19Defaults(t *testing.T) {
	env, err := environment(t.Context(), 5)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"pg_major":              19.0,
		"pg_locale":             "builtin:C.UTF-8",
		"pg_io_method":          "worker",
		"pg_shared_buffers_mib": 128.0,
		"pg_work_mem_mib":       4.0,
		"pg_wal_mib":            1024.0,
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("environment[%q] = %v (%T), want %v (%T)", k, env[k], env[k], v, v)
		}
	}
}
