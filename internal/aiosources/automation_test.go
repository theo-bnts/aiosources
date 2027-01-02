package aiosources

import (
	"compress/gzip"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/storetest"
)

func TestAutomationPlanUsesDurableProgressAndSavedChoices(t *testing.T) {
	now := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	recent, expired, retry, gap := now.Add(-10*time.Minute), now.Add(-15*time.Minute), now.Add(time.Minute), now.Add(-15*24*time.Hour)
	c := storetest.DefaultAIOConfig()
	c.TMDBSecret = "tmdb"
	for _, test := range []struct {
		name                    string
		config                  func(*model.AIOConfig)
		status                  model.AIOStatus
		syncing, matching       bool
		updates, identification string
		next                    *time.Time
	}{
		{name: "initial download", updates: "due", identification: "waiting_information", next: &now},
		{name: "recent completion survives restart", status: model.AIOStatus{LastSync: &recent, Works: 1}, updates: "scheduled", identification: "up_to_date", next: ptrTime(recent.Add(15 * time.Minute))},
		{name: "new season details run without waiting for the next interval", status: model.AIOStatus{LastSync: &recent, Works: 1, MetadataDue: true}, updates: "due", identification: "up_to_date", next: &now},
		{name: "new details respect outage cooldown", status: model.AIOStatus{LastSync: &recent, MetadataDue: true, SyncRetryAt: &retry}, updates: "retry", identification: "waiting_information", next: &retry},
		{name: "interval due at exact boundary", status: model.AIOStatus{LastSync: &expired, Works: 1, MatchingPending: 1}, updates: "due", identification: "pending", next: &now},
		{name: "shorter interval applies immediately", config: func(c *model.AIOConfig) { c.SyncMinutes = 5 }, status: model.AIOStatus{LastSync: &recent}, updates: "due", identification: "waiting_information", next: ptrTime(recent.Add(5 * time.Minute))},
		{name: "retry precedes normal cadence", status: model.AIOStatus{LastSync: &recent, SyncRetryAt: &retry}, updates: "retry", identification: "waiting_information", next: &retry},
		{name: "initial failure waits", status: model.AIOStatus{SyncRetryAt: &retry}, updates: "retry", identification: "waiting_information", next: &retry},
		{name: "provider cooldown survives a shorter retry clock", status: model.AIOStatus{SyncRetryAt: &expired, ProviderRetryAt: &retry}, updates: "retry", identification: "waiting_information", next: &retry},
		{name: "expired retry resumes", status: model.AIOStatus{SyncRetryAt: &expired}, updates: "due", identification: "waiting_information", next: &expired},
		{name: "missing token", config: func(c *model.AIOConfig) { c.TMDBSecret = "" }, updates: "missing_token", identification: "waiting_information"},
		{name: "saved manual settings", config: func(c *model.AIOConfig) { c.AutoSync, c.AutoMatch = false, false }, updates: "disabled", identification: "disabled"},
		{name: "information first", status: model.AIOStatus{MatchingPending: 1}, updates: "due", identification: "waiting_information", next: &now},
		{name: "gap starts automatic recovery", status: model.AIOStatus{ChangesThrough: &gap}, updates: "due", identification: "waiting_information", next: &now},
		{name: "interrupted recovery resumes", status: model.AIOStatus{RecoveryStartedAt: &recent, LastSync: &recent}, updates: "due", identification: "waiting_information", next: &now},
		{name: "recovery respects provider cooldown", status: model.AIOStatus{RecoveryStartedAt: &recent, SyncRetryAt: &retry}, updates: "retry", identification: "waiting_information", next: &retry},
		{name: "active operations", syncing: true, matching: true, updates: "running", identification: "running"},
		{name: "manual operation remains visible", config: func(c *model.AIOConfig) { c.AutoSync, c.AutoMatch = false, false }, syncing: true, matching: true, updates: "running", identification: "running"},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := c
			if test.config != nil {
				test.config(&config)
			}
			p := AutomationPlan(config, test.status, test.syncing, test.matching, now)
			if p.Updates != test.updates || p.Identification != test.identification || (p.NextUpdate == nil) != (test.next == nil) || (p.NextUpdate != nil && !p.NextUpdate.Equal(*test.next)) {
				t.Fatalf("plan %+v, wanted %s / %s / %v", p, test.updates, test.identification, test.next)
			}
		})
	}
}

func ptrTime(v time.Time) *time.Time { return &v }

func TestIdentificationPlanUsesSavedInterval(t *testing.T) {
	now := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	last := now.Add(-20 * time.Second)
	for _, test := range []struct {
		name             string
		seconds          int
		enabled, running bool
		last             *time.Time
		decision         string
		next             *time.Time
	}{
		{"initial pending work", 30, true, false, nil, "pending", &now},
		{"saved completion survives restart", 30, true, false, &last, "scheduled", ptrTime(last.Add(30 * time.Second))},
		{"shorter interval", 5, true, false, &last, "pending", ptrTime(last.Add(5 * time.Second))},
		{"exact boundary", 20, true, false, &last, "pending", &now},
		{"longer interval", 86400, true, false, &last, "scheduled", ptrTime(last.Add(24 * time.Hour))},
		{"manual only", 30, false, false, &last, "disabled", nil},
		{"running", 30, true, true, &last, "running", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := storetest.DefaultAIOConfig()
			c.AutoMatch, c.MatchSeconds = test.enabled, test.seconds
			p := AutomationPlan(c, model.AIOStatus{Works: 1, MatchingPending: 1, LastMatch: test.last}, false, test.running, now)
			if p.Identification != test.decision || (p.NextIdentification == nil) != (test.next == nil) || p.NextIdentification != nil && !p.NextIdentification.Equal(*test.next) {
				t.Fatalf("plan %+v, wanted %+v", p, test)
			}
		})
	}
}

func TestIdentificationAdmissionAndRestartKeepPendingWork(t *testing.T) {
	ctx, s, conn := testService(t)
	seedMovie(t, ctx, s, conn, "source", "1", strings.Repeat("a", 40))
	if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('source','2','{"title":"Example.Movie.2021.720p"}')`); err != nil {
		t.Fatal(err)
	}
	// A metadata notification cannot bypass the saved interval, even when
	// another poll has already decided to launch an automatic worker.
	c, _ := s.DB.AIOConfig(ctx)
	c.AutoMatch, c.MatchSeconds = true, 86400
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.Identification.match(ctx, "automatic"); err != nil {
		t.Fatal(err)
	}
	s.queueAutomaticMatching(ctx)
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := s.DB.AIOStatus(ctx)
	if err != nil || before.Matched != 1 || before.MatchingPending != 1 || before.LastMatch == nil {
		t.Fatalf("notification skipped cadence or lost work: %+v %v", before, err)
	}
	restarted, err := newRunningService(ctx, s.DB, s.Vault, s.sources)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restarted.Close(ctx) })
	if err := restarted.Identification.match(ctx, "automatic"); err != nil {
		t.Fatal(err)
	}
	after, err := s.DB.AIOStatus(ctx)
	if err != nil || after.Matched != 1 || after.MatchingPending != 1 || !after.LastMatch.Equal(*before.LastMatch) {
		t.Fatalf("restart reset cadence: %+v %v", after, err)
	}
	// Manual actions remain immediately available during the interval.
	if err := restarted.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}
	after, err = s.DB.AIOStatus(ctx)
	if err != nil || after.Matched != 2 || after.MatchingPending != 0 || after.LastMatch.Before(*before.LastMatch) {
		t.Fatalf("manual matching did not finish pending work: %+v %v", after, err)
	}
	c, _ = s.DB.AIOConfig(ctx)
	c.AutoMatch = false
	if err := restarted.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := restarted.Reset(ctx, "mapping"); err != nil {
		t.Fatal(err)
	}
	after, err = s.DB.AIOStatus(ctx)
	if err != nil || after.LastMatch != nil {
		t.Fatal("reset retained identification cadence", err)
	}
}

func TestInformationRetryBackoffIsBounded(t *testing.T) {
	for attempt, minutes := range map[int]int{-1: 1, 0: 1, 1: 1, 2: 2, 3: 4, 4: 8, 5: 15, 30: 15} {
		if got := syncRetryDelay(attempt); got != time.Duration(minutes)*time.Minute {
			t.Fatalf("attempt %d: %v", attempt, got)
		}
	}
}

func eventually(t *testing.T, outcome string, predicate func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if predicate() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("still waiting: " + outcome)
}

func automaticTMDB(t *testing.T, s *Service, unavailable *atomic.Bool, requests *atomic.Int32) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if unavailable.Load() {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, ".json.gz"):
			g := gzip.NewWriter(w)
			if strings.Contains(r.URL.Path, "movie_ids") {
				fmt.Fprintln(g, `{"id":101}`)
			} else {
				fmt.Fprintln(g, `{"id":202}`)
			}
			_ = g.Close()
		case strings.HasSuffix(r.URL.Path, "/changes"):
			fmt.Fprint(w, `{"page":1,"total_pages":1,"results":[]}`)
		case r.URL.Path == "/movie/101":
			fmt.Fprint(w, movieDetail)
		case r.URL.Path == "/tv/202":
			fmt.Fprint(w, tvDetail)
		default:
			t.Errorf("unexpected TMDB path %s", r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	t.Cleanup(server.Close)
	s.Videos.TMDBBase, s.Videos.ExportBase, s.Videos.MetadataHTTP = server.URL, server.URL, server.Client()
}

func TestAutomaticInformationThenMatchingAndRestartCadence(t *testing.T) {
	ctx, s, conn := testService(t)
	var unavailable atomic.Bool
	var requests atomic.Int32
	automaticTMDB(t, s, &unavailable, &requests)
	if err := s.Vault.Put(ctx, "tmdb", "synthetic"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('source','1','{"title":"Example.Movie.2021.1080p"}')`); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.AutoSync, c.AutoMatch, c.TMDBSecret = true, true, "tmdb"
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the automatic operation settles", func() bool {
		status, err := s.DB.AIOStatus(ctx)
		syncing, matching, _ := s.State()
		// A published match can be visible before its worker finishes draining
		// the queue and saves the durable cadence. Wait for both jobs before
		// introducing work that is supposed to belong to the next pass.
		return err == nil && status.LastSync != nil && status.LastMatch != nil && status.Matched == 1 && !syncing && !matching
	})
	count := requests.Load()
	for range 5 {
		s.runAutomation()
	}
	if requests.Load() != count {
		t.Fatal("wake redownloaded a completed catalog")
	}
	if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('source','2','{"title":"Example.Movie.2021.720p"}')`); err != nil {
		t.Fatal(err)
	}
	s.runAutomation()
	eventually(t, "the automatic operation settles", func() bool { _, active, _ := s.State(); return !active })
	status, err := s.DB.AIOStatus(ctx)
	if err != nil || status.Matched != 1 || status.MatchingPending != 1 || status.LastMatch == nil {
		t.Fatalf("new import bypassed the identification interval: %+v %v", status, err)
	}
	// Move only the durable clock; no wall-clock wait or skipped queue item.
	if _, err := conn.Exec(ctx, `UPDATE aiosources.aio_state SET last_match=now()-INTERVAL '31 seconds'`); err != nil {
		t.Fatal(err)
	}
	s.wakeAutomation()
	eventually(t, "the automatic operation settles", func() bool { status, _ := s.DB.AIOStatus(ctx); return status.Matched == 2 })
	if requests.Load() != count {
		t.Fatal("new import unnecessarily downloaded information")
	}
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	// No custom endpoint is needed: the persisted completion must prevent any
	// TMDB call when the actual constructor restarts the automatic service.
	restarted, err := newRunningService(ctx, s.DB, s.Vault, s.sources)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = restarted.Close(cleanup)
	})
	restarted.runAutomation()
	status, err = restarted.DB.AIOStatus(ctx)
	c, _ = restarted.DB.AIOConfig(ctx)
	p := AutomationPlan(c, status, false, false, time.Now())
	if err != nil || p.Updates != "scheduled" || p.NextUpdate == nil || !p.NextUpdate.Equal(status.LastSync.Add(15*time.Minute)) {
		t.Fatalf("restart plan %+v %v", p, err)
	}
}

func TestAutomaticFailuresRetryWithoutLosingProgressOrHidingErrors(t *testing.T) {
	ctx, s, conn := testService(t)
	var unavailable atomic.Bool
	unavailable.Store(true)
	var requests atomic.Int32
	automaticTMDB(t, s, &unavailable, &requests)
	seedMovie(t, ctx, s, conn, "source", "1", strings.Repeat("a", 40))
	if err := s.Vault.Put(ctx, "tmdb", "synthetic"); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.AutoSync, c.AutoMatch, c.TMDBSecret = true, true, "tmdb"
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the automatic operation settles", func() bool {
		status, _ := s.DB.AIOStatus(ctx)
		active, _, _ := s.State()
		return status.SyncError != "" && !active
	})
	status, err := s.DB.AIOStatus(ctx)
	if err != nil || status.Matched != 1 || status.LastSync != nil || status.SyncFailures != 1 || status.SyncRetryAt == nil {
		t.Fatalf("failure lost data %+v %v", status, err)
	}
	count := requests.Load()
	for range 5 {
		s.runAutomation()
	}
	if requests.Load() != count {
		t.Fatal("retry ignored the durable backoff")
	}
	if err := s.Identification.StartMatch(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the automatic operation settles", func() bool { _, active, _ := s.State(); return !active })
	status, _ = s.DB.AIOStatus(ctx)
	if status.SyncError == "" {
		t.Fatal("successful matching hid the TMDB error")
	}
	for attempt := 2; attempt <= 3; attempt++ {
		if attempt == 3 {
			unavailable.Store(false)
		}
		if _, err := conn.Exec(ctx, `UPDATE aiosources.tmdb_state SET retry_at=now()-INTERVAL '1 second'`); err != nil {
			t.Fatal(err)
		}
		s.wakeAutomation()
		eventually(t, "the automatic operation settles", func() bool {
			status, _ := s.DB.AIOStatus(ctx)
			active, _, _ := s.State()
			return !active && (status.SyncFailures == attempt || status.LastSync != nil)
		})
	}
	status, err = s.DB.AIOStatus(ctx)
	if err != nil || status.LastSync == nil || status.SyncError != "" || status.SyncFailures != 0 || status.SyncRetryAt != nil || status.Matched != 1 {
		t.Fatalf("recovery %+v %v", status, err)
	}
}

func TestAutomaticAdmissionRechecksClockAndConfigurationUnderLock(t *testing.T) {
	ctx, s, _ := testService(t)
	var unavailable atomic.Bool
	var requests atomic.Int32
	automaticTMDB(t, s, &unavailable, &requests)
	c, _ := s.DB.AIOConfig(ctx)
	c.AutoSync, c.TMDBSecret = true, "stale-reference"
	// A poll's old snapshot is deliberately different from the current manual
	// configuration. No credential resolution or network request may follow it.
	if err := s.Videos.syncMetadata(ctx, c, true); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 0 {
		t.Fatal("automatic admission ignored the saved opt-out")
	}
	status, _ := s.DB.AIOStatus(ctx)
	if status.SyncRetryAt != nil || status.SyncFailures != 0 {
		t.Fatal("skipped admission changed the retry clock")
	}
}
