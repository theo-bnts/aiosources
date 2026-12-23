package aiosources

import (
	"context"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

type identifier struct {
	*serviceRuntime
}

func (s *videoSync) StartSync(ctx context.Context) error {
	c, err := s.DB.AIOConfig(ctx)
	if err != nil {
		return err
	}
	if c.TMDBSecret == "" {
		return model.ErrInvalid
	}
	if _, err = s.key(ctx, c.TMDBSecret); err != nil {
		return err
	}
	return s.startJob(jobVideo, func(ctx context.Context) error { return s.Sync(ctx, c) })
}

func (s *identifier) StartMatch() error { return s.startMatch("manual") }

func (s *identifier) startMatch(trigger string) error {
	return s.startJob(jobMatching, func(ctx context.Context) error { return s.match(ctx, trigger) })
}

// PolicyChanged applies the saved matching thresholds in the background: the
// automation keeps trying until every automatic identification was queued.
func (s *identifier) PolicyChanged() { s.wakeAutomation() }

func (s *Service) Stop(syncJob, matchJob bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if syncJob {
		s.jobs[jobVideo].stop()
	}
	if matchJob {
		s.jobs[jobMatching].stop()
	}
}

func (s *identifier) Match(ctx context.Context) error {
	return s.match(ctx, "manual")
}

func (s *identifier) match(ctx context.Context, trigger string) (matchErr error) {
	release, locked, err := s.DB.AIOLock(ctx, "matcher")
	if err != nil {
		return err
	}
	if !locked {
		return model.ErrBusy
	}
	defer release()
	if trigger == "automatic" {
		c, err := s.DB.AIOConfig(ctx)
		if err != nil {
			return err
		}
		status, err := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
		if err != nil {
			return err
		}
		// Recheck the durable clock and current opt-in after acquiring the lock.
		// Metadata notifications and other instances use this same admission.
		if AutomationPlan(c, status, false, false, time.Now()).Identification != "pending" {
			return nil
		}
	}
	history, err := s.beginOperation(ctx, "matching", "local", trigger, "", "matcher")
	if err != nil {
		return err
	}
	defer func() { history.finish(ctx, matchErr) }()
	history.checkpoint(ctx, "identification")
	if err := s.drainMatching(ctx, history); err != nil {
		return err
	}
	return s.drainCorrespondences(ctx, history)
}
