// Package testutil supplies isolated databases for opt-in integration checks.
package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// NewDatabase returns an empty database. It never reuses or clears an existing
// one. The supplied role needs CREATE DATABASE; use a disposable local
// PostgreSQL instance. Prefer NewMigratedDatabase unless the test covers
// migrations or needs an unmigrated schema.
func NewDatabase(t testing.TB) (context.Context, string) {
	t.Helper()
	return newDatabase(t, "")
}

// NewMigratedDatabase returns a copy of a database that migrate prepared once
// for the whole test process. Packages calling it need a TestMain that defers
// DropTemplate, and must always pass the same migrate function.
func NewMigratedDatabase(t testing.TB, migrate func(ctx context.Context, databaseURL string) error) (context.Context, string) {
	t.Helper()
	server := testServer(t)
	name, err := migrated.prepare(server, migrate)
	if err != nil {
		t.Fatal("prepare migrated template database:", err)
	}
	return newDatabase(t, name)
}

// DropTemplate removes the shared template once every test has finished.
func DropTemplate() {
	if err := migrated.drop(); err != nil {
		fmt.Fprintln(os.Stderr, "drop migrated template database:", err)
	}
}

var migrated template

type template struct {
	mu     sync.Mutex
	server *url.URL
	name   string
	err    error
}

// prepare remembers a failure so that a broken migration is reported by every
// test without being attempted again for each of them.
func (d *template) prepare(server *url.URL, migrate func(context.Context, string) error) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.server != nil {
		return d.name, d.err
	}
	d.server = server
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	d.name, d.err = databaseName("aiosources_template_")
	if d.err != nil {
		return "", d.err
	}
	if d.err = execute(ctx, server, "CREATE DATABASE "+pgx.Identifier{d.name}.Sanitize()); d.err != nil {
		return "", d.err
	}
	if d.err = migrate(ctx, databaseURL(server, d.name)); d.err != nil {
		return "", d.err
	}
	// PostgreSQL refuses to copy a database with open sessions. Keep background
	// workers and stray connections out of the finished template.
	d.err = execute(ctx, server, "ALTER DATABASE "+pgx.Identifier{d.name}.Sanitize()+" WITH ALLOW_CONNECTIONS false")
	return d.name, d.err
}

func (d *template) drop() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.server == nil || d.name == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return execute(ctx, d.server, "DROP DATABASE IF EXISTS "+pgx.Identifier{d.name}.Sanitize()+" WITH (FORCE)")
}

// SkipWithoutPostgresTools skips a backup test when no PostgreSQL client matches
// the server. CI sets REQUIRE_POSTGRES_TOOLS=1 so that the skip becomes a failure
// instead of going unnoticed.
func SkipWithoutPostgresTools(t testing.TB, available bool, reason string) {
	t.Helper()
	if available {
		return
	}
	if os.Getenv("REQUIRE_POSTGRES_TOOLS") == "1" {
		t.Fatal("matching PostgreSQL client tools are required: ", reason)
	}
	t.Skip("matching PostgreSQL client tools unavailable: ", reason)
}

func testServer(t testing.TB) *url.URL {
	t.Helper()
	connection := os.Getenv("TEST_DATABASE_URL")
	if connection == "" {
		t.Skip("set TEST_DATABASE_URL to run isolated PostgreSQL integration checks")
	}
	server, err := url.Parse(connection)
	if err != nil || (server.Scheme != "postgres" && server.Scheme != "postgresql") || server.Host == "" {
		t.Fatal("TEST_DATABASE_URL must be a PostgreSQL URI")
	}
	return server
}

func newDatabase(t testing.TB, source string) (context.Context, string) {
	t.Helper()
	server := testServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	name, err := databaseName("aiosources_test_")
	if err != nil {
		t.Fatal(err)
	}
	create := "CREATE DATABASE " + pgx.Identifier{name}.Sanitize()
	if source != "" {
		create += " TEMPLATE " + pgx.Identifier{source}.Sanitize()
	}
	if err := execute(ctx, server, create); err != nil {
		t.Fatal("create isolated integration database:", err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if err := execute(cleanup, server, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Error("drop isolated integration database:", err)
		}
	})
	return ctx, databaseURL(server, name)
}

func databaseName(prefix string) (string, error) {
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(random[:]), nil
}

func databaseURL(server *url.URL, name string) string {
	target := *server
	target.Path = "/" + name
	target.RawPath = ""
	query := target.Query()
	query.Del("database")
	query.Del("dbname")
	target.RawQuery = query.Encode()
	return target.String()
}

func execute(ctx context.Context, server *url.URL, statement string) error {
	conn, err := pgx.Connect(ctx, server.String())
	if err != nil {
		return fmt.Errorf("connect integration PostgreSQL: %w", err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	_, err = conn.Exec(ctx, statement)
	return err
}
