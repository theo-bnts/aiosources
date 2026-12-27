package debrid

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

type providerHistoryKey struct{}

type Recorder interface {
	RecordCall(context.Context, model.ProviderCall)
}

type CallLog struct {
	mu    sync.Mutex
	calls []model.ProviderCall
}

func (h *CallLog) RecordCall(_ context.Context, call model.ProviderCall) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.calls) < 32 {
		h.calls = append(h.calls, call)
	}
}

func WithRecorder(ctx context.Context, h Recorder) context.Context {
	return context.WithValue(ctx, providerHistoryKey{}, h)
}

func recordProviderCall(ctx context.Context, path string, status int, started time.Time, err error) {
	h, ok := ctx.Value(providerHistoryKey{}).(Recorder)
	if !ok {
		return
	}
	phase := "provider_request"
	switch path {
	case "torrents/checkcached", "cache/check":
		phase = "provider_availability"
	case "v4.1/magnet/status", "torrents", "transfer/list":
		phase = "provider_inventory"
	case "v4/magnet/upload", "torrents/addMagnet", "seedbox/add", "torrents/add", "transfer/create":
		phase = "provider_add"
	case "v4/magnet/files", "torrents/mylist", "torrents/info", "seedbox/list":
		phase = "provider_files"
	case "v4/magnet/delete":
		phase = "provider_cleanup"
	case "v4/link/unlock", "unrestrict/link", "generate/link", "transfer/directdl":
		phase = "provider_unlock"
	case "torrents/createtorrent":
		phase = "provider_add"
	case "torrents/requestdl":
		phase = "provider_playback"
	}
	if strings.HasPrefix(path, "torrents/info/") {
		phase = "provider_files"
	}
	if strings.HasPrefix(path, "torrents/selectFiles/") {
		phase = "provider_add"
	}
	if strings.HasPrefix(path, "seedbox/") && strings.HasSuffix(path, "/remove") {
		phase = "provider_cleanup"
	}
	code := FailureCode(err)
	h.RecordCall(ctx, model.ProviderCall{Phase: phase, HTTPStatus: status, DurationMS: time.Since(started).Milliseconds(), ErrorCode: code})
}

func InheritRecorder(ctx, parent context.Context) context.Context {
	if h, ok := parent.Value(providerHistoryKey{}).(Recorder); ok {
		return WithRecorder(ctx, h)
	}
	return ctx
}

func (h *CallLog) Calls() []model.ProviderCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]model.ProviderCall{}, h.calls...)
}
