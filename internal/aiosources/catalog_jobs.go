package aiosources

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/theo-bnts/aiosources/internal/model"
)

type jobKind uint8

const (
	jobVideo jobKind = iota
	jobMatching
	jobMatchingPolicy
	jobBooks
	jobGames
	jobSoftware
	jobMusic
	jobCount
)

// A slot remains occupied through cancellation, until its final checkpoint
// and database lock release. All accesses are protected by Service.mu.
type activeJob struct {
	cancel context.CancelFunc
	done   <-chan struct{}
}

func (j activeJob) running() bool { return j.done != nil }
func (j activeJob) stop() {
	if j.cancel != nil {
		j.cancel()
	}
}

func (s *serviceRuntime) jobRunning(kind jobKind) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jobs[kind].running()
}

func (s *serviceRuntime) stopJob(kind jobKind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.jobs[kind].stop()
}

// Reserve maintenance before calling this and wait outside the mutex.
func (s *serviceRuntime) stopJobsLocked() []<-chan struct{} {
	var waiting []<-chan struct{}
	for _, job := range s.jobs {
		if job.running() {
			job.stop()
			waiting = append(waiting, job.done)
		}
	}
	return waiting
}

func (s *serviceRuntime) startJob(kind jobKind, run func(context.Context) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.runningLocked() {
		return model.ErrConflict
	}
	if s.maintenanceActiveLocked() || s.jobs[kind].running() {
		return model.ErrBusy
	}
	ctx, cancel := context.WithCancel(s.ctx)
	done := make(chan struct{})
	s.jobs[kind] = activeJob{cancel: cancel, done: done}
	s.wg.Go(func() {
		var err error
		panicked := false
		defer func() {
			if value := recover(); value != nil {
				panicked = true
				slog.Error("Catalog job panic", "job", kind, "panic_type", fmt.Sprintf("%T", value))
			}
			cancel()
			s.mu.Lock()
			s.jobs[kind] = activeJob{}
			// Only identification owns lastError. Import failures are persisted separately.
			if kind == jobMatching {
				if !panicked && err == nil {
					s.lastError = ""
				} else if panicked || (!errors.Is(err, context.Canceled) && !errors.Is(err, model.ErrBusy)) {
					s.lastError = "The operation failed. Check credentials, network and database status."
				}
			}
			close(done)
			s.mu.Unlock()
			// A failed or refused job waits for the next automation tick: waking it
			// here would try a lock held by another instance over and over.
			if !panicked && err == nil {
				s.wakeAutomation()
			}
		}()
		err = run(ctx)
	})
	return nil
}
