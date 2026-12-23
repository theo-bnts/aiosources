package httpapi

import (
	"net/http"

	"github.com/theo-bnts/aiosources/internal/diagnostics"
	"github.com/theo-bnts/aiosources/internal/model"
)

func (s *server) registerRunRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/runs", s.auth.protect(s.listRuns))
	mux.HandleFunc("POST /api/runs", s.auth.protect(s.startRun))
	mux.HandleFunc("GET /api/runs/{id}", s.auth.protect(s.getRun))
	mux.HandleFunc("POST /api/runs/{id}/pause", s.auth.protect(s.pauseRun))
	mux.HandleFunc("POST /api/runs/{id}/cancel", s.auth.protect(s.cancelRun))
	mux.HandleFunc("POST /api/runs/{id}/resume", s.auth.protect(s.resumeRun))
	mux.HandleFunc("POST /api/runs/{id}/discard-preparation", s.auth.protect(s.discardRunPreparation))
	mux.HandleFunc("GET /api/runs/{id}/events", s.auth.protect(s.runEvents))
	mux.HandleFunc("GET /api/events", s.auth.protect(s.events))
}

func (s *server) startRun(w http.ResponseWriter, r *http.Request) {
	var request model.StartRun
	if !decodeJSON(w, r, &request) {
		return
	}
	run, err := s.options.Jobs.Enqueue(r.Context(), request)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

func (s *server) listRuns(w http.ResponseWriter, r *http.Request) {
	options, query, ok := listOptionsWithQuery(w, r)
	if !ok {
		return
	}
	options.SourceKind = query.Get("source_kind")
	if options.SourceKind != "" && options.SourceKind != "source" && options.SourceKind != "remote" {
		respondError(w, model.ErrInvalid)
		return
	}
	result, err := s.options.Store.Runs.ListRuns(r.Context(), options)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, normalizedList(result))
}

func (s *server) getRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.options.Store.Runs.GetRun(r.Context(), r.PathValue("id"))
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *server) pauseRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.options.Jobs.Pause(r.Context(), r.PathValue("id"))
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *server) cancelRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.options.Jobs.Cancel(r.Context(), r.PathValue("id"))
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *server) resumeRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.options.Jobs.Resume(r.Context(), r.PathValue("id"))
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

func (s *server) discardRunPreparation(w http.ResponseWriter, r *http.Request) {
	run, err := s.options.Jobs.DiscardPreparation(r.Context(), r.PathValue("id"))
	if err != nil {
		respondError(w, err)
		return
	}
	s.options.Health.Refresh()
	writeJSON(w, http.StatusOK, run)
}

func (s *server) runEvents(w http.ResponseWriter, r *http.Request) {
	options, ok := listOptions(w, r)
	if !ok {
		return
	}
	result, err := s.options.Store.Runs.Events(r.Context(), r.PathValue("id"), options)
	if err != nil {
		respondError(w, err)
		return
	}
	for i := range result.Items {
		diagnostics.SanitizeFailureDiagnostics(result.Items[i].Data)
	}
	writeJSON(w, http.StatusOK, normalizedList(result))
}
