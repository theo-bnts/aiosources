package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/aiosources"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

func (s *server) registerCatalogRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/catalog-downloads/{token}", s.auth.protect(s.catalogFile))
	mux.HandleFunc("GET /api/catalog/search", s.auth.protect(s.catalogSearch))
	mux.HandleFunc("GET /api/catalog/trending", s.auth.protect(s.catalogTrending))
	mux.HandleFunc("GET /api/catalog/torrents", s.auth.protect(s.catalogTorrents))
	mux.HandleFunc("GET /api/catalog/{id}", s.auth.protect(s.catalogTitle))
	mux.HandleFunc("GET /api/catalog/{id}/releases", s.auth.protect(s.catalogReleases))
	mux.HandleFunc("POST /api/catalog/{id}/availability", s.auth.protect(s.catalogAvailability))
	mux.HandleFunc("POST /api/catalog/{id}/download", s.auth.protect(s.catalogDownload))
}

func catalogID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	if r.PathValue("id") == "torrents" {
		return 0, true
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 53)
	if err != nil || id < 1 {
		respondError(w, model.ErrNotFound)
		return 0, false
	}
	return id, true
}

func (s *server) catalogTorrents(w http.ResponseWriter, r *http.Request) {
	opts, selection, filters, ok := catalogReleaseInput(w, r)
	if !ok {
		return
	}
	if err := validTorrentSearch(opts, selection); err != nil {
		respondError(w, err)
		return
	}
	result, err := s.options.AIOSources.Catalog.CatalogTorrents(r.Context(), opts, filters, nil)
	if err != nil {
		respondError(w, err)
		return
	}
	s.annotateReleaseArchiveSupport(r.Context(), model.NetworkActor{Role: model.NetworkAudienceAdmin}, result.Items)
	writeJSON(w, http.StatusOK, result)
}

var errShortSearch = model.NewValidationError("Enter at least two letters or digits to search.")

func shortSearch(query string) bool {
	return len([]rune(release.Normalize(query))) < 2
}

func validTorrentSearch(opts model.ListOptions, selection model.CatalogSelection) error {
	if shortSearch(opts.Query) {
		return errShortSearch
	}
	if selection.Season != nil || selection.Episode != nil || selection.File != "" {
		return model.ErrInvalid
	}
	return nil
}

func catalogSearchInput(w http.ResponseWriter, r *http.Request) (model.ListOptions, model.CatalogSearchFilters, bool) {
	opts, ok := listOptions(w, r)
	filters := model.CatalogSearchFilters{Type: r.URL.Query().Get("type"), Language: catalogLanguage(r)}
	if !ok {
		return opts, filters, false
	}
	if shortSearch(opts.Query) {
		respondError(w, errShortSearch)
		return opts, filters, false
	}
	if raw := r.URL.Query().Get("year"); raw != "" {
		year, err := strconv.Atoi(raw)
		if err != nil || len(raw) != 4 || year < 1000 || year > 9999 {
			writeError(w, http.StatusUnprocessableEntity, "Enter a single four-digit year.")
			return opts, filters, false
		}
		filters.Year = year
	}
	if raw := r.URL.Query().Get("include_unavailable"); raw != "" {
		include, err := strconv.ParseBool(raw)
		if err != nil {
			respondError(w, model.ErrInvalid)
			return opts, filters, false
		}
		filters.IncludeUnavailable = include
	}
	return opts, filters, true
}

func (s *server) catalogSearch(w http.ResponseWriter, r *http.Request) {
	opts, filters, ok := catalogSearchInput(w, r)
	if !ok {
		return
	}
	items, err := s.options.AIOSources.Catalog.CatalogSearch(r.Context(), opts, filters)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func catalogTrendingInput(w http.ResponseWriter, r *http.Request) (model.CatalogTrendingOptions, bool) {
	query, ok := requestQuery(w, r)
	if !ok {
		return model.CatalogTrendingOptions{}, false
	}
	period := query.Get("period")
	if period == "" {
		period = model.DefaultTrendingPeriod
	}
	if _, valid := model.TrendingPeriodDays(period); !valid {
		writeError(w, http.StatusUnprocessableEntity, "Choose a supported trending period: day, week, month, quarter or year.")
		return model.CatalogTrendingOptions{}, false
	}
	limit := model.DefaultTrendingLimit
	if raw := query.Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > model.MaxTrendingLimit {
			writeError(w, http.StatusUnprocessableEntity, "Choose a trending limit between 1 and 100.")
			return model.CatalogTrendingOptions{}, false
		}
		limit = parsed
	}
	category := query.Get("category")
	if category != "" && !model.ValidTrendingCategory(category) {
		writeError(w, http.StatusUnprocessableEntity, "Choose a supported trending category: videos, games, software, music or books.")
		return model.CatalogTrendingOptions{}, false
	}
	return model.CatalogTrendingOptions{
		Period:   period,
		Language: catalogLanguage(r),
		Limit:    limit,
		Category: category,
	}, true
}

func (s *server) catalogTrending(w http.ResponseWriter, r *http.Request) {
	opts, ok := catalogTrendingInput(w, r)
	if !ok {
		return
	}
	result, err := s.options.AIOSources.Catalog.CatalogTrending(r.Context(), opts)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
func (s *server) catalogTitle(w http.ResponseWriter, r *http.Request) {
	id, ok := catalogID(w, r)
	if !ok {
		return
	}
	if len(r.URL.Query().Get("q")) > 500 {
		respondError(w, model.ErrInvalid)
		return
	}
	item, err := s.options.AIOSources.Catalog.CatalogTitle(r.Context(), id, catalogLanguage(r), release.Normalize(r.URL.Query().Get("q")))
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}
func catalogReleaseInput(w http.ResponseWriter, r *http.Request) (model.ListOptions, model.CatalogSelection, model.CatalogReleaseFilters, bool) {
	opts, ok := listOptions(w, r)
	selection := model.CatalogSelection{File: r.URL.Query().Get("file")}
	filters := model.CatalogReleaseFilters{Type: r.URL.Query().Get("type")}
	if !ok {
		return opts, selection, filters, false
	}
	for key, dest := range map[string]**int{"season": &selection.Season, "episode": &selection.Episode} {
		if raw := r.URL.Query().Get(key); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil {
				respondError(w, model.ErrInvalid)
				return opts, selection, filters, false
			}
			*dest = &n
		}
	}
	opts.Sort = r.URL.Query().Get("sort")
	preferences := model.StreamPreferences{Language: catalogLanguage(r), Mode: r.URL.Query().Get("language_mode")}
	if raw := r.URL.Query().Get("sorting"); raw != "" {
		if len(raw) > 512 {
			respondError(w, model.ErrInvalid)
			return opts, selection, filters, false
		}
		decoder := json.NewDecoder(bytes.NewBufferString(raw))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&preferences.Sorting) != nil || decoder.Decode(new(any)) != io.EOF {
			respondError(w, model.ErrInvalid)
			return opts, selection, filters, false
		}
	}
	if raw := r.URL.Query().Get("response_seconds"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			respondError(w, model.ErrInvalid)
			return opts, selection, filters, false
		}
		preferences.ResponseSeconds = n
	}
	if !aiosources.ValidCatalogPreferences(preferences) {
		respondError(w, model.ErrInvalid)
		return opts, selection, filters, false
	}
	filters.StreamPreferences = preferences
	for key, dest := range map[string]*bool{
		"cached_only":     &filters.CachedOnly,
		"defer_cache":     &filters.DeferCache,
		"skip_seeders":    &filters.SkipSeeders,
		"confirm_seeders": &filters.ConfirmSeeders,
	} {
		if raw := r.URL.Query().Get(key); raw != "" {
			value, err := strconv.ParseBool(raw)
			if err != nil {
				respondError(w, model.ErrInvalid)
				return opts, selection, filters, false
			}
			*dest = value
		}
	}
	return opts, selection, filters, true
}

func (s *server) catalogReleases(w http.ResponseWriter, r *http.Request) {
	id, ok := catalogID(w, r)
	if !ok {
		return
	}
	opts, selection, filters, ok := catalogReleaseInput(w, r)
	if !ok {
		return
	}
	items, err := s.options.AIOSources.Catalog.CatalogReleases(r.Context(), id, selection, opts, filters)
	if err != nil {
		respondError(w, err)
		return
	}
	s.annotateReleaseArchiveSupport(r.Context(), model.NetworkActor{Role: model.NetworkAudienceAdmin}, items.Items)
	writeJSON(w, http.StatusOK, items)
}

func (s *server) catalogAvailability(w http.ResponseWriter, r *http.Request) {
	id, ok := catalogID(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 65*time.Second)
	defer cancel()
	s.streamCatalogAvailability(w, r.WithContext(ctx), id, nil)
}

func (s *server) streamCatalogAvailability(w http.ResponseWriter, r *http.Request, id int64, visitor *aiosources.PublicInstallation) {
	var input model.CatalogAvailabilityInput
	if !decodeAdmittedJSON(w, r, &input, 256*1024) {
		return
	}
	stream, err := s.options.AIOSources.Catalog.PrepareCatalogAvailability(r.Context(), id, input, visitor)
	if err != nil {
		respondError(w, err)
		return
	}
	defer stream.Close()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	const writeTimeout = 15 * time.Second
	if err := writeStreamChunk(w, nil, writeTimeout); err != nil {
		return
	}
	actor := visitorNetworkActor(visitor)
	_ = stream.Run(r.Context(), func(update model.CatalogAvailabilityUpdate) error {
		s.annotateAvailabilityArchiveSupport(r.Context(), actor, update.Updates)
		payload, err := json.Marshal(update)
		if err != nil {
			return err
		}
		return writeStreamChunk(w, append(payload, '\n'), writeTimeout)
	})
}
func (s *server) catalogDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := catalogID(w, r)
	if !ok {
		return
	}
	var input model.CatalogDownloadInput
	if !decodeJSON(w, r, &input) {
		return
	}
	if input.AllFiles && input.File != "" {
		respondError(w, model.ErrInvalid)
		return
	}
	if input.AllFiles && model.IsDebridService(input.Service) {
		actor := model.NetworkActor{Role: model.NetworkAudienceAdmin}
		if !s.archiveServiceRelayAllowed(r.Context(), actor, input.Service) {
			writeArchiveDirectConflict(w, actor)
			return
		}
	}
	item, err := s.options.AIOSources.Catalog.CatalogDownload(r.Context(), id, input)
	s.writeCatalogDownload(w, r, item, err)
}

func catalogLanguage(r *http.Request) string {
	value := r.URL.Query().Get("language")
	if value == "" {
		value = strings.Split(strings.Split(r.Header.Get("Accept-Language"), ",")[0], ";")[0]
	}
	if lang := aiosources.NormalizeLanguage(value); lang != "" {
		return lang
	}
	return "en"
}
