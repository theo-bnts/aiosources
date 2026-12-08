package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/aiosource"
	"github.com/theo-bnts/aiosources/internal/model"
)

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
	if len([]rune(aiosource.Normalize(opts.Query))) < 2 || selection.Season != nil || selection.Episode != nil || selection.File != "" {
		respondError(w, model.ErrInvalid)
		return
	}
	result, err := s.options.AIOSource.CatalogTorrents(r.Context(), opts, filters, nil)
	if err != nil {
		respondError(w, err)
		return
	}
	s.annotateReleaseArchiveSupport(r.Context(), model.NetworkActor{Role: model.NetworkAudienceAdmin}, result.Items)
	writeJSON(w, http.StatusOK, result)
}
func catalogSearchInput(w http.ResponseWriter, r *http.Request) (model.ListOptions, model.CatalogSearchFilters, bool) {
	opts, ok := listOptions(w, r)
	filters := model.CatalogSearchFilters{Type: r.URL.Query().Get("type"), Language: catalogLanguage(r)}
	if !ok {
		return opts, filters, false
	}
	if len([]rune(aiosource.Normalize(opts.Query))) < 2 {
		writeError(w, http.StatusUnprocessableEntity, "Enter at least two letters or digits to search.")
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
	items, err := s.options.AIOSource.CatalogSearch(r.Context(), opts, filters)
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
			writeError(w, http.StatusUnprocessableEntity, "Choose a trending limit between 1 and 50.")
			return model.CatalogTrendingOptions{}, false
		}
		limit = parsed
	}
	return model.CatalogTrendingOptions{
		Period:   period,
		Language: catalogLanguage(r),
		Limit:    limit,
	}, true
}

func (s *server) catalogTrending(w http.ResponseWriter, r *http.Request) {
	opts, ok := catalogTrendingInput(w, r)
	if !ok {
		return
	}
	result, err := s.options.AIOSource.CatalogTrending(r.Context(), opts)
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
	item, err := s.options.AIOSource.CatalogTitle(r.Context(), id, catalogLanguage(r), aiosource.Normalize(r.URL.Query().Get("q")))
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}
func catalogReleaseInput(w http.ResponseWriter, r *http.Request) (model.ListOptions, model.CatalogSelection, model.CatalogReleaseFilters, bool) {
	opts, ok := listOptions(w, r)
	selection := model.CatalogSelection{File: r.URL.Query().Get("file")}
	filters := model.CatalogReleaseFilters{}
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
	if !aiosource.ValidCatalogPreferences(preferences) {
		respondError(w, model.ErrInvalid)
		return opts, selection, filters, false
	}
	filters.StreamPreferences = preferences
	if raw := r.URL.Query().Get("cached_only"); raw != "" {
		cached, err := strconv.ParseBool(raw)
		if err != nil {
			respondError(w, model.ErrInvalid)
			return opts, selection, filters, false
		}
		filters.CachedOnly = cached
	}
	if raw := r.URL.Query().Get("defer_cache"); raw != "" {
		deferred, err := strconv.ParseBool(raw)
		if err != nil {
			respondError(w, model.ErrInvalid)
			return opts, selection, filters, false
		}
		filters.DeferCache = deferred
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
	items, err := s.options.AIOSource.CatalogReleases(r.Context(), id, selection, opts, filters)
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

func (s *server) streamCatalogAvailability(w http.ResponseWriter, r *http.Request, id int64, visitor *aiosource.PublicInstallation) {
	var input model.CatalogAvailabilityInput
	if !decodeJSONWithLimit(w, r, &input, 256*1024) {
		return
	}
	stream, err := s.options.AIOSource.PrepareCatalogAvailability(r.Context(), id, input, visitor)
	if err != nil {
		respondError(w, err)
		return
	}
	defer stream.Close()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	if err := controller.SetWriteDeadline(time.Now().Add(15 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return
	}
	w.WriteHeader(http.StatusOK)
	_ = controller.Flush()
	actor := visitorNetworkActor(visitor)
	_ = stream.Run(r.Context(), func(update model.CatalogAvailabilityUpdate) error {
		s.annotateAvailabilityArchiveSupport(r.Context(), actor, update.Updates)
		payload, err := json.Marshal(update)
		if err != nil {
			return err
		}
		payload = append(payload, '\n')
		if err := controller.SetWriteDeadline(time.Now().Add(15 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		if _, err := w.Write(payload); err != nil {
			return err
		}
		if err := controller.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		return nil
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
	item, err := s.options.AIOSource.CatalogDownload(r.Context(), id, input)
	s.writeCatalogDownload(w, r, item, err)
}

func catalogLanguage(r *http.Request) string {
	value := r.URL.Query().Get("language")
	if value == "" {
		value = strings.Split(strings.Split(r.Header.Get("Accept-Language"), ",")[0], ";")[0]
	}
	if lang := aiosource.NormalizeLanguage(value); lang != "" {
		return lang
	}
	return "en"
}
