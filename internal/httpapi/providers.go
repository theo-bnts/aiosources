package httpapi

import (
	"errors"
	"net/http"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/scheduling"
)

func (s *server) listProviders(w http.ResponseWriter, r *http.Request) {
	items, err := s.options.Providers.List()
	if err != nil {
		respondError(w, err)
		return
	}
	if items == nil {
		items = []model.ProviderSummary{}
	}
	ids := make([]string, len(items))
	for index := range items {
		ids[index] = items[index].ID
	}
	latest, err := s.options.Store.LatestRuns(r.Context(), ids)
	if err != nil {
		respondError(w, err)
		return
	}
	for index := range items {
		if items[index].Issues == nil {
			items[index].Issues = []string{}
		}
		if last, ok := latest[items[index].ID]; ok {
			items[index].LastRun = &last
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *server) listSchedules(w http.ResponseWriter, r *http.Request) {
	items, err := s.options.Jobs.Schedules(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *server) getProvider(w http.ResponseWriter, r *http.Request) {
	document, err := s.options.Providers.Get(r.PathValue("id"))
	if err != nil {
		respondError(w, err)
		return
	}
	if document.Issues == nil {
		document.Issues = []string{}
	}
	if document.Provider.IsRemoteCatalog() && document.Provider.CatalogSync == nil {
		if sync, syncErr := scheduling.CatalogSynchronization(document.Provider); syncErr == nil {
			document.Provider.CatalogSync = &sync
		}
	}
	writeJSON(w, http.StatusOK, document)
}

func (s *server) validateProvider(w http.ResponseWriter, r *http.Request) {
	var input struct {
		JSON string `json:"json"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if !s.sourceSizeAllowed(w, r, input.JSON) {
		return
	}
	result := s.options.Providers.Validate(input.JSON)
	if result.Issues == nil {
		result.Issues = []string{}
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) saveProvider(w http.ResponseWriter, r *http.Request) {
	var input struct {
		JSON     string `json:"json"`
		Revision string `json:"revision"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if !s.sourceSizeAllowed(w, r, input.JSON) {
		return
	}
	document, err := s.options.Providers.Save(r.PathValue("id"), input.JSON, input.Revision)
	if err != nil {
		if errors.Is(err, model.ErrInvalid) && len(document.Issues) > 0 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "Invalid JSON configuration", "details": document.Issues})
			return
		}
		respondError(w, err)
		return
	}
	s.options.Jobs.Notify("provider", document.Provider.ID)
	if document.Issues == nil {
		document.Issues = []string{}
	}
	writeJSON(w, http.StatusOK, document)
}

func (s *server) deleteProvider(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Revision string `json:"revision"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	id := r.PathValue("id")
	err := s.options.Providers.DeleteWithCleanup(id, input.Revision, func(remove func() error) error {
		return s.options.Store.DeleteSourceData(r.Context(), id, remove)
	})
	if err != nil {
		respondError(w, err)
		return
	}
	s.options.Jobs.Notify("provider", id)
	w.WriteHeader(http.StatusNoContent)
}
