package httpapi

import (
	"net/http"

	"github.com/theo-bnts/aiosources/internal/model"
)

func (s *server) registerRawRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/raw", s.auth.protect(s.listRaw))
	mux.HandleFunc("GET /api/raw/{id}", s.auth.protect(s.rawDetail))
	mux.HandleFunc("GET /api/torrents", s.auth.protect(s.torrents))
}

func (s *server) listRaw(w http.ResponseWriter, r *http.Request) {
	options, ok := listOptions(w, r)
	if !ok {
		return
	}
	if options.RunID == "" {
		writeError(w, http.StatusBadRequest, "Select an import run to view its processed records")
		return
	}
	if !model.ValidSelection(options.Status, func(value string) bool {
		return value == "accepted" || value == "error" || value == "ignored" || value == "enrichment"
	}) {
		writeError(w, http.StatusBadRequest, "Unknown processing result")
		return
	}
	result, err := s.options.Store.Catalog.ListRaw(r.Context(), options)
	if err != nil {
		respondError(w, err)
		return
	}
	result.List = normalizedList(result.List)
	writeJSON(w, http.StatusOK, result)
}

func (s *server) rawDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := positiveID(w, r)
	if !ok {
		return
	}
	record, err := s.options.Store.Catalog.Raw(r.Context(), id)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, record)
}

func (s *server) torrents(w http.ResponseWriter, r *http.Request) {
	options, ok := torrentListOptions(w, r)
	if !ok {
		return
	}
	result, err := s.options.Store.Catalog.ListTorrents(r.Context(), options)
	if err != nil {
		respondError(w, err)
		return
	}
	if err := s.projectTorrentFields(result.Items); err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, normalizedList(result))
}
