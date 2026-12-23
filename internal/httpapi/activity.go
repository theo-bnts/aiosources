package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func (s *server) registerActivityRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/logs", s.auth.protect(s.activityLogs))
}

func (s *server) activityLogs(w http.ResponseWriter, r *http.Request) {
	page, ok := listOptions(w, r)
	if !ok {
		return
	}
	options := model.LogOptions{ListOptions: page, Service: r.URL.Query().Get("service")}
	scopes := r.URL.Query().Get("scope")
	if !model.ValidSelection(scopes, func(value string) bool {
		return strings.HasPrefix(value, "source:") || strings.HasPrefix(value, "service:")
	}) {
		writeError(w, http.StatusBadRequest, "Invalid activity scope filter")
		return
	}
	options.Scopes = model.SelectionValues(scopes)
	options.Levels = []string{"info", "warn", "error"}
	if raw := r.URL.Query().Get("level"); raw != "" {
		if len(raw) > 32 {
			writeError(w, http.StatusBadRequest, "Invalid log level filter")
			return
		}
		options.Levels = strings.Split(raw, ",")
		for _, level := range options.Levels {
			if !model.IsActivityLevel(level) {
				writeError(w, http.StatusBadRequest, "Log levels must be debug, info, warn or error")
				return
			}
		}
	}
	for key, target := range map[string]**time.Time{"from": &options.From, "to": &options.To} {
		if raw := r.URL.Query().Get(key); raw != "" {
			value, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				writeError(w, http.StatusBadRequest, "Time filters must be RFC3339 timestamps")
				return
			}
			*target = &value
		}
	}
	if options.From != nil && options.To != nil && options.From.After(*options.To) {
		writeError(w, http.StatusBadRequest, "From must not be later than to")
		return
	}
	result, err := s.options.Store.Activity.Logs(r.Context(), options)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
