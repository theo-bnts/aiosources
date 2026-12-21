package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestWrap(t *testing.T) {
	if err := Wrap("op", nil); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
	if !errors.Is(Wrap("read", pgx.ErrNoRows), model.ErrNotFound) {
		t.Fatal("pgx.ErrNoRows must map to model.ErrNotFound")
	}
	if !errors.Is(Wrap("read", context.Canceled), context.Canceled) {
		t.Fatal("context.Canceled must pass through")
	}
	if !errors.Is(Wrap("read", context.DeadlineExceeded), context.DeadlineExceeded) {
		t.Fatal("context.DeadlineExceeded must pass through")
	}
	if !errors.Is(Wrap("read", &pgconn.PgError{Code: "57014"}), context.DeadlineExceeded) {
		t.Fatal("SQLSTATE 57014 must map to context.DeadlineExceeded")
	}
	if !errors.Is(Wrap("insert", &pgconn.PgError{Code: "23505", ConstraintName: "runs_one_active_provider"}), model.ErrBusy) {
		t.Fatal("runs_one_active_provider unique violation must map to model.ErrBusy")
	}
	if !errors.Is(Wrap("insert", &pgconn.PgError{Code: "23505", ConstraintName: "other_unique"}), model.ErrConflict) {
		t.Fatal("other unique violation must map to model.ErrConflict")
	}

	wrapped := Wrap("save settings", &pgconn.PgError{Code: "42P01", Message: "secret-table-and-dsn"})
	var dbErr *DatabaseError
	if !errors.As(wrapped, &dbErr) {
		t.Fatalf("expected *DatabaseError, got %T", wrapped)
	}
	if dbErr.SQLState() != "42P01" || strings.Contains(dbErr.Error(), "secret-table") {
		t.Fatalf("unexpected DatabaseError: sqlState=%q err=%q", dbErr.SQLState(), dbErr.Error())
	}

	// Idempotency: re-wrapping must preserve SQLState and sentinels unchanged.
	rewrapped := Wrap("outer", wrapped)
	var outerDB *DatabaseError
	if !errors.As(rewrapped, &outerDB) || outerDB.SQLState() != "42P01" {
		t.Fatalf("re-wrapping wiped SQLState: %+v", rewrapped)
	}
	for _, sentinel := range []error{model.ErrNotFound, model.ErrConflict, model.ErrBusy, model.ErrInvalid, model.ErrStalled} {
		if !errors.Is(Wrap("outer", sentinel), sentinel) {
			t.Fatalf("re-wrapping broke sentinel %v", sentinel)
		}
	}
}
