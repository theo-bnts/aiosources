package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/aiosource"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
)

func (s *server) registerPublicSharingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/public-catalog", s.auth.protect(func(w http.ResponseWriter, r *http.Request) {
		policy, err := s.options.Store.PublicCatalogPolicy(r.Context())
		if err != nil {
			respondError(w, err)
			return
		}
		sources, _, err := s.validSharingSources()
		if err != nil {
			respondError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"policy": policy, "fields": store.CatalogFields(), "sources": sources})
	}))
	mux.HandleFunc("PUT /api/public-catalog", s.auth.protect(func(w http.ResponseWriter, r *http.Request) {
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
		if err := s.options.Store.SetPublicCatalogPolicy(r.Context(), policy); err != nil {
			respondError(w, err)
			return
		}
		s.options.AIOSource.WakeCatalogSeed()
		w.WriteHeader(http.StatusNoContent)
	}))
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
		configuration, password, err := s.options.AIOSource.CreatePublicCatalog(ctx, s.auth.origin, options)
		if err != nil {
			if errors.Is(err, store.ErrCatalogAuthentication) {
				writeError(w, http.StatusUnprocessableEntity, "Selected catalog data is no longer available")
			} else {
				respondError(w, err)
			}
			return
		}
		if err = s.options.Store.RecordActivity(ctx, "debug", "catalog.public_link_created", "", "", "", map[string]any{"records": 0}); err != nil {
			respondError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"url": s.auth.origin + "/public/catalogs/" + configuration, "password": password})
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
		var connection aiosource.TrustedConnection
		connection, err = s.options.AIOSource.OpenTrustedConnection(ctx, s.connectionOrigin(), "catalog", password)
		if err == nil {
			configuration, e := aiosource.EncodePublicCatalogOptions(connection.Catalog)
			if e != nil || configuration != r.PathValue("configuration") {
				err = outbound.ErrAuth
			} else {
				grant = model.PublicCatalogGrant{PublicCatalogOptions: connection.Catalog, Trusted: &model.TrustedGrant{UserID: connection.UserID, Generation: connection.Generation}}
			}
		}
	} else {
		grant, err = s.options.AIOSource.OpenPublicCatalog(ctx, s.auth.origin, r.PathValue("configuration"), password)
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
		if err = s.options.Store.RecordActivity(ctx, "debug", kind, "", "", "", map[string]any{"records": records, "duration_ms": time.Since(start).Milliseconds(), "done": result.NextCursor == ""}); err != nil {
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
