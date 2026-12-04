package httpapi

import (
	"net/http"
	"strconv"

	"github.com/theo-bnts/aiosources/internal/aiosource"
	"github.com/theo-bnts/aiosources/internal/model"
)

func (s *server) aioReviewDetail(w http.ResponseWriter, r *http.Request) {
	detail, err := s.options.Store.AIOReviewDetail(r.Context(), r.PathValue("id"), catalogLanguage(r))
	if err != nil {
		respondError(w, err)
		return
	}
	parsed := aiosource.ParseRelease(detail.Record.Title)
	detail.SuggestedQuery, detail.SuggestedYear = parsed.Title, parsed.Year
	if title, year, book := aiosource.BookSuggestion(detail.Record); book {
		detail.SuggestedQuery, detail.SuggestedYear = title, year
		detail.BookEvidence = detail.Record.BookHints
	} else if game := aiosource.ParseGameRelease(detail.Record); game.Game {
		detail.SuggestedQuery, detail.SuggestedYear = game.Title, game.Year
	} else if app := aiosource.ParseSoftwareRelease(detail.Record); app.Kind != "" {
		detail.SuggestedQuery = app.Title
		detail.SuggestedYear = nil
		detail.SoftwareEvidence = detail.Record.SoftwareHints
	} else if track := aiosource.ParseMusicRelease(detail.Record); track.Kind != "" {
		detail.SuggestedQuery = track.Title
		if track.Year > 0 {
			y := track.Year
			detail.SuggestedYear = &y
		} else {
			detail.SuggestedYear = nil
		}
		detail.MusicEvidence = detail.Record.MusicHints
	}
	writeJSON(w, http.StatusOK, detail)
}
func (s *server) aioReviewCandidates(w http.ResponseWriter, r *http.Request) {
	filters := model.CatalogSearchFilters{Language: catalogLanguage(r)}
	if raw := r.URL.Query().Get("year"); raw != "" {
		year, err := strconv.Atoi(raw)
		if err != nil || len(raw) != 4 || year < 1000 || year > 9999 {
			respondError(w, model.ErrInvalid)
			return
		}
		filters.Year = year
	}
	items, err := s.options.AIOSource.ReviewCandidates(r.Context(), r.URL.Query().Get("q"), r.URL.Query().Get("type"), filters)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
func (s *server) aioReviewSave(w http.ResponseWriter, r *http.Request) {
	var input model.AIOReviewInput
	if !decodeJSON(w, r, &input) {
		return
	}
	if err := s.options.AIOSource.SaveReview(r.Context(), r.PathValue("id"), input); err != nil {
		respondError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) stremioStatistics(w http.ResponseWriter, r *http.Request) {
	item, err := s.options.Store.StremioStatistics(r.Context())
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
	if !model.ValidSelection(origin, func(value string) bool { return value == "private" || value == "public" }) || !model.ValidSelection(kind, func(value string) bool { return value == "stream" || value == "manifest" || value == "playback" }) {
		writeError(w, http.StatusBadRequest, "Invalid request filters")
		return
	}
	items, err := s.options.Store.ListStremioRequestsFiltered(r.Context(), opts, origin, kind)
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
	item, err := s.options.Store.StremioRequest(r.Context(), id)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}
