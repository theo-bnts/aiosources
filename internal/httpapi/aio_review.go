package httpapi

import (
	"net/http"
	"strconv"

	"github.com/theo-bnts/aiosources/internal/matching"
	"github.com/theo-bnts/aiosources/internal/model"
)

func (s *server) aioReviewDetail(w http.ResponseWriter, r *http.Request) {
	detail, err := s.options.Store.AIOReviewDetail(r.Context(), r.PathValue("id"), catalogLanguage(r))
	if err != nil {
		respondError(w, err)
		return
	}
	matching.SuggestReview(&detail)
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
	items, err := s.options.AIOSources.Identification.ReviewCandidates(r.Context(), r.URL.Query().Get("q"), r.URL.Query().Get("type"), filters)
	if err != nil {
		respondError(w, err)
		return
	}
	writeItems(w, items)
}
func (s *server) aioReviewSave(w http.ResponseWriter, r *http.Request) {
	var input model.AIOReviewInput
	if !decodeJSON(w, r, &input) {
		return
	}
	if err := s.options.AIOSources.Identification.SaveReview(r.Context(), r.PathValue("id"), input); err != nil {
		respondError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) aioMatches(w http.ResponseWriter, r *http.Request) {
	opts, ok := listOptions(w, r)
	if !ok {
		return
	}
	if !model.ValidSelection(opts.Status, model.IsIdentificationStatus) {
		writeError(w, http.StatusBadRequest, "Unknown identification result")
		return
	}
	ctx, cancel, ok := withStatisticsDeadline(w, r)
	if !ok {
		return
	}
	defer cancel()
	result, err := s.options.Store.ListAIOMatchDiagnostics(ctx, opts, catalogLanguage(r))
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
