// Package postgres centralizes transaction, locking and error handling shared by the repositories.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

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
