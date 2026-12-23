package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/theo-bnts/aiosources/internal/aiosources"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

func trustedStremioAccessError(w http.ResponseWriter, err error) {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		respondError(w, err)
		return
	}
	if errors.Is(err, outbound.ErrAuth) {
		writeError(w, http.StatusUnauthorized, "Invalid installation token")
		return
	}
	w.Header().Set("Retry-After", "1")
	writeError(w, http.StatusServiceUnavailable, "Installation access is temporarily unavailable")
}

func (s *server) registerTrustedStremioRoutes(mux *http.ServeMux) {
	protect := func(manifest bool, action func(http.ResponseWriter, *http.Request, *aiosources.PublicInstallation)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			release, ok := s.enterConnection(w, r, true)
			if !ok {
				return
			}
			defer release()
			budget, err := s.options.Store.Runtime.ConnectionTimeout(r.Context(), "stremio")
			if err != nil {
				trustedStremioAccessError(w, err)
				return
			}
			if manifest {
				budget = min(budget, 5*time.Second)
			}
			r, cancel, ok := withStremioTimeout(w, r, budget)
			if !ok {
				return
			}
			defer cancel()
			ctx := r.Context()
			connection, err := s.options.AIOSources.Access.OpenTrustedConnection(ctx, s.connectionOrigin(), "stremio", r.PathValue("configuration"))
			if err != nil {
				trustedStremioAccessError(w, err)
				return
			}
			grant := model.TrustedGrant{UserID: connection.UserID, Generation: connection.Generation}
			ctx = outbound.WithActor(ctx, model.NetworkActor{Role: model.NetworkAudienceTrusted, UserID: grant.UserID})
			r = r.WithContext(ctx)
			visitor := &aiosources.PublicInstallation{Trusted: &grant, Generation: grant.Generation, Audience: s.connectionOrigin(), Preferences: connection.Preferences}
			if !manifest {
				visitor, err = s.options.AIOSources.Access.TrustedVisitorWithCredentials(ctx, grant, s.connectionOrigin(), "stremio", connection.Preferences, connection.Services, connection.Announces)
				if err != nil {
					trustedStremioAccessError(w, err)
					return
				}
			}
			defer func() { clear(visitor.Services); clear(visitor.Announces) }()
			action(w, r, visitor)
		}
	}
	s.registerVisitorStremioRoutes(mux, visitorStremioConfig{
		prefix:          "/trusted/stremio",
		historyOrigin:   "trusted",
		configureTarget: "/trusted/connections/stremio",
		originFn:        s.connectionOrigin,
		onInvalidStream: func(w http.ResponseWriter, r *http.Request) {
			s.options.AIOSources.Player.RecordAddonRequest("trusted", "stream", r.PathValue("type"), "", time.Now(), model.ErrInvalid)
			writeError(w, http.StatusBadRequest, "Invalid stream resource")
		},
		onAuthFail: trustedStremioAccessError,
		protect:    protect,
	})
}
