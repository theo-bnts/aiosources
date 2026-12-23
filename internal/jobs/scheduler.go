package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/theo-bnts/aiosources/internal/connectors"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/scheduling"
	"github.com/theo-bnts/aiosources/internal/store"
)

// The completion of the operation that keeps a source busy already wakes the
// scheduler; this delay only covers a lost notification.
const busySourceRetry = 30 * time.Second

func (m *Manager) scheduler() {
	defer m.workers.Done()
	backoff := time.Second
	lastErr := ""
	for {
		if m.ctx.Err() != nil {
			return
		}
		var next time.Time
		if release, ok := m.beginDBWork(); ok {
			var err error
			next, err = m.rawScheduleDue(m.ctx, time.Now())
			release()
			if err != nil {
				if m.ctx.Err() != nil {
					return
				}
				detail := store.ErrorDetail(err)
				if detail != lastErr {
					slog.Warn("Could not advance scheduled collections; backing off", "error", detail)
					lastErr = detail
				}
				timer := time.NewTimer(backoff)
				select {
				case <-timer.C:
				case <-m.ctx.Done():
					timer.Stop()
					return
				}
				if backoff < 30*time.Second {
					backoff = min(backoff*2, 30*time.Second)
				}
				continue
			}
			backoff = time.Second
			lastErr = ""
		}
		var timer *time.Timer
		var due <-chan time.Time
		if !next.IsZero() {
			timer = time.NewTimer(scheduleWait(next, time.Now()))
			due = timer.C
		}
		select {
		case <-m.ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case <-m.schedule:
			if timer != nil {
				timer.Stop()
			}
		case <-due:
		}
	}
}

// scheduleWait bounds the sleep, because a timer neither advances while the
// machine is suspended nor follows a corrected system clock.
func scheduleWait(next, now time.Time) time.Duration {
	return min(max(next.Sub(now), 0), time.Minute)
}

// A single registry snapshot stays locked until reconciliation and due attempts
// commit. Both the API and dispatcher read exactly these persistent clocks.
func (m *Manager) withSchedules(ctx context.Context, now time.Time, fn func([]scheduling.Source, map[string]store.ScheduleClock) error) error {
	return m.registry.WithDefinitions(func(documents map[string]model.ProviderDocument) error {
		sources := scheduling.Sources(documents)
		clocks, err := m.db.Runs.ReconcileSchedules(ctx, sources, now)
		if err != nil {
			return err
		}
		return fn(sources, clocks)
	})
}

// A wake comes from a persisted change, an editable-profile notice, or the next
// deadline, checked at least every minute. No process-local retry state is needed.
func (m *Manager) scheduleDue(ctx context.Context, now time.Time) (time.Time, error) {
	next, err := m.rawScheduleDue(ctx, now)
	if err != nil {
		return time.Time{}, errors.New("scheduled collection state is unavailable")
	}
	return next, nil
}

func (m *Manager) rawScheduleDue(ctx context.Context, now time.Time) (time.Time, error) {
	var next time.Time
	err := m.withSchedules(ctx, now, func(sources []scheduling.Source, clocks map[string]store.ScheduleClock) error {
		for _, source := range sources {
			clock := clocks[source.ID]
			if !clock.Active || clock.NextRunAt == nil {
				continue
			}
			if !clock.NextRunAt.After(now) {
				preparationErr := connectors.Validate(source.Provider)
				if preparationErr == nil {
					_, preparationErr = m.secrets(ctx, source.Provider)
				}
				updated, run, err := m.db.Runs.AttemptSchedule(ctx, source, now, preparationErr)
				if errors.Is(err, model.ErrBusy) {
					retry := now.Add(busySourceRetry)
					updated.NextRunAt, err = &retry, nil
				}
				if err != nil {
					return err
				}
				clock = updated
				if run != nil {
					m.signalWork()
					m.Notify("run", run.ID)
				}
			}
			if clock.NextRunAt != nil && (next.IsZero() || clock.NextRunAt.Before(next)) {
				next = *clock.NextRunAt
			}
		}
		return nil
	})
	if err != nil {
		return time.Time{}, err
	}
	return next, nil
}

// Schedules includes invalid and manual sources and uses batched run queries.
// Reading does not dispatch a job; newly configured clocks wait their first
// interval or the next cron instant, just as they do at manager startup.
func (m *Manager) Schedules(ctx context.Context) ([]model.ScheduleSummary, error) {
	return m.schedules(ctx, false)
}

func (m *Manager) CatalogSynchronizations(ctx context.Context) ([]model.ScheduleSummary, error) {
	return m.schedules(ctx, true)
}

func (m *Manager) schedules(ctx context.Context, catalogs bool) ([]model.ScheduleSummary, error) {
	items := []model.ScheduleSummary{}
	err := m.withSchedules(ctx, time.Now(), func(sources []scheduling.Source, clocks map[string]store.ScheduleClock) error {
		filtered := make([]scheduling.Source, 0, len(sources))
		ids := make([]string, 0, len(sources))
		for _, source := range sources {
			if source.Provider.IsRemoteCatalog() != catalogs {
				continue
			}
			filtered = append(filtered, source)
			ids = append(ids, source.ID)
		}
		if len(ids) == 0 {
			return nil
		}
		latest, err := m.db.Runs.LatestRuns(ctx, ids)
		if err != nil {
			return publicStoreError(err)
		}
		runs, err := m.db.Runs.ScheduleRuns(ctx, ids)
		if err != nil {
			return publicStoreError(err)
		}
		for _, source := range filtered {
			clock := clocks[source.ID]
			state, _, message := source.RunState(runs[source.ID])
			if message == "" {
				message = clock.LastError
			}
			name := source.Provider.Name
			if name == "" {
				name = source.ID
			}
			settings, _ := scheduling.Settings(source.Provider)
			item := model.ScheduleSummary{ProviderID: source.ID, ProviderName: name,
				ProviderEnabled: source.Provider.Enabled, Valid: source.Valid, Revision: source.Revision,
				Schedule: settings, Enabled: source.Plan.Enabled, State: state,
				NextRunAt: clock.NextRunAt, NextFullAt: clock.FullDueAt, LastError: message}
			if last, ok := latest[source.ID]; ok {
				item.LastRun = &last
			}
			items = append(items, item)
		}
		return nil
	})
	if err != nil {
		return nil, errors.New("scheduled collection state is unavailable")
	}
	return items, nil
}

func (m *Manager) observeDefinitions(changes <-chan struct{}, unsubscribe func()) {
	defer m.workers.Done()
	defer stopSubscription(changes, unsubscribe)
	for {
		select {
		case <-m.ctx.Done():
			return
		case _, ok := <-changes:
			if !ok {
				if m.ctx.Err() == nil {
					m.fail(errors.New("provider definition change subscription was interrupted"))
				}
				return
			}
			m.Notify("providers", "")
		}
	}
}
