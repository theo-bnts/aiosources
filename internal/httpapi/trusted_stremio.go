package httpapi

import (
	"net/http"
	"time"

	"github.com/theo-bnts/aiosources/internal/aiosource"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

func (s *server) registerTrustedStremioRoutes(mux *http.ServeMux) {
	protect := func(manifest bool, action func(http.ResponseWriter, *http.Request, *aiosource.PublicInstallation)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			release, ok := s.enterConnection(w, r, true)
			if !ok {
				return
			}
			defer release()
			budget, err := s.options.Store.ConnectionTimeout(r.Context(), "stremio")
			if err != nil {
				respondError(w, err)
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
			connection, err := s.options.AIOSource.OpenTrustedConnection(ctx, s.connectionOrigin(), "stremio", r.PathValue("configuration"))
			if err != nil {
				respondError(w, err)
				return
			}
			grant := model.TrustedGrant{UserID: connection.UserID, Generation: connection.Generation}
			ctx = outbound.WithActor(ctx, model.NetworkActor{Role: model.NetworkAudienceTrusted, UserID: grant.UserID})
			r = r.WithContext(ctx)
			visitor := &aiosource.PublicInstallation{Trusted: &grant, Generation: grant.Generation, Audience: s.connectionOrigin(), Preferences: connection.Preferences}
			if !manifest {
				visitor, err = s.options.AIOSource.TrustedVisitorWithCredentials(ctx, grant, s.connectionOrigin(), "stremio", connection.Preferences, connection.Services, connection.Announces)
				if err != nil {
					respondError(w, err)
					return
				}
			}
			defer func() { clear(visitor.Services); clear(visitor.Announces) }()
			action(w, r, visitor)
		}
	}
	s.registerVisitorStremioRoutes(mux, visitorStremioConfig{
		prefix:          "/trusted/stremio",
		historyOrigin:   "private",
		configureTarget: "/trusted/connections/stremio",
		originFn:        s.connectionOrigin,
		onInvalidStream: func(w http.ResponseWriter, _ *http.Request) {
			respondError(w, model.ErrInvalid)
		},
		onAuthFail: respondError,
		protect:    protect,
	})
}
