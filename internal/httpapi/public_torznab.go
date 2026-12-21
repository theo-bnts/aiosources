package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/aiosources"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/release"
	"github.com/theo-bnts/aiosources/internal/store"
)

func (s *server) registerPublicTorznabRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/public/torznab/install", func(w http.ResponseWriter, r *http.Request) {
		release, ok := s.enterPublicSetup(w, r)
		if !ok {
			return
		}
		defer release()
		var input struct {
			// Torznab only preserves previously validated service keys inside the
			// browser credential. Its connection key never contains those keys.
			Options         model.PublicTorznabOptions `json:"options"`
			Credential      string                     `json:"credential"`
			Announces       map[string]string          `json:"announces"`
			RemoveAnnounces []string                   `json:"remove_announces"`
		}
		defer func() { clear(input.Announces) }()
		if !decodeJSONWithLimit(w, r, &input, 2*aiosources.MaxPublicInstallationSize) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		saved, err := s.options.AIOSources.Access.ResolvePublicCredential(ctx, s.auth.origin, aiosources.PublicCredentialChanges{Credential: input.Credential, Announces: input.Announces, RemoveAnnounces: input.RemoveAnnounces})
		if err != nil {
			publicCredentialError(w, err)
			return
		}
		defer func() { clear(saved.Services); clear(saved.Announces) }()
		key, err := s.options.AIOSources.Access.CreatePublicTorznab(ctx, s.auth.origin, input.Options, saved.Announces)
		if err != nil {
			if errors.Is(err, model.ErrNotFound) {
				writeError(w, http.StatusNotFound, "Public Torznab is disabled")
				return
			}
			if errors.Is(err, model.ErrInvalid) || errors.Is(err, model.ErrConfigurationLimit) {
				writeError(w, http.StatusBadRequest, "Check public Torznab access, filters and your complete announce URLs. Shorten optional URLs if the configuration is too large.")
				return
			}
			respondError(w, err)
			return
		}
		credential, err := s.options.AIOSources.Access.PublicBrowserCredential(ctx, s.auth.origin, saved)
		if err != nil {
			publicCredentialError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, struct {
			aiosources.PublicBrowserCredential
			URL    string `json:"url"`
			APIKey string `json:"api_key"`
		}{credential, s.auth.origin + "/public/torznab/api", key})
	})
	mux.HandleFunc("/public/torznab/api", s.publicTorznabFeed)
}

func (s *server) publicTorznabFeed(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	if !prepareTorznabFeedRequest(w, r) {
		return
	}
	trusted := strings.HasPrefix(r.URL.Path, "/trusted/")
	invalidConfigMsg := "Invalid public configuration"
	if trusted {
		invalidConfigMsg = "Invalid trusted configuration"
	}
	if (!trusted && !s.publicOriginAllowed()) || (trusted && s.connectionOrigin() == "") {
		torznabError(w, 401, 100, invalidConfigMsg)
		return
	}
	var releaseSlot func()
	var retry int
	var admissionErr error
	if trusted {
		releaseSlot, retry, admissionErr = s.reserveTrusted()
	} else {
		releaseSlot, retry, admissionErr = s.public.reserve(r, publicAddon)
	}
	if admissionErr != nil {
		torznabError(w, 503, 910, "Public access settings are unavailable")
		return
	}
	if releaseSlot == nil {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		torznabError(w, 429, 500, "Request limit reached")
		return
	}
	defer releaseSlot()
	budget, budgetErr := s.options.Store.Runtime.ConnectionTimeout(r.Context(), "torznab")
	if budgetErr != nil {
		torznabError(w, http.StatusServiceUnavailable, 910, "Connection settings are unavailable")
		return
	}
	controller := http.NewResponseController(w)
	ctx, cancel, err := withDeliveryDeadline(r.Context(), controller, start.Add(budget))
	if err != nil {
		torznabError(w, 503, 910, "Delivery unavailable")
		return
	}
	defer cancel()
	q, values, queryErr := torznabQuery(r.URL.RawQuery)
	if values == nil {
		torznabError(w, 400, 201, "Incorrect parameter")
		return
	}
	var visitor *aiosources.PublicTorznabInstallation
	if trusted {
		var connection aiosources.TrustedConnection
		connection, err = s.options.AIOSources.Access.OpenTrustedConnection(ctx, s.connectionOrigin(), "torznab", values.Get("apikey"))
		if err == nil {
			grant := model.TrustedGrant{UserID: connection.UserID, Generation: connection.Generation}
			_, e := s.options.Store.TrustedUser(ctx, grant)
			err = e
			visitor = &aiosources.PublicTorznabInstallation{Trusted: &grant, Announces: connection.Announces, Generation: connection.Generation, Audience: s.connectionOrigin(), Options: connection.Torznab}
		}
	} else {
		visitor, err = s.options.AIOSources.Access.OpenPublicTorznab(ctx, s.auth.origin, values.Get("apikey"))
	}
	if err != nil {
		if torznabTimeout(w, err) {
			return
		}
		if errors.Is(err, outbound.ErrAuth) || errors.Is(err, store.ErrAuthentication) || errors.Is(err, store.ErrCatalogAuthentication) {
			torznabError(w, 401, 100, invalidConfigMsg)
		} else {
			torznabError(w, 503, 910, "Search unavailable")
		}
		return
	}
	defer clear(visitor.Announces)
	if limit := time.Duration(visitor.Options.ResponseSeconds) * time.Second; limit > 0 && limit < budget {
		ctx, cancel, err = withDeliveryDeadline(r.Context(), controller, start.Add(limit))
		if err != nil {
			torznabError(w, 503, 910, "Delivery unavailable")
			return
		}
		defer cancel()
	}
	if queryErr != nil {
		writeTorznabQueryError(w, queryErr)
		return
	}
	// Services only select known shared availability; credentials are configured
	// in the recipient's download client. No provider calls or visitor rows here.
	q = q.WithPreferences(model.TorznabPreferences{ResultPreferences: visitor.Options.ResultPreferences, Services: visitor.Options.Services, CachedOnly: visitor.Options.CachedOnly})
	origin := s.auth.origin
	if trusted {
		origin = s.connectionOrigin()
	}
	var response any
	if q.Mode == "caps" {
		response = torznabCaps(model.Share{MediaTypes: visitor.Options.MediaTypes}, origin)
	} else {
		policy, announces, e := s.options.AIOSources.Access.PublicTorznabPolicy(ctx, visitor)
		if e != nil {
			if errors.Is(e, outbound.ErrAuth) {
				torznabError(w, 401, 100, invalidConfigMsg)
				return
			}
			torznabError(w, 503, 910, "Search unavailable")
			return
		}
		defer clear(announces)
		names := map[string]string{}
		list, e := s.options.AIOSources.Access.PublicSources(ctx)
		if visitor.Trusted != nil {
			list, e = s.options.AIOSources.Access.TrustedSources(ctx, *visitor.Trusted)
		}
		if e != nil {
			if errors.Is(e, outbound.ErrAuth) {
				torznabError(w, 401, 100, invalidConfigMsg)
				return
			}
			torznabError(w, 503, 910, "Search unavailable")
			return
		}
		for _, source := range list {
			names[source.ID] = source.Name
		}
		q.SourceNames = names
		result, e := s.options.Store.PublicTorznabCatalog(ctx, q, visitor.Options.Sources, visitor.Options.MediaTypes, policy, func(rec model.AIORecord) bool { return release.MatchesTorznabEpisode(rec, q.Season, q.Episode) })
		if e != nil {
			kind := "torznab.public_failed"
			if trusted {
				kind = "torznab.failed"
			}
			if !torznabTimeout(w, e) {
				torznabError(w, 503, 910, "Search unavailable; try again later")
			}
			s.recordFeedFailure(r, kind, start, http.StatusServiceUnavailable)
			return
		}
		if q.CachedOnly {
			announces = nil
		}
		response = torznabResults(result, names, origin, announces)
		kind := "torznab.public_searched"
		if trusted {
			kind = "torznab.searched"
		}
		if e = s.options.Store.Activity.RecordActivity(ctx, "debug", kind, "", "", "", map[string]any{"records": len(result.Items), "duration_ms": time.Since(start).Milliseconds()}); e != nil {
			torznabError(w, 503, 910, "Could not record request")
			return
		}
	}
	writeTorznabXMLResponse(w, r, controller, response, func() bool {
		if err := s.options.AIOSources.Access.ValidatePublicTorznab(ctx, visitor); err != nil {
			if torznabTimeout(w, err) {
				return false
			}
			if errors.Is(err, outbound.ErrAuth) || errors.Is(err, store.ErrAuthentication) || errors.Is(err, store.ErrCatalogAuthentication) {
				torznabError(w, 401, 100, invalidConfigMsg)
			} else {
				torznabError(w, 503, 910, "Search unavailable")
			}
			return false
		}
		return true
	})
}
