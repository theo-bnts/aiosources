package httpapi

import (
	"net/http"
	"strconv"

	"github.com/theo-bnts/aiosources/internal/model"
)

func (s *server) stremioStatistics(w http.ResponseWriter, r *http.Request) {
	item, err := s.options.Store.Statistics.StremioStatistics(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *server) stremioRequests(w http.ResponseWriter, r *http.Request) {
	opts, ok := listOptions(w, r)
	if !ok {
		return
	}
	origin, kind := r.URL.Query().Get("origin"), r.URL.Query().Get("kind")
	if !model.ValidSelection(origin, func(value string) bool { return value == "private" || value == "trusted" || value == "public" }) || !model.ValidSelection(kind, func(value string) bool { return value == "stream" || value == "manifest" || value == "playback" }) {
		writeError(w, http.StatusBadRequest, "Invalid request filters")
		return
	}
	items, err := s.options.Store.Statistics.ListStremioRequestsFiltered(r.Context(), opts, origin, kind)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *server) stremioRequest(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		respondError(w, model.ErrNotFound)
		return
	}
	item, err := s.options.Store.Statistics.StremioRequest(r.Context(), id)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}
