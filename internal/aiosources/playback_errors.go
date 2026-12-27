package aiosources

import (
	"context"
	"errors"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

// RecordDeliveryFailure logs a resolved file that this server could not open.
func (s *playbackService) RecordDeliveryFailure(service string, err error) {
	s.recordPlaybackFailure(service, &debrid.PlaybackError{Stage: "delivery", Cause: err})
}

func (s *serviceRuntime) recordPlaybackFailure(service string, err error) {
	if err == nil || errors.Is(err, debrid.ErrPending) || errors.Is(err, debrid.ErrArchiveTooManyFiles) || errors.Is(err, context.Canceled) {
		return
	}
	stage, code := "request", "upstream"
	var failure *debrid.PlaybackError
	if errors.As(err, &failure) {
		stage = failure.Stage
	}
	var remote *debrid.Error
	switch {
	case errors.As(err, &remote):
		code = remote.Code
	case errors.Is(err, context.DeadlineExceeded):
		code = "timeout"
	case errors.Is(err, outbound.ErrAuth):
		code = "authentication"
	case errors.Is(err, outbound.ErrInvalidResponse):
		code = "parse"
	case errors.Is(err, debrid.ErrNoMatchingFile), stage == "file_selection":
		code = "no_matching_file"
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 5*time.Second)
	defer cancel()
	_ = s.DB.Activity.RecordPlaybackFailure(ctx, service, stage, code)
}
