package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestStopOnCorruption(t *testing.T) {
	for _, code := range []string{"XX001", "XX002"} {
		t.Run(code, func(t *testing.T) {
			config, err := pgxpool.ParseConfig("postgresql://test@db.example/test")
			if err != nil {
				t.Fatal(err)
			}
			var reports []error
			StopOnCorruption(config, func(err error) { reports = append(reports, err) })
			worker := config.Copy()
			for _, other := range []string{"40P01", "23514", "XX000", "58030"} {
				worker.ConnConfig.OnPgError(nil, &pgconn.PgError{Code: other, Message: "invalid page in block"})
			}
			if ok, err := config.PrepareConn(t.Context(), nil); !ok || err != nil || len(reports) != 0 {
				t.Fatal("an unrelated error stopped the service")
			}
			worker.ConnConfig.OnPgError(nil, &pgconn.PgError{Code: code, Message: "private details"})
			if config.ConnConfig.OnPgError(nil, &pgconn.PgError{Code: "XX002", Severity: "FATAL"}) {
				t.Fatal("pgx must still close fatal connections")
			}
			if len(reports) != 1 {
				t.Fatalf("got %d corruption reports, want one", len(reports))
			}
			var cause *DatabaseError
			if !errors.As(reports[0], &cause) || cause.SQLState() != code || strings.Contains(cause.Error(), "private") {
				t.Fatalf("expected a safe report of the first SQLSTATE, got %v", reports[0])
			}
			if _, err := config.PrepareConn(t.Context(), nil); err != cause {
				t.Fatalf("another pool admitted work after corruption: %v", err)
			}
			if err := worker.ConnConfig.Copy().AfterConnect(t.Context(), nil); err != cause {
				t.Fatalf("a dedicated connection was opened after corruption: %v", err)
			}
		})
	}
}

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

func TestCorruptionIsNeverRetried(t *testing.T) {
	for _, code := range []string{"XX001", "XX002"} {
		err := Wrap("read", &pgconn.PgError{Code: code})
		if !IsCorruption(err) || IsRetryable(err) || IsTransient(err) {
			t.Fatalf("SQLSTATE %s must stop the work", code)
		}
	}
	for _, err := range []error{nil, model.ErrConflict, Wrap("read", errors.New("connection refused")), Wrap("read", &pgconn.PgError{Code: "XX000"})} {
		if IsCorruption(err) {
			t.Fatalf("%v is not corruption", err)
		}
	}
}

func TestIsRetryableAndIsTransient(t *testing.T) {
	if IsRetryable(nil) || IsTransient(nil) {
		t.Fatal("nil must not be retryable or transient")
	}
	for _, code := range []string{"40001", "40P01"} {
		err := Wrap("tx", &pgconn.PgError{Code: code})
		if !IsRetryable(err) || !IsTransient(err) {
			t.Fatalf("SQLSTATE %s must be retryable and transient", code)
		}
	}
	for _, code := range []string{"55P03", "53100", "53200", "53300", "57P01", "57P02", "57P03", "08000", "08006"} {
		err := Wrap("tx", &pgconn.PgError{Code: code})
		if IsRetryable(err) {
			t.Fatalf("SQLSTATE %s must not be retryable", code)
		}
		if !IsTransient(err) {
			t.Fatalf("SQLSTATE %s must be transient", code)
		}
	}
	if !IsTransient(context.DeadlineExceeded) || IsRetryable(context.DeadlineExceeded) {
		t.Fatal("context.DeadlineExceeded must be transient and not retryable")
	}
	if !IsTransient(Wrap("connect", errors.New("connection refused"))) {
		t.Fatal("wrapped driver error without SQLSTATE must be transient")
	}
	for _, err := range []error{
		context.Canceled,
		model.ErrNotFound,
		model.ErrConflict,
		model.ErrBusy,
		model.ErrInvalid,
		model.ErrStalled,
		Wrap("check", &pgconn.PgError{Code: "23514"}),
		Wrap("data", &pgconn.PgError{Code: "22P02"}),
		Wrap("syntax", &pgconn.PgError{Code: "42P01"}),
	} {
		if IsRetryable(err) || IsTransient(err) {
			t.Fatalf("expected non-retryable, non-transient error: %v", err)
		}
	}
}

func TestRetry(t *testing.T) {
	t.Run("retries until success", func(t *testing.T) {
		attempts := 0
		err := Retry(t.Context(), DefaultRetryAttempts, func() error {
			attempts++
			if attempts < 3 {
				return Wrap("tx", &pgconn.PgError{Code: "40P01"})
			}
			return nil
		})
		if err != nil || attempts != 3 {
			t.Fatalf("got attempts=%d err=%v, want 3 nil", attempts, err)
		}
	})
	t.Run("exhausts max retries", func(t *testing.T) {
		attempts := 0
		deadlock := Wrap("tx", &pgconn.PgError{Code: "40001"})
		err := Retry(t.Context(), 2, func() error {
			attempts++
			return deadlock
		})
		if !errors.Is(err, deadlock) || attempts != 3 {
			t.Fatalf("got attempts=%d err=%v, want 3 %v", attempts, err, deadlock)
		}
	})
	t.Run("passes through non-retryable immediately", func(t *testing.T) {
		attempts := 0
		constraint := Wrap("tx", &pgconn.PgError{Code: "23514"})
		err := Retry(t.Context(), DefaultRetryAttempts, func() error {
			attempts++
			return constraint
		})
		if !errors.Is(err, constraint) || attempts != 1 {
			t.Fatalf("got attempts=%d err=%v, want 1 %v", attempts, err, constraint)
		}
	})
	t.Run("stops on context cancel during backoff", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		attempts := 0
		err := Retry(ctx, DefaultRetryAttempts, func() error {
			attempts++
			go func() {
				time.Sleep(10 * time.Millisecond)
				cancel()
			}()
			return Wrap("tx", &pgconn.PgError{Code: "40P01"})
		})
		if !errors.Is(err, context.Canceled) || attempts != 1 {
			t.Fatalf("got attempts=%d err=%v, want 1 context.Canceled", attempts, err)
		}
	})
}

func TestErrorDetail(t *testing.T) {
	withState := Wrap("save item", &pgconn.PgError{Code: "40P01", Message: "secret-payload"})
	if got := ErrorDetail(withState); got != "save item failed (SQLSTATE 40P01)" || strings.Contains(got, "secret-payload") {
		t.Fatalf("unexpected ErrorDetail with SQLSTATE: %q", got)
	}
	withoutState := Wrap("connect", errors.New("postgres://user:secret@host/db"))
	if got := ErrorDetail(withoutState); got != "connect failed" || strings.Contains(got, "secret") {
		t.Fatalf("unexpected ErrorDetail without SQLSTATE: %q", got)
	}
	if got := ErrorDetail(context.DeadlineExceeded); got != "timed out" {
		t.Fatalf("deadline detail = %q, want timed out", got)
	}
	if got := ErrorDetail(model.ErrConflict); got != "conflict" {
		t.Fatalf("conflict detail = %q, want conflict", got)
	}
	if got := ErrorDetail(model.ErrBusy); got != "busy" {
		t.Fatalf("busy detail = %q, want busy", got)
	}
	raw := errors.New("sensitive raw message")
	if got := ErrorDetail(raw); got != "*errors.errorString" || strings.Contains(got, "sensitive") {
		t.Fatalf("unexpected arbitrary ErrorDetail: %q", got)
	}
}
