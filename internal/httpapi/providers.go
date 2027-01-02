package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/theo-bnts/aiosources/internal/connectors"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/scheduling"
)

func (s *server) registerProviderRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/providers", s.auth.protect(s.listProviders))
	mux.HandleFunc("GET /api/schedules", s.auth.protect(s.listSchedules))
	mux.HandleFunc("GET /api/providers/{id}", s.auth.protect(s.getProvider))
	mux.HandleFunc("PUT /api/providers/{id}", s.auth.protect(s.saveProvider))
	mux.HandleFunc("DELETE /api/providers/{id}", s.auth.protect(s.deleteProvider))
	mux.HandleFunc("POST /api/providers/validate", s.auth.protect(s.validateProvider))
	mux.HandleFunc("POST /api/providers/torznab-capabilities", s.auth.protect(s.inspectTorznabCapabilities))
	mux.HandleFunc("GET /api/adapters", s.auth.protect(func(w http.ResponseWriter, r *http.Request) {
		writeItems(w, connectors.Adapters())
	}))
}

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
	latest, err := s.options.Store.Runs.LatestRuns(r.Context(), ids)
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
	writeItems(w, items)
}

func (s *server) listSchedules(w http.ResponseWriter, r *http.Request) {
	items, err := s.options.Jobs.Schedules(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	writeItems(w, items)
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
			writeJSON(w, http.StatusUnprocessableEntity, struct {
				Message string   `json:"error"`
				Details []string `json:"details"`
			}{"Invalid JSON configuration", document.Issues})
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
	// Large sources can delete hundreds of thousands of records; lift the
	// server's default write deadline like backup operations do.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	id := r.PathValue("id")
	release, err := s.options.Jobs.HoldMetadata(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	defer release()
	err = s.options.Providers.DeleteWithCleanup(id, input.Revision, func(remove func() error) error {
		return s.options.Store.DeleteSourceData(r.Context(), id, remove)
	})
	if err != nil {
		respondError(w, err)
		return
	}
	s.options.Jobs.Notify("provider", id)
	s.options.Health.Refresh()
	w.WriteHeader(http.StatusNoContent)
}
