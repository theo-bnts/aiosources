package aiosources

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

// ResetState is deliberately separate from synchronization: resetting never
// downloads information, and a failed transaction leaves the old data intact.
type ResetState struct {
	Scope  string `json:"scope"`
	Status string `json:"status"`
	Phase  string `json:"phase,omitempty"`
	Error  string `json:"error,omitempty"`
	// FinishedAt tells an earlier reset from the one just started.
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

func (s *Service) ResetState() ResetState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reset
}

func (s *serviceRuntime) maintenanceActiveLocked() bool {
	return s.reset.Status == "running" || s.dbMaintenance
}

func (s *serviceRuntime) beginBackgroundTick() (func(), bool) {
	s.bgWork.RLock()
	s.mu.Lock()
	blocked := s.closed || s.dbMaintenance
	s.mu.Unlock()
	if blocked {
		s.bgWork.RUnlock()
		return nil, false
	}
	return s.bgWork.RUnlock, true
}

// detachLocked registers, under mu, work that outlives its caller. Shutdown and
// a maintenance pause both wait until the returned function is called.
func (s *serviceRuntime) detachLocked() func() {
	s.wg.Add(1)
	s.bgWork.RLock()
	return func() {
		s.bgWork.RUnlock()
		s.wg.Done()
	}
}

// DatabaseMaintenanceBusy reports whether metadata sync, matching or another
// maintenance operation is active and should finish before restoring a backup.
func (s *Service) DatabaseMaintenanceBusy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, job := range s.jobs {
		if job.running() {
			return true
		}
	}
	return s.maintenanceActiveLocked()
}

// PauseForDatabaseMaintenance blocks new metadata, matching, debrid cache and
// background maintenance ticks, stops any active catalog workers and waits for
// them to release PostgreSQL connections before a full schema restore runs.
func (s *Service) PauseForDatabaseMaintenance(ctx context.Context) (func(ctx context.Context, restored bool), error) {
	s.mu.Lock()
	if !s.runningLocked() || s.maintenanceActiveLocked() {
		s.mu.Unlock()
		return nil, model.ErrBusy
	}
	s.dbMaintenance = true
	waiting := s.stopJobsLocked()
	for _, f := range s.Debrid.flights {
		f.cancel()
	}
	if s.stopIndexing != nil {
		s.stopIndexing()
	}
	s.mu.Unlock()

	releaseOnError := func() {
		s.mu.Lock()
		s.dbMaintenance = false
		s.mu.Unlock()
		s.wakeAutomation()
	}
	for _, done := range waiting {
		select {
		case <-done:
		case <-ctx.Done():
			releaseOnError()
			return nil, ctx.Err()
		}
	}
	// A waiting Lock would hold back the cleanup a running check still has to start.
	for !s.bgWork.TryLock() {
		if err := outbound.Wait(ctx, 100*time.Millisecond); err != nil {
			releaseOnError()
			return nil, err
		}
	}
	s.bgWork.Unlock()

	var once sync.Once
	return func(resumeCtx context.Context, restored bool) {
		once.Do(func() {
			if restored {
				s.Games.gameTokenMu.Lock()
				s.Games.gameToken = igdbToken{}
				s.Games.gameTokenMu.Unlock()
				_ = s.DB.Operations.RecoverOperations(resumeCtx)
			}
			s.mu.Lock()
			s.dbMaintenance = false
			s.mu.Unlock()
			s.wakeAutomation()
		})
	}, nil
}

func (s *Service) reserveReset(scope string) ([]<-chan struct{}, error) {
	switch scope {
	case "books", "videos", "games", "software", "music", "mapping", "cache":
	default:
		return nil, model.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.runningLocked() || s.maintenanceActiveLocked() {
		return nil, model.ErrBusy
	}
	// Reserve maintenance before cancelling workers so automation cannot take
	// their place. Join their complete lifetimes, including final checkpoints
	// and advisory-lock release, before removing information they could write.
	s.reset = ResetState{Scope: scope, Status: "running", Phase: "resetting"}
	var waiting []<-chan struct{}
	if scope != "cache" {
		waiting = s.stopJobsLocked()
	}
	if len(waiting) > 0 {
		s.reset.Phase = "stopping"
	}
	s.wg.Add(1)
	return waiting, nil
}

// StartReset acknowledges admission immediately. The transaction belongs to
// the service lifetime, not to a browser/proxy request that may time out.
func (s *Service) StartReset(scope string) error {
	waiting, err := s.reserveReset(scope)
	if err != nil {
		return err
	}
	go func() { s.finishReset(scope, s.runReset(s.ctx, scope, waiting)) }()
	return nil
}

func (s *Service) runReset(ctx context.Context, scope string, waiting []<-chan struct{}) error {
	for _, done := range waiting {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	s.reset.Phase = "resetting"
	s.mu.Unlock()
	var releases []func()
	defer func() {
		for _, release := range releases {
			release()
		}
	}()
	if scope != "cache" {
		names := []string{"matcher"}
		if scope == "books" {
			names = append(names, "openlibrary")
		}
		if scope == "games" {
			names = append(names, "igdb")
		}
		if scope == "software" {
			names = append(names, "software")
		}
		if scope == "music" {
			names = append(names, "musicbrainz")
		}
		if scope == "videos" {
			names = append(names, "metadata", "openlibrary")
		}
		for _, name := range names {
			release, locked, err := s.DB.AIOLock(ctx, name)
			if err != nil {
				return err
			}
			if !locked {
				return model.ErrBusy
			}
			releases = append(releases, release)
		}
	}
	switch scope {
	case "mapping":
		return s.DB.ResetAIOMapping(ctx)
	case "games":
		return s.DB.ResetGameInformation(ctx)
	case "software":
		return s.DB.ResetSoftwareInformation(ctx)
	case "music":
		return s.DB.ResetMusicInformation(ctx)
	case "books":
		return s.DB.ResetBookInformation(ctx)
	case "videos":
		return s.DB.ResetVideoInformation(ctx)
	case "cache":
		s.mu.Lock()
		for _, f := range s.Debrid.flights {
			f.cancel()
		}
		clear(s.Debrid.refreshActive)
		clear(s.Debrid.refreshCooldown)
		s.mu.Unlock()
		s.Trackers.clearVisitorSeeders()
		return s.DB.Availability.ResetAIOCache(ctx)
	}
	return model.ErrInvalid
}

func (s *Service) finishReset(scope string, err error) {
	defer s.wg.Done()
	state := ResetState{Scope: scope, Status: "succeeded"}
	level, outcome := "info", "completed"
	if err != nil {
		state.Status = "failed"
		state.Error = "The reset could not be completed. Check the logs and retry when related operations have stopped."
		level, outcome = "error", "failed"
		if errors.Is(err, context.Canceled) || s.ctx.Err() != nil {
			state.Error = "The reset was interrupted. Check the catalog before trying again."
			level, outcome = "warn", "interrupted"
		}
	}
	final, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 5*time.Second)
	defer cancel()
	if logErr := s.DB.Activity.RecordActivity(final, level, "maintenance."+scope+"_"+outcome, "", "", nil); logErr != nil {
		slog.Error("Could not save maintenance activity", "scope", scope)
	}
	now := time.Now()
	state.FinishedAt = &now
	s.mu.Lock()
	s.reset = state
	s.mu.Unlock()
}
