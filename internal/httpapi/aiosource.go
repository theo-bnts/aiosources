package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/aiosource"
	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
)

func (s *server) registerAIOSource(mux *http.ServeMux) {
	if s.options.AIOSource == nil {
		return
	}
	s.registerPublicInstance(mux)
	mux.HandleFunc("GET /api/catalog-downloads/{token}", s.auth.protect(s.catalogFile))
	mux.HandleFunc("POST /api/operations/{id}/download", s.auth.protect(s.operationDownload))
	mux.HandleFunc("GET /api/catalog/search", s.auth.protect(s.catalogSearch))
	mux.HandleFunc("GET /api/catalog/trending", s.auth.protect(s.catalogTrending))
	mux.HandleFunc("GET /api/catalog/torrents", s.auth.protect(s.catalogTorrents))
	mux.HandleFunc("GET /api/catalog/{id}", s.auth.protect(s.catalogTitle))
	mux.HandleFunc("GET /api/catalog/{id}/releases", s.auth.protect(s.catalogReleases))
	mux.HandleFunc("POST /api/catalog/{id}/availability", s.auth.protect(s.catalogAvailability))
	mux.HandleFunc("POST /api/catalog/{id}/download", s.auth.protect(s.catalogDownload))
	mux.HandleFunc("GET /api/aiosource", s.auth.protect(s.aioStatus))
	mux.HandleFunc("GET /api/aiosource/controls", s.auth.protect(s.aioStatus))
	mux.HandleFunc("GET /api/aiosource/identification", s.auth.protect(s.identificationSummary))
	mux.HandleFunc("GET /api/aiosource/identification/coverage", s.auth.protect(s.identificationCoverage))
	mux.HandleFunc("GET /api/aiosource/information", s.auth.protect(s.aioStatus))
	mux.HandleFunc("GET /api/aiosource/information/schedule", s.auth.protect(s.aioStatus))
	mux.HandleFunc("GET /api/aiosource/information/videos", s.auth.protect(s.videoCounts))
	mux.HandleFunc("GET /api/aiosource/information/games", s.auth.protect(s.gameInformation))
	mux.HandleFunc("GET /api/aiosource/information/software", s.auth.protect(s.softwareInformation))
	mux.HandleFunc("GET /api/aiosource/information/music", s.auth.protect(s.musicInformation))
	mux.HandleFunc("GET /api/aiosource/information/books", s.auth.protect(s.bookInformation))
	mux.HandleFunc("GET /api/debrid/controls", s.auth.protect(s.debridControls))
	mux.HandleFunc("GET /api/debrid/statistics", s.auth.protect(s.cacheStatistics))
	mux.HandleFunc("GET /api/operations", s.auth.protect(s.operationHistory))
	mux.HandleFunc("GET /api/operations/{id}", s.auth.protect(s.operationDetail))
	mux.HandleFunc("GET /api/operations/{id}/events", s.auth.protect(s.operationEvents))
	mux.HandleFunc("GET /api/aiosource/matches", s.auth.protect(s.aioMatches))
	mux.HandleFunc("GET /api/aiosource/matches/{id}", s.auth.protect(s.aioReviewDetail))
	mux.HandleFunc("PUT /api/aiosource/matches/{id}", s.auth.protect(s.aioReviewSave))
	mux.HandleFunc("GET /api/aiosource/correspondences", s.auth.protect(s.aioCorrespondences))
	mux.HandleFunc("GET /api/aiosource/correspondences/{id}", s.auth.protect(s.aioCorrespondenceDetail))
	mux.HandleFunc("DELETE /api/aiosource/correspondences/{id}/members/{occurrence}", s.auth.protect(s.aioCorrespondenceUnlink))
	mux.HandleFunc("POST /api/aiosource/correspondences/{id}/exclusions/{occurrence}/restore", s.auth.protect(s.aioCorrespondenceRestore))
	mux.HandleFunc("GET /api/aiosource/candidates", s.auth.protect(s.aioReviewCandidates))
	mux.HandleFunc("GET /api/stremio/statistics", s.auth.protect(s.stremioStatistics))
	mux.HandleFunc("GET /api/stremio/requests", s.auth.protect(s.stremioRequests))
	mux.HandleFunc("GET /api/stremio/requests/{id}", s.auth.protect(s.stremioRequest))
	mux.HandleFunc("PUT /api/aiosource/config", s.auth.protect(s.aioConfig))
	mux.HandleFunc("POST /api/aiosource/{action}", s.auth.protect(s.aioAction))
	s.registerStremioRoutes(mux)
}

func (s *server) registerStremioRoutes(mux *http.ServeMux) {
	manifestHandler := s.aioProtect(func(w http.ResponseWriter, r *http.Request) {
		manifest, err := s.options.AIOSource.PrivateManifest(r.Context(), r.PathValue("token"))
		if err != nil {
			respondError(w, err)
			return
		}
		if !validatePrivateConnection(w, r) {
			return
		}
		s.options.AIOSource.RecordAddonRequest("private", "manifest", "", "", time.Now(), nil)
		writeJSON(w, http.StatusOK, manifest)
	})
	configureHandler := s.aioProtect(func(w http.ResponseWriter, r *http.Request) {
		if validatePrivateConnection(w, r) {
			http.Redirect(w, r, "/connections/stremio/settings", http.StatusSeeOther)
		}
	})
	// Dispatch 3-segment /stremio/ paths here because Go's ServeMux treats
	// /stremio/errors/{video} and /stremio/{token}/manifest.json as ambiguous
	// on /stremio/errors/manifest.json. Installation tokens can never be "errors".
	mux.HandleFunc("GET /stremio/{token}/{resource}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("token") == "errors" {
			s.stremioErrorVideo(w, r, r.PathValue("resource"))
			return
		}
		switch r.PathValue("resource") {
		case "manifest.json":
			manifestHandler(w, r)
		case "configure":
			configureHandler(w, r)
		default:
			stremioNotFound(w, r)
		}
	})
	mux.HandleFunc("GET /stremio/{token}/stream/{type}/{id}", s.aioProtect(s.aioStreams))
	mux.HandleFunc("GET /stremio/{token}/play/{service}/{provider}/{source}/{type}/{id}", s.aioProtect(s.aioPlayback))
	mux.HandleFunc("OPTIONS /stremio/{rest...}", stremioOptions)
	mux.HandleFunc("/stremio/", stremioNotFound)
}

func stremioOptions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	if strings.Contains(r.URL.Path, "/play/") || strings.HasPrefix(r.URL.Path, "/stremio/errors/") {
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Range, If-Range")
	}
	w.WriteHeader(http.StatusNoContent)
}

func stremioNotFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "Addon route not found")
}

func (s *server) aioMatches(w http.ResponseWriter, r *http.Request) {
	opts, ok := listOptions(w, r)
	if !ok {
		return
	}
	if !model.ValidSelection(opts.Status, func(value string) bool {
		return value == "matched" || value == "ambiguous" || value == "unmatched" || value == "pending"
	}) {
		writeError(w, http.StatusBadRequest, "Unknown identification result")
		return
	}
	ctx, cancel, ok := withStatisticsDeadline(w, r)
	if !ok {
		return
	}
	defer cancel()
	result, err := s.options.Store.ListAIOMatchDiagnostics(ctx, opts)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
func (s *server) aioProtect(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !s.authorizeAddon(w, r) {
			return
		}
		select {
		case s.streams <- struct{}{}:
			defer func() { <-s.streams }()
		case <-r.Context().Done():
			return
		default:
			if r.Pattern == "GET /stremio/{token}/stream/{type}/{id}" {
				s.options.AIOSource.RecordRejectedStream(r.PathValue("type"), strings.TrimSuffix(r.PathValue("id"), ".json"), true)
			}
			w.Header().Set("Retry-After", "1")
			writeError(w, http.StatusTooManyRequests, "Too many active requests")
			return
		}
		s.privateConnectionRequest(w, r.WithContext(outbound.WithActor(r.Context(), model.NetworkActor{Role: model.NetworkAudienceAdmin})), next)
	}
}

func (s *server) authorizeAddon(w http.ResponseWriter, r *http.Request) bool {
	// Authentication precedes the playback limit, so it needs its own bound.
	// Invalid tokens cannot create an unbounded database-waiting queue.
	select {
	case s.streamAuth <- struct{}{}:
		defer func() { <-s.streamAuth }()
	default:
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, "Too many active requests")
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := s.options.AIOSource.ValidateToken(ctx, r.PathValue("token")); err != nil {
		if errors.Is(err, outbound.ErrAuth) {
			writeError(w, http.StatusUnauthorized, "Invalid installation token")
		} else {
			w.Header().Set("Retry-After", "1")
			writeError(w, http.StatusServiceUnavailable, "Authentication storage is unavailable")
		}
		return false
	}
	return true
}

func (s *server) identificationCoverage(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, ok := withStatisticsDeadline(w, r)
	if !ok {
		return
	}
	defer cancel()
	v, err := s.options.Store.IdentificationCoverage(ctx)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"matched": v.Matched, "matched_by_type": v.MatchedByType, "ambiguous": v.Ambiguous,
		"unmatched": v.Unmatched, "matching_pending": v.MatchingPending,
	})
}

func (s *server) identificationSummary(w http.ResponseWriter, r *http.Request) {
	c, err := s.options.Store.AIOConfig(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	v, err := s.options.Store.IdentificationSummary(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	syncing, matching, message := s.options.AIOSource.State()
	plan := aiosource.AutomationPlan(c, v, syncing, matching, time.Now())
	writeJSON(w, http.StatusOK, map[string]any{
		"correspondences_pending": v.CorrespondencesPending, "correspondence_groups": v.CorrespondenceGroups,
		"correspondence_members": v.CorrespondenceMembers, "correspondence_enriched": v.CorrespondenceEnriched,
		"matching": matching, "matching_error": message, "last_match": v.LastMatch,
		"identification": plan.Identification, "next_identification": plan.NextIdentification,
	})
}

func (s *server) videoCounts(w http.ResponseWriter, r *http.Request) {
	v, err := s.options.Store.VideoCounts(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"movies": v.VideoMovies, "series": v.VideoWorks - v.VideoMovies})
}

func (s *server) readBookStatus(ctx context.Context, c model.AIOConfig) (model.OpenLibraryStatus, error) {
	books, err := s.options.Store.OpenLibraryStatus(ctx)
	if err != nil {
		return books, err
	}
	books.Running = s.options.AIOSource.BookState()
	if c.OpenLibraryEnabled && !books.Running {
		next, err := s.options.Store.NextOpenLibraryUpdate(ctx, c.OpenLibraryMinutes)
		if err != nil {
			return books, err
		}
		books.NextUpdate = &next
	}
	return books, nil
}

func (s *server) readGameStatus(ctx context.Context, c model.AIOConfig) (model.GameStatus, error) {
	games, err := s.options.Store.GameStatus(ctx)
	if err != nil {
		return games, err
	}
	games.Running = s.options.AIOSource.GameState()
	if c.IGDBEnabled && !games.Running {
		next := aiosource.NextGameUpdate(games, c.IGDBMinutes, time.Now())
		games.NextUpdate = &next
	}
	return games, nil
}

func (s *server) readSoftwareStatus(ctx context.Context, c model.AIOConfig) (model.SoftwareStatus, error) {
	softwareStatus, err := s.options.Store.SoftwareStatus(ctx)
	if err != nil {
		return softwareStatus, err
	}
	softwareStatus.Running = s.options.AIOSource.SoftwareState()
	softwareStatus.NVDKeyConfigured = c.SoftwareNVDSecret != ""
	if c.SoftwareEnabled && !softwareStatus.Running {
		next, err := s.options.Store.NextSoftwareUpdate(ctx, c.SoftwareMinutes)
		if err != nil {
			return softwareStatus, err
		}
		softwareStatus.NextUpdate = &next
	}
	return softwareStatus, nil
}

func (s *server) readMusicStatus(ctx context.Context, c model.AIOConfig) (model.MusicStatus, error) {
	musicStatus, err := s.options.Store.MusicStatus(ctx)
	if err != nil {
		return musicStatus, err
	}
	musicStatus.Running = s.options.AIOSource.MusicState()
	musicStatus.LiveEnabled = c.MusicBrainzSecret != ""
	if c.MusicBrainzEnabled && !musicStatus.Running {
		next, err := s.options.Store.NextMusicUpdate(ctx, c.MusicBrainzMinutes, musicStatus.LiveEnabled)
		if err != nil {
			return musicStatus, err
		}
		musicStatus.NextUpdate = &next
	}
	return musicStatus, nil
}

func (s *server) gameInformation(w http.ResponseWriter, r *http.Request) {
	c, err := s.options.Store.AIOConfig(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	games, err := s.readGameStatus(r.Context(), c)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"games": games, "igdb_enabled": c.IGDBEnabled, "maintenance": s.options.AIOSource.ResetState()})
}

func (s *server) softwareInformation(w http.ResponseWriter, r *http.Request) {
	c, err := s.options.Store.AIOConfig(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	softwareStatus, err := s.readSoftwareStatus(r.Context(), c)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"software": softwareStatus, "software_enabled": c.SoftwareEnabled, "maintenance": s.options.AIOSource.ResetState()})
}

func (s *server) musicInformation(w http.ResponseWriter, r *http.Request) {
	c, err := s.options.Store.AIOConfig(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	musicStatus, err := s.readMusicStatus(r.Context(), c)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"music": musicStatus, "musicbrainz_enabled": c.MusicBrainzEnabled, "maintenance": s.options.AIOSource.ResetState()})
}

func (s *server) bookInformation(w http.ResponseWriter, r *http.Request) {
	c, err := s.options.Store.AIOConfig(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	books, err := s.readBookStatus(r.Context(), c)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"books": books, "openlibrary_enabled": c.OpenLibraryEnabled, "maintenance": s.options.AIOSource.ResetState()})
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
	writeJSON(w, http.StatusOK, map[string]any{
		"config":      c,
		"cleanup":     map[string]any{"pending": pending, "failed": failed},
		"syncing":     syncing,
		"matching":    matching,
		"maintenance": s.options.AIOSource.ResetState(),
	})
}

func (s *server) aioStatus(w http.ResponseWriter, r *http.Request) {
	c, err := s.options.Store.AIOConfig(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	controls := r.URL.Path == "/api/aiosource/controls"
	information := r.URL.Path == "/api/aiosource/information"
	schedule := r.URL.Path == "/api/aiosource/information/schedule"
	reqCtx := r.Context()
	var state model.AIOStatus
	if controls {
		state, err = s.options.Store.AIOControlStatus(reqCtx)
	} else if schedule {
		state, err = s.options.Store.VideoSchedule(reqCtx)
	} else if information {
		state, err = s.options.Store.AIOInformationStatus(reqCtx)
	} else {
		var cancel context.CancelFunc
		var ok bool
		reqCtx, cancel, ok = withStatisticsDeadline(w, r)
		if !ok {
			return
		}
		defer cancel()
		state, err = s.options.Store.AIOStatus(reqCtx)
	}
	if err != nil {
		respondError(w, err)
		return
	}
	syncing, matching, message := s.options.AIOSource.State()
	matchingError := message
	if state.SyncError != "" {
		message = strings.TrimSpace(state.SyncError + " " + message)
	}
	recovery := aiosource.MetadataRecoveryRequired(state, time.Now())
	automation := aiosource.AutomationPlan(c, state, syncing, matching, time.Now())
	var projection any = state
	var automationProjection any = automation
	if controls {
		projection = map[string]any{"has_information": state.Works > 0, "cleanup_pending": state.CleanupPending, "cleanup_failed": state.CleanupFailed, "last_sync": state.LastSync, "last_match": state.LastMatch, "sync_error": state.SyncError}
	} else if information || schedule {
		checkpoints := map[string]any{
			"pending": state.Pending, "last_sync": state.LastSync, "sync_error": state.SyncError,
			"inventory_date": state.InventoryDate, "applied_through": state.AppliedThrough, "recovery_started_at": state.RecoveryStartedAt,
		}
		if schedule {
			writeJSON(w, http.StatusOK, map[string]any{
				"status": checkpoints, "auto_sync": c.AutoSync, "syncing": syncing, "next_update": automation.NextUpdate,
				"maintenance": s.options.AIOSource.ResetState(), "recovery_required": recovery,
			})
			return
		}
		checkpoints["video_works"], checkpoints["movies"], checkpoints["series"] = state.VideoWorks, state.VideoMovies, state.VideoWorks-state.VideoMovies
		projection = checkpoints
		// No substitute identification counters or automation flags: these have
		// deliberately not been calculated by the information-only read.
		automationProjection = map[string]any{"updates": automation.Updates, "next_update": automation.NextUpdate}
	}
	books, err := s.readBookStatus(reqCtx, c)
	if err != nil {
		respondError(w, err)
		return
	}
	games, err := s.readGameStatus(reqCtx, c)
	if err != nil {
		respondError(w, err)
		return
	}
	softwareStatus, err := s.readSoftwareStatus(reqCtx, c)
	if err != nil {
		respondError(w, err)
		return
	}
	musicStatus, err := s.readMusicStatus(reqCtx, c)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"software": softwareStatus, "music": musicStatus, "games": games, "books": books, "config": c, "status": projection, "automation": automationProjection, "syncing": syncing, "matching": matching, "maintenance": s.options.AIOSource.ResetState(), "error": message, "matching_error": matchingError, "recovery_required": recovery})
}
func (s *server) aioConfig(w http.ResponseWriter, r *http.Request) {
	defaults := store.DefaultAIOConfig()
	c := model.AIOConfig{
		AutoCache:                defaults.AutoCache,
		IGDBMinutes:              defaults.IGDBMinutes,
		IGDBRequestsPerSecond:    defaults.IGDBRequestsPerSecond,
		IGDBReconcileDays:        defaults.IGDBReconcileDays,
		SoftwareMinutes:          defaults.SoftwareMinutes,
		SoftwareIncludeNVD:       defaults.SoftwareIncludeNVD,
		SoftwareExcludePlugins:   defaults.SoftwareExcludePlugins,
		SoftwareIncludeOS:        defaults.SoftwareIncludeOS,
		SoftwareIncludeIcons:     defaults.SoftwareIncludeIcons,
		SoftwarePlatforms:        defaults.SoftwarePlatforms,
		OpenLibraryMinutes:       defaults.OpenLibraryMinutes,
		OpenLibraryRelevantOnly:  defaults.OpenLibraryRelevantOnly,
		OpenLibraryLanguages:     defaults.OpenLibraryLanguages,
		MusicBrainzMinutes:       defaults.MusicBrainzMinutes,
		MusicBrainzOfficialOnly:  defaults.MusicBrainzOfficialOnly,
		MusicBrainzExcludeSpoken: defaults.MusicBrainzExcludeSpoken,
		MusicBrainzIncludeCovers: defaults.MusicBrainzIncludeCovers,
		MusicBrainzTypes:         defaults.MusicBrainzTypes,
		MusicBrainzLanguages:     defaults.MusicBrainzLanguages,
		TMDBRequestsPerSecond:    defaults.TMDBRequestsPerSecond,
		MatchSeconds:             defaults.MatchSeconds,
	}
	input := struct {
		*model.AIOConfig
		AutoSeeders *bool `json:"auto_seeders"`
	}{AIOConfig: &c}
	if !decodeJSON(w, r, &input) {
		return
	}
	// Older configuration forms must not re-enable disabled tracker checks.
	if input.AutoSeeders == nil {
		current, err := s.options.Store.AIOConfig(r.Context())
		if err != nil {
			respondError(w, err)
			return
		}
		c.AutoSeeders = current.AutoSeeders
	} else {
		c.AutoSeeders = *input.AutoSeeders
	}
	if err := s.options.AIOSource.SaveConfig(r.Context(), c); err != nil {
		respondError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) aioAction(w http.ResponseWriter, r *http.Request) {
	var err error
	switch r.PathValue("action") {
	case "sync-software":
		err = s.options.AIOSource.StartSoftware(r.Context(), "manual")
	case "stop-software":
		s.options.AIOSource.StopSoftware()
	case "reset-software":
		err = s.options.AIOSource.StartReset("software")
	case "sync-music":
		err = s.options.AIOSource.StartMusic(r.Context(), "manual")
	case "stop-music":
		s.options.AIOSource.StopMusic()
	case "reset-music":
		err = s.options.AIOSource.StartReset("music")
	case "sync-games":
		err = s.options.AIOSource.StartGames(r.Context(), "manual")
	case "stop-games":
		s.options.AIOSource.StopGames()
	case "reset-games":
		err = s.options.AIOSource.StartReset("games")
	case "sync-books":
		err = s.options.AIOSource.StartBooks("manual")
	case "stop-books":
		s.options.AIOSource.StopBooks()
	case "sync":
		err = s.options.AIOSource.StartSync(r.Context())
	case "match":
		err = s.options.AIOSource.StartMatch()
	case "recompute-correspondences":
		err = s.options.AIOSource.StartCorrespondenceRecompute(r.Context())
	case "stop":
		s.options.AIOSource.Stop(true, true)
	case "stop-sync":
		s.options.AIOSource.Stop(true, false)
	case "stop-matching":
		s.options.AIOSource.Stop(false, true)
	case "reset-books":
		err = s.options.AIOSource.StartReset("books")
	case "reset-videos":
		err = s.options.AIOSource.StartReset("videos")
	case "reset-metadata":
		err = s.options.AIOSource.StartReset("metadata")
	case "reset-mapping":
		err = s.options.AIOSource.StartReset("mapping")
	case "reset-cache":
		err = s.options.AIOSource.StartReset("cache")
	case "retry-cleanup":
		c, e := s.options.Store.AIOConfig(r.Context())
		if e != nil {
			err = e
			break
		}
		if c.AllDebridSecret == "" {
			err = model.ErrInvalid
			break
		}
		key, e := s.options.Vault.Resolve(r.Context(), c.AllDebridSecret)
		if e != nil {
			err = e
			break
		}
		err = s.options.AIOSource.RecoverCleanup(r.Context(), key, true)
	default:
		writeError(w, http.StatusNotFound, "AIOSources action not found")
		return
	}
	if err != nil {
		respondError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) aioOrigin(r *http.Request) string {
	if s.options.PublicURL != "" {
		return s.options.PublicURL
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	u := url.URL{Scheme: scheme, Host: r.Host}
	return u.String()
}
func parseStremioStreamResourceID(r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !strings.HasSuffix(id, ".json") || len(id) > 160 {
		return "", false
	}
	return strings.TrimSuffix(id, ".json"), true
}

func (s *server) aioStreams(w http.ResponseWriter, r *http.Request) {
	resourceID, ok := parseStremioStreamResourceID(r)
	if !ok {
		s.options.AIOSource.RecordRejectedStream(r.PathValue("type"), "", false)
		writeError(w, http.StatusBadRequest, "Invalid stream resource")
		return
	}
	streams, err := s.options.AIOSource.Streams(r.Context(), s.aioOrigin(r), r.PathValue("token"), r.PathValue("type"), resourceID)
	if err != nil {
		respondError(w, err)
		return
	}
	if !validatePrivateConnection(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"streams": streams})
}
func (s *server) aioPlayback(w http.ResponseWriter, r *http.Request) {
	preferences, err := s.options.AIOSource.PrivatePreferences(r.Context(), r.PathValue("token"))
	if err != nil {
		respondError(w, err)
		return
	}
	link, err := s.options.AIOSource.TracePlayback(r.Context(), "private", r.PathValue("service"), r.PathValue("type"), r.PathValue("id"), func(ctx context.Context) (string, error) {
		return s.options.AIOSource.PlaybackWithPreferences(ctx, r.PathValue("service"), r.PathValue("provider"), r.PathValue("source"), r.PathValue("type"), r.PathValue("id"), preferences)
	})
	if err != nil {
		if serveStremioPlaybackError(w, r, err, preferences.HideErrors) {
			return
		}
		if errors.Is(err, debrid.ErrPending) {
			w.Header().Set("Retry-After", "10")
			writeError(w, http.StatusTooEarly, "Torrent is not ready yet. Try again shortly.")
			return
		}
		respondError(w, err)
		return
	}
	if !validatePrivateConnection(w, r) {
		return
	}
	s.deliverStremioPlayback(w, r, link, nil)
}
