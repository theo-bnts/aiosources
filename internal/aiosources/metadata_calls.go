package aiosources

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func catalogProviderErrorCode(ctx, requestCtx context.Context, status int, err error) string {
	if err != nil {
		if ctx != nil && ctx.Err() != nil {
			return "cancelled"
		}
		if errors.Is(err, context.DeadlineExceeded) || (requestCtx != nil && requestCtx.Err() != nil) {
			return "timeout"
		}
		if errors.Is(err, context.Canceled) {
			return "cancelled"
		}
		return "provider_error"
	}
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return "authentication"
	case status == http.StatusTooManyRequests:
		return "rate_limit"
	case status >= 500:
		return "provider_unavailable"
	case status == http.StatusNotFound || status == http.StatusGone:
		return "not_found"
	case status >= 400:
		return "provider_error"
	default:
		return ""
	}
}

func recordCatalogProviderCall(ctx, requestCtx context.Context, h *operationHistory, phase string, status int, started time.Time, err error) {
	if h == nil {
		return
	}
	h.RecordCall(ctx, model.ProviderCall{
		Phase:      phase,
		HTTPStatus: status,
		DurationMS: time.Since(started).Milliseconds(),
		ErrorCode:  catalogProviderErrorCode(ctx, requestCtx, status, err),
	})
}
