package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/aiosource"
	"github.com/theo-bnts/aiosources/internal/model"
)

func (s *server) registerAIOStatusRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/aiosource", s.auth.protect(s.aioStatus(fullStatus)))
	mux.HandleFunc("GET /api/aiosource/controls", s.auth.protect(s.aioStatus(controlStatus)))
	mux.HandleFunc("GET /api/aiosource/identification", s.auth.protect(s.identificationSummary))
	mux.HandleFunc("GET /api/aiosource/identification/coverage", s.auth.protect(s.identificationCoverage))
	mux.HandleFunc("GET /api/aiosource/information", s.auth.protect(s.aioStatus(informationStatus)))
	mux.HandleFunc("GET /api/aiosource/information/schedule", s.auth.protect(s.aioStatus(scheduleStatus)))
	mux.HandleFunc("GET /api/aiosource/information/videos", s.auth.protect(s.videoCounts))
	mux.HandleFunc("GET /api/aiosource/information/games", s.auth.protect(s.gameInformation))
	mux.HandleFunc("GET /api/aiosource/information/software", s.auth.protect(s.softwareInformation))
	mux.HandleFunc("GET /api/aiosource/information/music", s.auth.protect(s.musicInformation))
	mux.HandleFunc("GET /api/aiosource/information/books", s.auth.protect(s.bookInformation))
}

type statusView uint8

const (
	fullStatus statusView = iota
	controlStatus
	informationStatus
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
	HasInformation bool       `json:"has_information"`
	CleanupPending int64      `json:"cleanup_pending"`
	CleanupFailed  int64      `json:"cleanup_failed"`
	LastSync       *time.Time `json:"last_sync"`
	LastMatch      *time.Time `json:"last_match"`
	SyncError      string     `json:"sync_error"`
}

type informationProjection struct {
	videoCheckpoints
	VideoWorks int64 `json:"video_works"`
	Movies     int64 `json:"movies"`
	Series     int64 `json:"series"`
}

type updatePlan struct {
	Updates    string     `json:"updates"`
	NextUpdate *time.Time `json:"next_update"`
}

type aioOverview struct {
	Software         model.SoftwareStatus    `json:"software"`
	Music            model.MusicStatus       `json:"music"`
	Games            model.GameStatus        `json:"games"`
	Books            model.OpenLibraryStatus `json:"books"`
	Config           model.AIOConfig         `json:"config"`
	Syncing          bool                    `json:"syncing"`
	Matching         bool                    `json:"matching"`
	Maintenance      aiosource.ResetState    `json:"maintenance"`
	Error            string                  `json:"error"`
	MatchingError    string                  `json:"matching_error"`
	RecoveryRequired bool                    `json:"recovery_required"`
}

// Each view reads only the counters it returns. In particular, polling a
// schedule never requests the other providers or the identification totals.
func (s *server) aioStatus(view statusView) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		db, service := s.options.Store, s.options.AIOSource
		c, err := db.AIOConfig(ctx)
		if err != nil {
			respondError(w, err)
			return
		}
		var state model.AIOStatus
		switch view {
		case controlStatus:
			state, err = db.AIOControlStatus(ctx)
		case scheduleStatus:
			state, err = db.VideoSchedule(ctx)
		case informationStatus:
			state, err = db.AIOInformationStatus(ctx)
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
		recovery := aiosource.MetadataRecoveryRequired(state, now)
		plan := aiosource.AutomationPlan(c, state, syncing, matching, now)
		checkpoints := videoCheckpoints{
			Pending: state.Pending, LastSync: state.LastSync, SyncError: state.SyncError,
			InventoryDate: state.InventoryDate, AppliedThrough: state.AppliedThrough, RecoveryStartedAt: state.RecoveryStartedAt,
		}
		if view == scheduleStatus {
			writeJSON(w, http.StatusOK, struct {
				Status           videoCheckpoints     `json:"status"`
				AutoSync         bool                 `json:"auto_sync"`
				Syncing          bool                 `json:"syncing"`
				NextUpdate       *time.Time           `json:"next_update"`
				Maintenance      aiosource.ResetState `json:"maintenance"`
				RecoveryRequired bool                 `json:"recovery_required"`
			}{checkpoints, c.AutoSync, syncing, plan.NextUpdate, service.ResetState(), recovery})
			return
		}

		overview := aioOverview{Config: c, Syncing: syncing, Matching: matching, MatchingError: matchingError, Error: matchingError, RecoveryRequired: recovery}
		if state.SyncError != "" {
			overview.Error = strings.TrimSpace(state.SyncError + " " + matchingError)
		}
		if overview.Books, err = service.BookStatus(ctx, c); err != nil {
			respondError(w, err)
			return
		}
		if overview.Games, err = service.GameStatus(ctx, c); err != nil {
			respondError(w, err)
			return
		}
		if overview.Software, err = service.SoftwareStatus(ctx, c); err != nil {
			respondError(w, err)
			return
		}
		if overview.Music, err = service.MusicStatus(ctx, c); err != nil {
			respondError(w, err)
			return
		}
		overview.Maintenance = service.ResetState()
		switch view {
		case controlStatus:
			controls := controlsProjection{HasInformation: state.Works > 0, CleanupPending: state.CleanupPending, CleanupFailed: state.CleanupFailed,
				LastSync: state.LastSync, LastMatch: state.LastMatch, SyncError: state.SyncError}
			writeJSON(w, http.StatusOK, struct {
				aioOverview
				Status     controlsProjection  `json:"status"`
				Automation model.AIOAutomation `json:"automation"`
			}{overview, controls, plan})
		case informationStatus:
			info := informationProjection{checkpoints, state.VideoWorks, state.VideoMovies, state.VideoWorks - state.VideoMovies}
			writeJSON(w, http.StatusOK, struct {
				aioOverview
				Status     informationProjection `json:"status"`
				Automation updatePlan            `json:"automation"`
			}{overview, info, updatePlan{plan.Updates, plan.NextUpdate}})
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
	syncing, matching, message := s.options.AIOSource.State()
	plan := aiosource.AutomationPlan(c, v, syncing, matching, time.Now())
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
	games, err := s.options.AIOSource.GameStatus(r.Context(), c)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Games       model.GameStatus     `json:"games"`
		Enabled     bool                 `json:"igdb_enabled"`
		Maintenance aiosource.ResetState `json:"maintenance"`
	}{games, c.IGDBEnabled, s.options.AIOSource.ResetState()})
}

func (s *server) softwareInformation(w http.ResponseWriter, r *http.Request) {
	c, err := s.options.Store.AIOConfig(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	softwareStatus, err := s.options.AIOSource.SoftwareStatus(r.Context(), c)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Software    model.SoftwareStatus `json:"software"`
		Enabled     bool                 `json:"software_enabled"`
		Maintenance aiosource.ResetState `json:"maintenance"`
	}{softwareStatus, c.SoftwareEnabled, s.options.AIOSource.ResetState()})
}

func (s *server) musicInformation(w http.ResponseWriter, r *http.Request) {
	c, err := s.options.Store.AIOConfig(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	musicStatus, err := s.options.AIOSource.MusicStatus(r.Context(), c)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Music       model.MusicStatus    `json:"music"`
		Enabled     bool                 `json:"musicbrainz_enabled"`
		Maintenance aiosource.ResetState `json:"maintenance"`
	}{musicStatus, c.MusicBrainzEnabled, s.options.AIOSource.ResetState()})
}

func (s *server) bookInformation(w http.ResponseWriter, r *http.Request) {
	c, err := s.options.Store.AIOConfig(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	books, err := s.options.AIOSource.BookStatus(r.Context(), c)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Books       model.OpenLibraryStatus `json:"books"`
		Enabled     bool                    `json:"openlibrary_enabled"`
		Maintenance aiosource.ResetState    `json:"maintenance"`
	}{books, c.OpenLibraryEnabled, s.options.AIOSource.ResetState()})
}
