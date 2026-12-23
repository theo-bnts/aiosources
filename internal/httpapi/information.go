package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/aiosources"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store"
)

func (s *server) registerAIOStatusRoutes(mux *http.ServeMux) {
	s.handleAIOSources(mux, "GET", "", s.aioStatus(fullStatus))
	s.handleAIOSources(mux, "GET", "/controls", s.aioStatus(controlStatus))
	s.handleAIOSources(mux, "GET", "/identification", s.identificationSummary)
	s.handleAIOSources(mux, "GET", "/identification/coverage", s.identificationCoverage)
	s.handleAIOSources(mux, "GET", "/information/schedule", s.aioStatus(scheduleStatus))
	s.handleAIOSources(mux, "GET", "/information/videos", s.videoCounts)
	s.handleAIOSources(mux, "GET", "/information/games", s.gameInformation)
	s.handleAIOSources(mux, "GET", "/information/software", s.softwareInformation)
	s.handleAIOSources(mux, "GET", "/information/music", s.musicInformation)
	s.handleAIOSources(mux, "GET", "/information/books", s.bookInformation)
}

type statusView uint8

const (
	fullStatus statusView = iota
	controlStatus
	scheduleStatus
)

type videoCheckpoints struct {
	Pending           int64      `json:"pending"`
	LastSync          *time.Time `json:"last_sync"`
	SyncError         string     `json:"sync_error"`
	InventoryDate     string     `json:"inventory_date"`
	AppliedThrough    *time.Time `json:"applied_through"`
	RecoveryStartedAt *time.Time `json:"recovery_started_at"`
}

type controlsProjection struct {
	HasInformation bool             `json:"has_information"`
	CleanupPending int64            `json:"cleanup_pending"`
	CleanupFailed  int64            `json:"cleanup_failed"`
	LastSync       *time.Time       `json:"last_sync"`
	LastMatch      *time.Time       `json:"last_match"`
	SyncError      string           `json:"sync_error"`
	ReleaseAlerts  map[string]int64 `json:"release_alerts"`
}

type aioOverview struct {
	Software         model.SoftwareStatus    `json:"software"`
	Music            model.MusicStatus       `json:"music"`
	Games            model.GameStatus        `json:"games"`
	Books            model.OpenLibraryStatus `json:"books"`
	Config           model.AIOConfig         `json:"config"`
	Syncing          bool                    `json:"syncing"`
	Matching         bool                    `json:"matching"`
	Maintenance      aiosources.ResetState   `json:"maintenance"`
	Error            string                  `json:"error"`
	MatchingError    string                  `json:"matching_error"`
	RecoveryRequired bool                    `json:"recovery_required"`
}

// Each view reads only the counters it returns. In particular, polling a
// schedule never requests the other providers or the identification totals.
func (s *server) aioStatus(view statusView) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		db, service := s.options.Store, s.options.AIOSources
		c, err := db.AIOConfig(ctx)
		if err != nil {
			respondError(w, err)
			return
		}
		var state model.AIOStatus
		switch view {
		case controlStatus:
			state, err = db.Metadata.Automation.AIOControlStatus(ctx)
		case scheduleStatus:
			state, err = db.VideoSchedule(ctx)
		case fullStatus:
			var cancel context.CancelFunc
			var ok bool
			ctx, cancel, ok = withStatisticsDeadline(w, r)
			if !ok {
				return
			}
			defer cancel()
			state, err = db.AIOStatus(ctx)
		}
		if err != nil {
			respondError(w, err)
			return
		}
		syncing, matching, matchingError := service.State()
		now := time.Now()
		recovery := aiosources.MetadataRecoveryRequired(state, now)
		plan := aiosources.AutomationPlan(c, state, syncing, matching, now)
		checkpoints := videoCheckpoints{
			Pending: state.Pending, LastSync: state.LastSync, SyncError: state.SyncError,
			InventoryDate: state.InventoryDate, AppliedThrough: state.AppliedThrough, RecoveryStartedAt: state.RecoveryStartedAt,
		}
		if view == scheduleStatus {
			writeJSON(w, http.StatusOK, struct {
				Status           videoCheckpoints      `json:"status"`
				AutoSync         bool                  `json:"auto_sync"`
				Syncing          bool                  `json:"syncing"`
				NextUpdate       *time.Time            `json:"next_update"`
				Maintenance      aiosources.ResetState `json:"maintenance"`
				RecoveryRequired bool                  `json:"recovery_required"`
			}{checkpoints, c.AutoSync, syncing, plan.NextUpdate, service.ResetState(), recovery})
			return
		}

		overview := aioOverview{Config: c, Syncing: syncing, Matching: matching, MatchingError: matchingError, Error: matchingError, RecoveryRequired: recovery}
		if state.SyncError != "" {
			overview.Error = strings.TrimSpace(state.SyncError + " " + matchingError)
		}
		if overview.Books, err = service.Books.BookStatus(ctx, c); err != nil {
			respondError(w, err)
			return
		}
		if overview.Games, err = service.Games.GameStatus(ctx, c); err != nil {
			respondError(w, err)
			return
		}
		if overview.Software, err = service.Software.SoftwareStatus(ctx, c); err != nil {
			respondError(w, err)
			return
		}
		if overview.Music, err = service.Music.MusicStatus(ctx, c); err != nil {
			respondError(w, err)
			return
		}
		overview.Maintenance = service.ResetState()
		switch view {
		case controlStatus:
			controls := controlsProjection{HasInformation: state.Works > 0, CleanupPending: state.CleanupPending, CleanupFailed: state.CleanupFailed,
				LastSync: state.LastSync, LastMatch: state.LastMatch, SyncError: state.SyncError}
			if controls.ReleaseAlerts, err = db.Metadata.Automation.ReleaseAlertCounts(ctx); err != nil {
				respondError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, struct {
				aioOverview
				Status     controlsProjection  `json:"status"`
				Automation model.AIOAutomation `json:"automation"`
			}{overview, controls, plan})
		case fullStatus:
			writeJSON(w, http.StatusOK, struct {
				aioOverview
				Status     model.AIOStatus     `json:"status"`
				Automation model.AIOAutomation `json:"automation"`
			}{overview, state, plan})
		}
	}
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
	writeJSON(w, http.StatusOK, struct {
		Matched       int64                  `json:"matched"`
		MatchedByType model.AIOMatchedByType `json:"matched_by_type"`
		Ambiguous     int64                  `json:"ambiguous"`
		Unmatched     int64                  `json:"unmatched"`
		Pending       int64                  `json:"matching_pending"`
	}{v.Matched, v.MatchedByType, v.Ambiguous, v.Unmatched, v.MatchingPending})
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
	syncing, matching, message := s.options.AIOSources.State()
	plan := aiosources.AutomationPlan(c, v, syncing, matching, time.Now())
	writeJSON(w, http.StatusOK, struct {
		Pending            int64      `json:"correspondences_pending"`
		Groups             int64      `json:"correspondence_groups"`
		Members            int64      `json:"correspondence_members"`
		Enriched           int64      `json:"correspondence_enriched"`
		Matching           bool       `json:"matching"`
		Error              string     `json:"matching_error"`
		LastMatch          *time.Time `json:"last_match"`
		Identification     string     `json:"identification"`
		NextIdentification *time.Time `json:"next_identification"`
	}{
		Pending: v.CorrespondencesPending, Groups: v.CorrespondenceGroups, Members: v.CorrespondenceMembers, Enriched: v.CorrespondenceEnriched,
		Matching: matching, Error: message, LastMatch: v.LastMatch,
		Identification: plan.Identification, NextIdentification: plan.NextIdentification,
	})
}

func (s *server) videoCounts(w http.ResponseWriter, r *http.Request) {
	v, err := s.options.Store.VideoCounts(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Movies int64 `json:"movies"`
		Series int64 `json:"series"`
	}{v.VideoMovies, v.VideoWorks - v.VideoMovies})
}

func (s *server) gameInformation(w http.ResponseWriter, r *http.Request) {
	c, err := s.options.Store.AIOConfig(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	games, err := s.options.AIOSources.Games.GameStatus(r.Context(), c)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Games       model.GameStatus      `json:"games"`
		Enabled     bool                  `json:"igdb_enabled"`
		Maintenance aiosources.ResetState `json:"maintenance"`
	}{games, c.IGDBEnabled, s.options.AIOSources.ResetState()})
}

func (s *server) softwareInformation(w http.ResponseWriter, r *http.Request) {
	c, err := s.options.Store.AIOConfig(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	softwareStatus, err := s.options.AIOSources.Software.SoftwareStatus(r.Context(), c)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Software    model.SoftwareStatus  `json:"software"`
		Enabled     bool                  `json:"software_enabled"`
		Maintenance aiosources.ResetState `json:"maintenance"`
	}{softwareStatus, c.SoftwareEnabled, s.options.AIOSources.ResetState()})
}

func (s *server) musicInformation(w http.ResponseWriter, r *http.Request) {
	c, err := s.options.Store.AIOConfig(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	musicStatus, err := s.options.AIOSources.Music.MusicStatus(r.Context(), c)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Music       model.MusicStatus     `json:"music"`
		Enabled     bool                  `json:"musicbrainz_enabled"`
		Maintenance aiosources.ResetState `json:"maintenance"`
	}{musicStatus, c.MusicBrainzEnabled, s.options.AIOSources.ResetState()})
}

func (s *server) bookInformation(w http.ResponseWriter, r *http.Request) {
	c, err := s.options.Store.AIOConfig(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	books, err := s.options.AIOSources.Books.BookStatus(r.Context(), c)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Books       model.OpenLibraryStatus `json:"books"`
		Enabled     bool                    `json:"openlibrary_enabled"`
		Maintenance aiosources.ResetState   `json:"maintenance"`
	}{books, c.OpenLibraryEnabled, s.options.AIOSources.ResetState()})
}

// Both paths use the same authentication and CSRF checks. Existing clients
// can finish requests after an upgrade without redirecting writes.
func (s *server) handleAIOSources(mux *http.ServeMux, method, path string, handler http.HandlerFunc) {
	protected := s.auth.protect(handler)
	for _, prefix := range []string{"/api/aiosources", "/api/aiosource"} {
		mux.HandleFunc(method+" "+prefix+path, protected)
	}
}

func (s *server) registerAIOSourcesRoutes(mux *http.ServeMux) {
	if s.options.AIOSources == nil {
		return
	}
	s.registerPublicInstanceRoutes(mux)
	s.registerAIOStatusRoutes(mux)
	s.handleAIOSources(mux, "GET", "/matches", s.aioMatches)
	s.handleAIOSources(mux, "GET", "/matches/{id}", s.aioReviewDetail)
	s.handleAIOSources(mux, "PUT", "/matches/{id}", s.aioReviewSave)
	s.handleAIOSources(mux, "GET", "/candidates", s.aioReviewCandidates)
	s.handleAIOSources(mux, "PUT", "/config", s.aioConfig)
	s.handleAIOSources(mux, "POST", "/{action}", s.aioAction)
	s.registerCatalogRoutes(mux)
	s.registerOperationRoutes(mux)
	s.registerCorrespondenceRoutes(mux)
	s.registerDebridRoutes(mux)
	s.registerStremioRoutes(mux)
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
	if err := s.options.AIOSources.SaveConfig(r.Context(), c); err != nil {
		respondError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) aioAction(w http.ResponseWriter, r *http.Request) {
	var err error
	switch r.PathValue("action") {
	case "sync-software":
		err = s.options.AIOSources.Software.StartSoftware(r.Context(), "manual")
	case "stop-software":
		s.options.AIOSources.Software.StopSoftware()
	case "reset-software":
		err = s.options.AIOSources.StartReset("software")
	case "sync-music":
		err = s.options.AIOSources.Music.StartMusic(r.Context(), "manual")
	case "stop-music":
		s.options.AIOSources.Music.StopMusic()
	case "reset-music":
		err = s.options.AIOSources.StartReset("music")
	case "sync-games":
		err = s.options.AIOSources.Games.StartGames(r.Context(), "manual")
	case "stop-games":
		s.options.AIOSources.Games.StopGames()
	case "reset-games":
		err = s.options.AIOSources.StartReset("games")
	case "sync-books":
		err = s.options.AIOSources.Books.StartBooks("manual")
	case "stop-books":
		s.options.AIOSources.Books.StopBooks()
	case "sync":
		err = s.options.AIOSources.Videos.StartSync(r.Context())
	case "match":
		err = s.options.AIOSources.Identification.StartMatch()
	case "recompute-correspondences":
		err = s.options.AIOSources.Identification.StartCorrespondenceRecompute(r.Context())
	case "stop":
		s.options.AIOSources.Stop(true, true)
	case "stop-sync":
		s.options.AIOSources.Stop(true, false)
	case "stop-matching":
		s.options.AIOSources.Stop(false, true)
	case "reset-books":
		err = s.options.AIOSources.StartReset("books")
	case "reset-videos":
		err = s.options.AIOSources.StartReset("videos")
	case "reset-mapping":
		err = s.options.AIOSources.StartReset("mapping")
	case "reset-cache":
		err = s.options.AIOSources.StartReset("cache")
	case "retry-cleanup":
		err = s.options.AIOSources.Debrid.RetryCleanup(r.Context())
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
