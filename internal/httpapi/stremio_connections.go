package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/theo-bnts/aiosources/internal/aiosources"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
)

type privateConnectionContextKey struct{}

// Named installations share the durable admission policy used by Torznab,
// with enough time for the existing playback preparation deadline. Public
// installations do not use this middleware or create saved access records.
func (s *server) privateConnectionRequest(w http.ResponseWriter, r *http.Request, next http.HandlerFunc) {
	id, key, err := aiosources.PrivateConnectionKey(r.PathValue("token"))
	if err != nil {
		privateConnectionError(w, err)
		return
	}
	budget, budgetErr := s.options.Store.Runtime.ConnectionTimeout(r.Context(), "stremio")
	if budgetErr != nil {
		respondError(w, budgetErr)
		return
	}
	parent := r.Context()
	r, cancel, ok := withStremioTimeout(w, r, budget)
	if !ok {
		return
	}
	defer cancel()
	ctx := r.Context()
	access, err := s.options.Store.BeginStremioRequest(ctx, id, key)
	if err != nil {
		privateConnectionError(w, err)
		return
	}
	stop := context.AfterFunc(parent, func() { _ = access.Close() })
	defer func() { stop(); _ = access.Close() }()
	next(w, r.WithContext(context.WithValue(ctx, privateConnectionContextKey{}, access)))
	_ = http.NewResponseController(w).Flush()
}

func validatePrivateConnection(w http.ResponseWriter, r *http.Request) bool {
	if access, ok := r.Context().Value(privateConnectionContextKey{}).(*store.CatalogDownload); ok {
		if err := access.Validate(r.Context()); err != nil {
			privateConnectionError(w, err)
			return false
		}
	}
	return true
}

func privateConnectionError(w http.ResponseWriter, err error) {
	var quota *store.CatalogQuotaError
	if errors.As(err, &quota) {
		w.Header().Set("Retry-After", strconv.Itoa(quota.RetryAfter))
		writeError(w, http.StatusTooManyRequests, "Request limit reached. Try again shortly.")
	} else if errors.Is(err, store.ErrCatalogAuthentication) || errors.Is(err, outbound.ErrAuth) {
		writeError(w, http.StatusUnauthorized, "Invalid installation token")
	} else {
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusServiceUnavailable, "Installation access is temporarily unavailable")
	}
}
