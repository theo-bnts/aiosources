package httpapi

import (
	"bytes"
	"fmt"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/model"
)

func (s *server) registerRawRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/raw", s.auth.protect(s.listRaw))
	mux.HandleFunc("GET /api/raw/{id}", s.auth.protect(s.rawDetail))
	mux.HandleFunc("GET /api/raw/{id}/download", s.auth.protect(s.rawDownload))
	mux.HandleFunc("GET /api/pages/{id}/download", s.auth.protect(s.pageDownload))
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
	result := struct {
		Record     model.RawRecord `json:"record"`
		Raw        *string         `json:"raw"`
		ByteLength *int            `json:"byte_length"`
		ValidUTF8  *bool           `json:"valid_utf8"`
	}{Record: record}
	if record.PayloadRetained {
		result.Raw = new(string(record.Raw))
		result.ByteLength = new(len(record.Raw))
		result.ValidUTF8 = new(utf8.Valid(record.Raw))
	}
	writeJSON(w, http.StatusOK, result)
}

func download(w http.ResponseWriter, r *http.Request, data []byte, filename string) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, filename, time.Time{}, bytes.NewReader(data))
}

func (s *server) rawDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := positiveID(w, r)
	if !ok {
		return
	}
	record, err := s.options.Store.Catalog.Raw(r.Context(), id)
	if err != nil {
		respondError(w, err)
		return
	}
	if !record.PayloadRetained {
		writeError(w, http.StatusNotFound, "Original record payload was not stored")
		return
	}
	download(w, r, record.Raw, fmt.Sprintf("record-%d.bin", id))
}

func (s *server) pageDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := positiveID(w, r)
	if !ok {
		return
	}
	data, _, err := s.options.Store.Catalog.RawPage(r.Context(), id)
	if err != nil {
		respondError(w, err)
		return
	}
	download(w, r, data, fmt.Sprintf("response-%d.bin", id))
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
