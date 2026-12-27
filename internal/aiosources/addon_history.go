package aiosources

import (
	"context"
	"errors"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
)

func (s *playbackService) RecordAddonRequest(origin, kind, mediaType, id string, started time.Time, err error) {
	item := newStremioHistory(mediaType, id)
	item.Origin = origin
	item.Kind = kind
	s.finishAddonRequest(item, started, err)
}

// TracePlayback retains safe provider diagnostics under the existing request,
// including failures. Neither keys nor the resolved download URL are stored.
func (s *playbackService) TracePlayback(ctx context.Context, origin, service, mediaType, id string, resolve func(context.Context) (string, error)) (string, error) {
	started := time.Now()
	item := newStremioHistory(mediaType, id)
	item.Origin, item.Kind = origin, "playback"
	if model.IsDebridService(service) {
		item.Service = service
	}
	h := &debrid.CallLog{}
	link, err := resolve(debrid.WithRecorder(ctx, h))
	item.Calls = h.Calls()
	s.finishAddonRequest(item, started, err)
	return link, err
}

func (s *playbackService) finishAddonRequest(item model.StremioRequest, started time.Time, err error) {
	item.DurationMS = time.Since(started).Milliseconds()
	item.Outcome = "results"
	if item.Kind == "manifest" {
		item.Resource = "Manifest"
		item.MediaType = "invalid"
	}
	if err != nil {
		item.Outcome = "failed"
		if errors.Is(err, debrid.ErrPending) {
			item.Outcome = "pending"
		}
		if errors.Is(err, model.ErrInvalid) || errors.Is(err, model.ErrNotFound) {
			item.Outcome = "invalid"
		}
		if errors.Is(err, model.ErrBusy) {
			item.Outcome = "busy"
		}
		if errors.Is(err, context.Canceled) {
			item.Outcome = "cancelled"
		}
	}
	s.saveStremioHistory(item)
}
