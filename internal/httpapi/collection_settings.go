package httpapi

import (
	"net/http"

	"github.com/theo-bnts/aiosources/internal/model"
)

func (s *server) registerCollectionSettingsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/collections", s.auth.protect(s.collectionSettings))
	mux.HandleFunc("PUT /api/settings/collections", s.auth.protect(s.updateCollectionSettings))
}

func (s *server) collectionSettings(w http.ResponseWriter, r *http.Request) {
	overview, err := s.options.Store.CollectionOverview(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *server) updateCollectionSettings(w http.ResponseWriter, r *http.Request) {
	var settings model.CollectionSettings
	if !decodeCompleteJSON(w, r, &settings) {
		return
	}
	if !settings.Valid() {
		writeError(w, http.StatusBadRequest, "Collection settings contain an invalid value or revision")
		return
	}
	if err := s.options.Store.Runs.UpdateCollectionSettings(r.Context(), settings); err != nil {
		respondError(w, err)
		return
	}
	s.collectionSettings(w, r)
}
