package httpapi

import (
	"net/http"

	"github.com/theo-bnts/aiosources/internal/aiosource"
	"github.com/theo-bnts/aiosources/internal/model"
)

func (s *server) registerDebridRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/debrid/controls", s.auth.protect(s.debridControls))
	mux.HandleFunc("GET /api/debrid/statistics", s.auth.protect(s.cacheStatistics))
}

func (s *server) cacheStatistics(w http.ResponseWriter, r *http.Request) {
	items, err := s.options.AIOSource.CacheStatistics(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	writeItems(w, items)
}

func (s *server) debridControls(w http.ResponseWriter, r *http.Request) {
	c, err := s.options.Store.AIOConfig(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	pending, failed, err := s.options.Store.DebridCleanupCounts(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	syncing, matching, _ := s.options.AIOSource.State()
	type cleanupCounts struct {
		Pending int64 `json:"pending"`
		Failed  int64 `json:"failed"`
	}
	writeJSON(w, http.StatusOK, struct {
		Config      model.AIOConfig      `json:"config"`
		Cleanup     cleanupCounts        `json:"cleanup"`
		Syncing     bool                 `json:"syncing"`
		Matching    bool                 `json:"matching"`
		Maintenance aiosource.ResetState `json:"maintenance"`
	}{c, cleanupCounts{pending, failed}, syncing, matching, s.options.AIOSource.ResetState()})
}
