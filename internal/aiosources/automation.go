package aiosources

import (
	"context"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

// AutomationPlan is shared by admission and the console, so the displayed next
// update follows the same persisted checkpoints as the actual worker.
func AutomationPlan(c model.AIOConfig, status model.AIOStatus, syncing, matching bool, now time.Time) model.AIOAutomation {
	p := model.AIOAutomation{Updates: "disabled", Identification: "disabled"}
	if c.AutoSync {
		switch {
		case c.TMDBSecret == "":
			p.Updates = "missing_token"
		default:
			next := now
			if status.LastSync != nil {
				next = status.LastSync.Add(time.Duration(c.SyncMinutes) * time.Minute)
			}
			if status.MetadataDue || MetadataRecoveryRequired(status, now) {
				next = now
			}
			if status.SyncRetryAt != nil {
				next = *status.SyncRetryAt
			}
			if status.ProviderRetryAt != nil && status.ProviderRetryAt.After(next) {
				next = *status.ProviderRetryAt
			}
			p.NextUpdate = &next
			p.Updates = "scheduled"
			if !next.After(now) {
				p.Updates = "due"
			} else if status.SyncRetryAt != nil || status.ProviderRetryAt != nil && status.ProviderRetryAt.After(now) {
				p.Updates = "retry"
			}
		}
	}
	if syncing {
		p.Updates, p.NextUpdate = "running", nil
	}
	if c.AutoMatch {
		switch {
		case status.Works == 0:
			p.Identification = "waiting_information"
		case status.MatchingPending > 0 || status.CorrespondencesPending > 0:
			p.Identification = "pending"
			next := now
			if status.LastMatch != nil {
				next = status.LastMatch.Add(time.Duration(c.MatchSeconds) * time.Second)
			}
			p.NextIdentification = &next
			if next.After(now) {
				p.Identification = "scheduled"
			}
		default:
			p.Identification = "up_to_date"
		}
	}
	if matching {
		p.Identification = "running"
		p.NextIdentification = nil
	}
	return p
}

func MetadataRecoveryRequired(status model.AIOStatus, now time.Time) bool {
	return status.RecoveryStartedAt != nil || status.ChangesThrough != nil && now.Sub(*status.ChangesThrough) > 14*24*time.Hour
}

func (s *serviceRuntime) wakeAutomation() {
	select {
	case s.automationWake <- struct{}{}:
	default:
	}
}

// Keep local admission separate from provider cleanup: a slow debrid request
// must not hold up a saved information setting or newly imported torrents.
func (s *Service) automation() {
	timer := time.NewTimer(s.runAutomation())
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-timer.C:
		case <-s.automationWake:
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(s.runAutomation())
	}
}

func (s *Service) runAutomation() time.Duration {
	poll := 30 * time.Second
	release, ok := s.beginBackgroundTick()
	if !ok {
		return poll
	}
	defer release()
	c, err := s.DB.AIOConfig(s.ctx)
	if err != nil {
		return poll
	}
	status, err := s.DB.Metadata.Automation.AIOAutomationStatus(s.ctx)
	if err != nil {
		return poll
	}
	if c.AutoMatch && c.MatchSeconds > 0 {
		poll = min(poll, time.Duration(c.MatchSeconds)*time.Second)
	}
	admit := func(next *time.Time, err error, start func() error) {
		if err != nil || next == nil {
			return
		}
		if delay := time.Until(*next); delay > 0 {
			poll = min(poll, delay)
		} else {
			_ = start()
		}
	}
	if status.MatchingPolicyDue {
		_ = s.startJob(jobMatchingPolicy, s.DB.ApplyMatchingPolicy)
	}
	next, err := s.Books.nextBookUpdate(s.ctx, c, s.Books.BookState())
	admit(next, err, func() error { return s.Books.StartBooks("automatic") })
	next, err = s.Games.nextGameUpdate(s.ctx, c, s.Games.GameState(), nil)
	admit(next, err, func() error { return s.Games.StartGames(s.ctx, "automatic") })
	next, err = s.Software.nextSoftwareUpdate(s.ctx, c, s.Software.SoftwareState())
	admit(next, err, func() error { return s.Software.StartSoftware(s.ctx, "automatic") })
	next, err = s.Music.nextMusicUpdate(s.ctx, c, s.Music.MusicState())
	admit(next, err, func() error { return s.Music.StartMusic(s.ctx, "automatic") })

	syncing, matching, _ := s.State()
	now := time.Now()
	p := AutomationPlan(c, status, syncing, matching, now)
	if p.Updates == "due" {
		_ = s.startJob(jobVideo, func(ctx context.Context) error { return s.Videos.syncMetadata(ctx, c, true) })
	}
	if p.Identification == "pending" {
		_ = s.Identification.startMatch("automatic")
	}
	for _, next := range []*time.Time{p.NextUpdate, p.NextIdentification} {
		if next != nil && next.After(now) {
			poll = min(poll, next.Sub(now))
		}
	}
	return max(poll, time.Millisecond)
}

func syncRetryDelay(attempt int) time.Duration {
	return model.RetryBackoff(attempt-1, time.Minute, 15*time.Minute)
}
