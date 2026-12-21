package httpapi

import (
	"net/http"

	"github.com/theo-bnts/aiosources/internal/model"
)

func (s *server) registerSourceStatisticsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/files/statistics", s.auth.protect(s.fileStatistics))
	mux.HandleFunc("GET /api/source-torrent-stats", s.auth.protect(s.sourceTorrentStats))
}

func (s *server) sourceTorrentStats(w http.ResponseWriter, r *http.Request) {
	sources, err := s.options.Providers.List()
	if err != nil {
		respondError(w, err)
		return
	}
	ids := make([]string, len(sources))
	for index, source := range sources {
		ids[index] = source.ID
	}
	ctx, cancel, ok := withStatisticsDeadline(w, r)
	if !ok {
		return
	}
	defer cancel()
	items, err := s.options.Store.SourceTorrentStats(ctx, ids)
	if err != nil {
		respondError(w, err)
		return
	}
	if s.options.Health != nil {
		if report := s.options.Health.Report(); report != nil && report.Database.Available && report.Database.MeasuredAt != nil {
			estimates := make(map[string]int64, len(report.SourceStorage))
			for _, estimate := range report.SourceStorage {
				estimates[estimate.ProviderID] = estimate.Bytes
			}
			for i := range items.Items {
				if size, ok := estimates[items.Items[i].ProviderID]; ok {
					items.Items[i].Storage = &model.SourceStorageUsage{Bytes: size, MeasuredAt: *report.Database.MeasuredAt}
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *server) fileStatistics(w http.ResponseWriter, r *http.Request) {
	sources, err := s.options.Providers.List()
	if err != nil {
		respondError(w, err)
		return
	}
	type fileSource struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Remote   bool   `json:"remote"`
		Imported int64  `json:"imported"`
	}
	items := make([]fileSource, 0, len(sources))
	var total int64
	if len(sources) > 0 {
		var counts map[string]int64
		counts, total, err = s.options.Store.Statistics.FileCounts(r.Context())
		if err != nil {
			respondError(w, err)
			return
		}
		for _, source := range sources {
			items = append(items, fileSource{ID: source.ID, Name: source.Name, Remote: source.RemoteCatalog, Imported: counts[source.ID]})
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Items    []fileSource `json:"items"`
		Imported int64        `json:"imported"`
	}{items, total})
}
