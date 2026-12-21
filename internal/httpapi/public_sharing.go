package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/aiosources"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
)

func (s *server) registerCatalogPolicyRoutes(mux *http.ServeMux, path string, trusted bool) {
	mux.HandleFunc("GET "+path, s.auth.protect(func(w http.ResponseWriter, r *http.Request) {
		var (
			policy model.PublicCatalogPolicy
			err    error
		)
		if trusted {
			policy, err = s.options.Store.TrustedCatalogPolicy(r.Context())
		} else {
			policy, err = s.options.Store.PublicCatalogPolicy(r.Context())
		}
		if err != nil {
			respondError(w, err)
			return
		}
		sources, _, err := s.validSharingSources()
		if err != nil {
			respondError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, struct {
			Policy  model.PublicCatalogPolicy `json:"policy"`
			Fields  []string                  `json:"fields"`
			Sources []sharingSource           `json:"sources"`
		}{policy, store.CatalogFields(), sources})
	}))
	mux.HandleFunc("PUT "+path, s.auth.protect(func(w http.ResponseWriter, r *http.Request) {
		var policy model.PublicCatalogPolicy
		if !decodeJSON(w, r, &policy) {
			return
		}
		if len(policy.Sources) > 0 {
			_, valid, err := s.validSharingSources()
			if err != nil {
				respondError(w, err)
				return
			}
			for _, id := range policy.Sources {
				if !valid[id] {
					writeError(w, http.StatusUnprocessableEntity, "Every selected source must be an existing valid provider")
					return
				}
			}
		}
		var err error
		if trusted {
			err = s.options.Store.SetTrustedCatalogPolicy(r.Context(), policy)
		} else {
			err = s.options.Store.SetPublicCatalogPolicy(r.Context(), policy)
		}
		if err != nil {
			respondError(w, err)
			return
		}
		s.options.AIOSources.WakeCatalogSeed()
		w.WriteHeader(http.StatusNoContent)
	}))
}

func (s *server) registerPublicSharingRoutes(mux *http.ServeMux) {
	s.registerCatalogPolicyRoutes(mux, "/api/public-catalog", false)
	s.registerCatalogPolicyRoutes(mux, "/api/trusted-catalog", true)
	mux.HandleFunc("POST /api/public/catalogs/install", func(w http.ResponseWriter, r *http.Request) {
		release, ok := s.enterPublicSetup(w, r)
		if !ok {
			return
		}
		defer release()
		var options model.PublicCatalogOptions
		if !decodeJSONWithLimit(w, r, &options, 8192) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		configuration, password, err := s.options.AIOSources.Access.CreatePublicCatalog(ctx, s.auth.origin, options)
		if err != nil {
			if errors.Is(err, store.ErrCatalogAuthentication) {
				writeError(w, http.StatusUnprocessableEntity, "Selected catalog data is no longer available")
			} else {
				respondError(w, err)
			}
			return
		}
		if err = s.options.Store.Activity.RecordActivity(ctx, "debug", "catalog.public_link_created", "", "", "", map[string]any{"records": 0}); err != nil {
			respondError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, struct {
			URL      string `json:"url"`
			Password string `json:"password"`
		}{s.auth.origin + "/public/catalogs/" + configuration, password})
	})
	mux.HandleFunc("/public/catalogs/{configuration}", s.publicCatalogFeed)
}

func (s *server) publicCatalogFeed(w http.ResponseWriter, r *http.Request) {
	if !prepareCatalogFeedRequest(w, r, "Shared catalogs are read-only") {
		return
	}
	trusted := strings.HasPrefix(r.URL.Path, "/trusted/")
	if !trusted && !s.publicOriginAllowed() {
		writeError(w, http.StatusNotFound, "Public access is disabled")
		return
	}
	if trusted && s.connectionOrigin() == "" {
		writeError(w, http.StatusNotFound, "Trusted access requires an instance origin")
		return
	}
	release, ok := s.enterConnection(w, r, trusted)
	if !ok {
		return
	}
	defer release()
	password, ok := bearerPassword(r)
	if !ok {
		catalogFeedError(w, store.ErrCatalogAuthentication)
		return
	}
	ctx, cancel, controller, ok := s.catalogFeedContext(w, r, "Catalog delivery is unavailable")
	if !ok {
		return
	}
	defer cancel()
	var grant model.PublicCatalogGrant
	var err error
	if trusted {
		var connection aiosources.TrustedConnection
		connection, err = s.options.AIOSources.Access.OpenTrustedConnection(ctx, s.connectionOrigin(), "catalog", password)
		if err == nil {
			configuration, e := aiosources.EncodePublicCatalogOptions(connection.Catalog)
			if e != nil || configuration != r.PathValue("configuration") {
				err = outbound.ErrAuth
			} else {
				grant = model.PublicCatalogGrant{PublicCatalogOptions: connection.Catalog, Trusted: &model.TrustedGrant{UserID: connection.UserID, Generation: connection.Generation}}
			}
		}
	} else {
		grant, err = s.options.AIOSources.Access.OpenPublicCatalog(ctx, s.auth.origin, r.PathValue("configuration"), password)
	}
	if err != nil {
		if errors.Is(err, outbound.ErrAuth) || errors.Is(err, model.ErrNotFound) {
			catalogFeedError(w, store.ErrCatalogAuthentication)
		} else {
			respondError(w, err)
		}
		return
	}
	request, ok := catalogPageInput(w, r)
	if !ok {
		return
	}
	start := time.Now()
	result, revision, err := s.options.Store.PublicCatalogPage(ctx, grant, request)
	if err != nil {
		kind := "catalog.public_failed"
		if trusted {
			kind = "catalog.trusted_failed"
		}
		catalogFeedError(w, err)
		s.recordFeedFailure(r, kind, start, 0)
		return
	}
	writeCatalogFeedJSON(w, controller, request.Head, result, "Could not encode the catalog response", func() bool {
		records := len(result.Items)
		if request.Head {
			records = 0
		}
		kind := "catalog.public_exported"
		if trusted {
			kind = "catalog.trusted_exported"
		}
		if err = s.options.Store.Activity.RecordActivity(ctx, "debug", kind, "", "", "", map[string]any{"records": records, "duration_ms": time.Since(start).Milliseconds(), "done": result.NextCursor == ""}); err != nil {
			respondError(w, err)
			return false
		}
		if err = s.options.Store.ValidatePublicCatalog(ctx, grant, revision); err != nil {
			catalogFeedError(w, err)
			return false
		}
		return true
	})
}
