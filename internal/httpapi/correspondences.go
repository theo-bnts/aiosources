package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
)

type correspondenceResponse struct {
	GroupID int64 `json:"group_id"`
}

func (s *server) registerCorrespondenceRoutes(mux *http.ServeMux) {
	s.handleAIOSources(mux, "GET", "/correspondences", s.aioCorrespondences)
	s.handleAIOSources(mux, "GET", "/correspondences/{id}", s.aioCorrespondenceDetail)
	s.handleAIOSources(mux, "DELETE", "/correspondences/{id}/members/{occurrence}", s.aioCorrespondenceUnlink)
	s.handleAIOSources(mux, "GET", "/correspondence-exclusions", s.aioCorrespondenceExclusions)
	s.handleAIOSources(mux, "DELETE", "/correspondence-exclusions/{occurrence}", s.aioCorrespondenceRestore)
}

func (s *server) aioCorrespondences(w http.ResponseWriter, r *http.Request) {
	opts, ok := listOptions(w, r)
	if !ok {
		return
	}
	rule := strings.TrimSpace(r.URL.Query().Get("rule"))
	if !model.ValidSelection(rule, model.ValidCorrespondenceRule) {
		writeError(w, http.StatusBadRequest, "Unknown correspondence rule")
		return
	}
	enrichedRaw := strings.TrimSpace(r.URL.Query().Get("enriched"))
	enrichedOnly := false
	if enrichedRaw != "" {
		parsed, err := strconv.ParseBool(enrichedRaw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "Invalid enriched filter")
			return
		}
		enrichedOnly = parsed
	}
	language := strings.TrimSpace(r.URL.Query().Get("language"))
	if language != "" {
		language = model.NormalizeLanguage(language)
	}
	result, err := s.options.Store.ListReleaseCorrespondences(r.Context(), model.ReleaseCorrespondenceOptions{
		ListOptions:  opts,
		Rule:         rule,
		EnrichedOnly: enrichedOnly,
		Language:     language,
	})
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) aioCorrespondenceDetail(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusNotFound, "Correspondence not found")
		return
	}
	language := strings.TrimSpace(r.URL.Query().Get("language"))
	if language != "" {
		language = model.NormalizeLanguage(language)
	}
	detail, err := s.options.Store.ReleaseCorrespondenceDetail(r.Context(), id, language)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *server) aioCorrespondenceUnlink(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusNotFound, "Correspondence not found")
		return
	}
	occurrence := r.PathValue("occurrence")
	nextGroupID, err := s.options.AIOSources.Identification.UnlinkCorrespondenceMember(r.Context(), id, occurrence)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, correspondenceResponse{GroupID: nextGroupID})
}

func (s *server) aioCorrespondenceExclusions(w http.ResponseWriter, r *http.Request) {
	opts, ok := listOptions(w, r)
	if !ok {
		return
	}
	result, err := s.options.Store.ListReleaseCorrespondenceExclusions(r.Context(), opts)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) aioCorrespondenceRestore(w http.ResponseWriter, r *http.Request) {
	groupID, err := s.options.AIOSources.Identification.RestoreCorrespondence(r.Context(), r.PathValue("occurrence"))
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, correspondenceResponse{GroupID: groupID})
}
