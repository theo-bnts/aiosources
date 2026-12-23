package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
)

var jsonNewline = []byte{'\n'}

func writeJSON(w http.ResponseWriter, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not encode the response")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(data)
	_, _ = w.Write(jsonNewline)
}

func writeItems[T any](w http.ResponseWriter, items []T) {
	writeJSON(w, http.StatusOK, struct {
		Items []T `json:"items"`
	}{items})
}

type errorResponse struct {
	Message string `json:"error"`
	Code    string `json:"code,omitempty"`
}

type statusResponse struct {
	Status string `json:"status"`
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorResponse{Message: message})
}

func respondError(w http.ResponseWriter, err error) {
	var provider *debrid.Error
	if errors.As(err, &provider) {
		if provider.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(provider.RetryAfter))
		}
		writeJSON(w, provider.HTTPStatus(), errorResponse{Message: provider.Error(), Code: provider.Code})
		return
	}
	var validationErr *model.ValidationError
	switch {
	case errors.Is(err, outbound.ErrAuth):
		writeError(w, http.StatusUnauthorized, "Invalid installation token")
	case errors.Is(err, store.ErrAuthentication):
		writeError(w, http.StatusUnauthorized, "Authentication required")
	case errors.Is(err, store.ErrCatalogAuthentication):
		writeError(w, http.StatusUnprocessableEntity, "Selected catalog data is no longer available")
	case errors.Is(err, outbound.ErrInvalidResponse):
		writeJSON(w, http.StatusBadGateway, errorResponse{Message: model.ProviderFailureMessage("invalid_response"), Code: "invalid_response"})
	case errors.Is(err, debrid.ErrNoMatchingFile):
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Message: "No unique matching video was found.", Code: "no_matching_file"})
	case errors.Is(err, model.ErrNotFound):
		writeError(w, http.StatusNotFound, "Item not found")
	case errors.Is(err, model.ErrBusy):
		writeJSON(w, http.StatusConflict, errorResponse{Message: "An operation is already queued or running. Wait for it to finish.", Code: "busy"})
	case errors.Is(err, model.ErrConflict):
		writeError(w, http.StatusConflict, "The state has changed. Reload before trying again.")
	case errors.Is(err, debrid.ErrArchiveTooManyFiles):
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Message: archiveTooManyFilesReason(), Code: "archive_too_many_files"})
	case errors.As(err, &validationErr):
		writeError(w, http.StatusUnprocessableEntity, validationErr.Error())
	case errors.Is(err, model.ErrInvalid):
		writeError(w, http.StatusUnprocessableEntity, "Invalid configuration or operation")
	case errors.Is(err, model.ErrConfigurationLimit):
		writeError(w, http.StatusUnprocessableEntity, "This configuration exceeds the instance's size limit. Reduce optional filters or announce URLs.")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusServiceUnavailable, "Operation interrupted or timed out")
	default:
		// Do not expose database connection strings, source URLs or payloads.
		var dbErr *store.DatabaseError
		if errors.As(err, &dbErr) {
			slog.Error("Administration operation failed", "error", dbErr.Error())
		} else {
			slog.Error("Administration operation failed", "error_type", fmt.Sprintf("%T", err))
		}
		writeError(w, http.StatusInternalServerError, "The operation failed. Check the service status.")
	}
}

func requestQuery(w http.ResponseWriter, r *http.Request, repeated ...string) (url.Values, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid query parameters")
		return nil, false
	}
	for key, values := range query {
		allowed := false
		for _, name := range repeated {
			allowed = allowed || key == name
		}
		if len(values) != 1 && !allowed {
			writeError(w, http.StatusBadRequest, "Query parameters must have a single value")
			return nil, false
		}
	}
	return query, true
}

func listOptionsWithQuery(w http.ResponseWriter, r *http.Request, repeated ...string) (model.ListOptions, url.Values, bool) {
	query, ok := requestQuery(w, r, repeated...)
	if !ok {
		return model.ListOptions{}, nil, false
	}
	options, ok := paginationOptions(w, query, 50, 200)
	if !ok {
		return options, nil, false
	}
	options.ProviderID, options.RunID, options.Status, options.Query = query.Get("provider"), query.Get("run"), query.Get("status"), query.Get("q")
	if !model.ValidSelection(options.ProviderID, func(value string) bool { return len(value) <= 128 }) || len(options.RunID) > 128 || len(options.Query) > 500 || !model.ValidSelection(options.Status, func(value string) bool { return len(value) <= 32 }) {
		writeError(w, http.StatusBadRequest, "Filter is too long")
		return options, nil, false
	}
	return options, query, true
}

func listOptions(w http.ResponseWriter, r *http.Request, repeated ...string) (model.ListOptions, bool) {
	options, _, ok := listOptionsWithQuery(w, r, repeated...)
	return options, ok
}

func normalizedList[T any](value model.List[T]) model.List[T] {
	if value.Items == nil {
		value.Items = []T{}
	}
	return value
}

func positiveID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "Invalid identifier")
		return 0, false
	}
	return id, true
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.options.Store.Ping(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "Database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Database string `json:"database"`
		Version  string `json:"version"`
	}{"ok", s.options.Version})
}
