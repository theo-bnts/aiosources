// Package postgres centralizes transaction, locking and error handling shared by the repositories.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/model"
)

// DatabaseError carries the statement label and SQLSTATE without the driver
// message, which can contain connection credentials or record data.
type DatabaseError struct {
	operation string
	sqlState  string
}

func (e *DatabaseError) Error() string {
	if e.sqlState != "" {
		return fmt.Sprintf("%s failed (SQLSTATE %s)", e.operation, e.sqlState)
	}
	return e.operation + " failed"
}

func (e *DatabaseError) SQLState() string { return e.sqlState }

// StopOnCorruption observes the server's SQLSTATE before a worker can replace
// it with a generic error. Every pool and every connection opened from a copy of
// this configuration shares the first failure and then refuses new work,
// including during shutdown when cleanup can outlive the cancelled request.
func StopOnCorruption(config *pgxpool.Config, report func(error)) {
	var failure atomic.Pointer[DatabaseError]
	previous := config.ConnConfig.OnPgError
	config.ConnConfig.OnPgError = func(conn *pgconn.PgConn, err *pgconn.PgError) bool {
		if IsCorruption(err) {
			cause := &DatabaseError{operation: "PostgreSQL integrity check", sqlState: err.Code}
			if failure.CompareAndSwap(nil, cause) {
				report(cause)
			}
		}
		return previous(conn, err)
	}
	refuse := func() error {
		if cause := failure.Load(); cause != nil {
			return cause
		}
		return nil
	}
	config.ConnConfig.AfterConnect = func(context.Context, *pgconn.PgConn) error { return refuse() }
	config.PrepareConn = func(context.Context, *pgx.Conn) (bool, error) { return true, refuse() }
}

// BusyOnLockTimeout reports a lock that another operation kept for too long as
// that operation being busy, which also ends the automatic retries.
func BusyOnLockTimeout(err error) error {
	if sqlState(err) == "55P03" {
		return model.ErrBusy
	}
	return err
}

func Wrap(operation string, err error) error {
	if err == nil {
		return nil
	}
	var dbErr *DatabaseError
	if errors.As(err, &dbErr) ||
		errors.Is(err, model.ErrNotFound) ||
		errors.Is(err, model.ErrConflict) ||
		errors.Is(err, model.ErrBusy) ||
		errors.Is(err, model.ErrInvalid) ||
		errors.Is(err, model.ErrStalled) {
		return err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return model.ErrNotFound
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	var sqlState string
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if pgErr.Code == "57014" {
			return context.DeadlineExceeded
		}
		if pgErr.Code == "23505" {
			if pgErr.ConstraintName == "runs_one_active_provider" {
				return model.ErrBusy
			}
			return model.ErrConflict
		}
		sqlState = pgErr.Code
	}
	return &DatabaseError{operation: operation, sqlState: sqlState}
}

func sqlState(err error) string {
	var state interface{ SQLState() string }
	if errors.As(err, &state) {
		return state.SQLState()
	}
	return ""
}

// IsCorruption reports whether PostgreSQL found damaged data (XX001) or a damaged
// index (XX002). Repeating the work cannot succeed before the database is repaired.
func IsCorruption(err error) bool {
	switch sqlState(err) {
	case "XX001", "XX002":
		return true
	}
	return false
}

// IsRetryable reports whether err is a serialization failure (40001) or
// deadlock (40P01) whose transaction can be safely replayed.
func IsRetryable(err error) bool {
	switch sqlState(err) {
	case "40001", "40P01":
		return true
	}
	return false
}

// IsTransient reports whether err represents a temporary database failure
// (deadlock, serialization failure, lock/statement timeout, exhausted disk,
// memory or connections, connection drop, or server shutdown/restart) rather than a deterministic constraint or data error.
func IsTransient(err error) bool {
	if IsRetryable(err) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	switch code := sqlState(err); code {
	case "55P03", "53100", "53200", "53300", "57P01", "57P02", "57P03":
		return true
	default:
		if strings.HasPrefix(code, "08") {
			return true
		}
	}
	var dbErr *DatabaseError
	return errors.As(err, &dbErr) && dbErr.sqlState == ""
}

// ErrorDetail formats a safe, secret-free diagnostic summary for logs without
// exposing raw driver messages or arbitrary wrapped error text.
func ErrorDetail(err error) string {
	var dbErr *DatabaseError
	switch {
	case errors.As(err, &dbErr):
		return dbErr.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	case errors.Is(err, model.ErrConflict):
		return "conflict"
	case errors.Is(err, model.ErrBusy):
		return "busy"
	default:
		return fmt.Sprintf("%T", err)
	}
}
