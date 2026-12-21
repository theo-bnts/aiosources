package httpapi

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/release"
	"github.com/theo-bnts/aiosources/internal/store"
)

func prepareTorznabFeedRequest(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		torznabError(w, 405, 202, "Read-only endpoint")
		return false
	}
	return true
}

func writeTorznabQueryError(w http.ResponseWriter, err error) {
	code := 201
	if errors.Is(err, model.ErrNotFound) {
		code = 202
	}
	torznabError(w, 400, code, "Unsupported function or incorrect parameter")
}

func torznabTimeout(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		slog.Warn("Torznab request timed out")
	}
	torznabError(w, http.StatusServiceUnavailable, 910, "Delivery timed out or was interrupted")
	_ = http.NewResponseController(w).Flush()
	return true
}

func writeTorznabXMLResponse(w http.ResponseWriter, r *http.Request, controller *http.ResponseController, response any, validate func() bool) {
	body, err := xml.Marshal(response)
	if err != nil {
		torznabError(w, 503, 910, "Could not encode response")
		return
	}
	if validate != nil && !validate() {
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, xml.Header)
		_, _ = w.Write(body)
	}
	_ = controller.Flush()
}

func (s *server) torznabFeed(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	if !prepareTorznabFeedRequest(w, r) {
		return
	}
	origin := s.connectionOrigin()
	if origin == "" {
		torznabError(w, 503, 910, "Torznab origin is not configured")
		return
	}
	// Authenticate before reporting capabilities or parameter errors. A session,
	// Stremio token, public installation or catalog password is never sufficient.
	select {
	case s.torznab <- struct{}{}:
		defer func() { <-s.torznab }()
	default:
		w.Header().Set("Retry-After", "1")
		torznabError(w, 429, 500, "Request limit reached")
		return
	}
	q, values, queryErr := torznabQuery(r.URL.RawQuery)
	if values == nil {
		torznabError(w, 400, 201, "Incorrect parameter")
		return
	}
	budget, budgetErr := s.options.Store.Runtime.ConnectionTimeout(r.Context(), "torznab")
	if budgetErr != nil {
		torznabError(w, http.StatusServiceUnavailable, 910, "Connection settings are unavailable")
		return
	}
	controller := http.NewResponseController(w)
	deadline := started.Add(budget)
	ctx, cancel, err := withDeliveryDeadline(r.Context(), controller, deadline)
	if err != nil {
		torznabError(w, 503, 910, "Delivery unavailable")
		return
	}
	defer cancel()
	download, err := s.options.Store.BeginTorznabRequest(ctx, r.PathValue("id"), values.Get("apikey"))
	if err != nil {
		if torznabTimeout(w, err) {
			return
		}
		var quota *store.CatalogQuotaError
		if errors.As(err, &quota) {
			w.Header().Set("Retry-After", strconv.Itoa(quota.RetryAfter))
			torznabError(w, 429, 500, "Request limit reached")
		} else if errors.Is(err, store.ErrCatalogAuthentication) {
			torznabError(w, 401, 100, "Incorrect API key")
		} else {
			torznabError(w, 503, 910, "Delivery unavailable")
		}
		return
	}
	stop := context.AfterFunc(r.Context(), func() { _ = download.Close() })
	defer func() { stop(); _ = download.Close() }()
	if limit := download.Deadline(); limit.Before(deadline) {
		ctx, cancel, err = withDeliveryDeadline(r.Context(), controller, limit)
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
	share, err := s.options.Store.Sharing.Share(ctx, r.PathValue("id"))
	if err != nil {
		torznabError(w, 503, 910, "Delivery unavailable")
		return
	}
	var response any
	if q.Mode == "caps" {
		response = torznabCaps(share, origin)
	} else {

		match := func(rec model.AIORecord) bool {
			return release.MatchesTorznabEpisode(rec, q.Season, q.Episode)
		}
		providers, err := s.options.Providers.List()
		if err != nil {
			torznabError(w, 503, 910, "Search unavailable; try again later")
			return
		}
		names := map[string]string{}
		for _, p := range providers {
			names[p.ID] = p.Name
		}
		q.SourceNames = names
		result, e := download.Torznab(ctx, q, match)
		if e != nil {
			if errors.Is(e, store.ErrCatalogAuthentication) {
				torznabError(w, 401, 100, "Incorrect API key")
				return
			}
			if !torznabTimeout(w, e) {
				torznabError(w, 503, 910, "Search unavailable; try again later")
			}
			s.recordFeedFailure(r, "torznab.failed", started, http.StatusServiceUnavailable)
			return
		}
		response = torznabResults(result, names, origin)
		// Only counts enter ordinary seven-day logs. Never store the key, search
		// text, recipient URL, IP address, titles, hashes or returned magnets.
		if err = s.options.Store.Activity.RecordActivity(ctx, "debug", "torznab.searched", "", "", "", map[string]any{"records": len(result.Items), "duration_ms": time.Since(started).Milliseconds()}); err != nil {
			torznabError(w, 503, 910, "Could not record request")
			return
		}
	}
	writeTorznabXMLResponse(w, r, controller, response, func() bool {
		if err := download.Validate(ctx); err != nil {
			if torznabTimeout(w, err) {
				return false
			}
			if errors.Is(err, store.ErrCatalogAuthentication) || errors.Is(err, store.ErrAuthentication) || errors.Is(err, outbound.ErrAuth) {
				torznabError(w, 401, 100, "Incorrect API key")
			} else {
				torznabError(w, 503, 910, "Search unavailable")
			}
			return false
		}
		return true
	})
}
