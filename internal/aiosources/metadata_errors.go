package aiosources

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

type metadataError struct {
	code    string
	status  int
	cause   error
	retryAt time.Time
}

func (e *metadataError) Error() string { return "TMDB request failed (" + e.code + ")" }
func (e *metadataError) Unwrap() error { return e.cause }

func metadataTransportError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	code := "network"
	var timed net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timed) && timed.Timeout()) {
		code = "timeout"
	}
	return &metadataError{code: code, cause: err}
}

func metadataHTTPError(status int) *metadataError {
	code := "http"
	var cause error
	if status == 401 || status == 403 {
		code, cause = "authentication", outbound.ErrAuth
	}
	return &metadataError{code: code, status: status, cause: cause}
}

func (s *videoSync) metadataResponseFailure(ctx context.Context, status int, retryAfter string, fallback time.Duration) error {
	failure := metadataHTTPError(status)
	if delay, ok := requestedWait(status, retryAfter, fallback); ok {
		failure.retryAt = time.Now().Add(delay)
		s.metadataRate.cooldown(delay)
		final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := s.DB.Metadata.Videos.RetainAIOMetadataCooldown(final, failure.retryAt); err != nil {
			return metadataStorageError(err)
		}
	}
	return failure
}

func metadataDiagnostic(operation string, err error) model.ServiceDiagnostic {
	d := model.ServiceDiagnostic{Operation: operation}
	if err == nil {
		return d
	}
	var remote *metadataError
	switch {
	case errors.Is(err, context.Canceled):
		d.FailureCode = "interrupted"
	case errors.As(err, &remote):
		d.FailureCode, d.StatusCode = remote.code, remote.status
	case errors.Is(err, outbound.ErrAuth):
		d.FailureCode = "authentication"
	case errors.Is(err, errMetadataStorage), operation == "storage", operation == "identification":
		d.FailureCode = "storage"
	case errors.Is(err, context.DeadlineExceeded):
		d.FailureCode = "timeout"
	case errors.Is(err, outbound.ErrInvalidResponse):
		d.FailureCode = "parse"
	default:
		d.FailureCode = "unknown"
	}
	return d
}

// metadataStorageError keeps the cause, so the update history can name its SQLSTATE.
func metadataStorageError(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("%w: %w", errMetadataStorage, err)
}
