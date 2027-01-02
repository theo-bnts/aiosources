package aiosources

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestMaintenanceJoinsEveryCatalogJobBeforeResuming(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	s := newService()
	s.ctx = ctx
	defer s.wg.Wait()
	defer cancel()
	finish := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(finish) })
	defer unblock()
	stopped := make(chan jobKind, jobCount)
	for kind := range jobCount {
		run := func(work context.Context) error {
			<-work.Done()
			stopped <- kind
			<-finish
			return work.Err()
		}
		if err := s.startJob(kind, run); err != nil {
			t.Fatal(err)
		}
		if err := s.startJob(kind, run); !errors.Is(err, model.ErrBusy) {
			t.Fatalf("job %d admitted twice: %v", kind, err)
		}
	}
	if !s.DatabaseMaintenanceBusy() {
		t.Fatal("did not detect active jobs")
	}
	joined := make(chan error, 1)
	go func() {
		resume, err := s.PauseForDatabaseMaintenance(ctx)
		if err == nil {
			resume(ctx, false)
		}
		joined <- err
	}()
	seen := map[jobKind]bool{}
	for range jobCount {
		select {
		case kind := <-stopped:
			if seen[kind] || !s.jobRunning(kind) {
				t.Fatalf("lost job %d while its checkpoint was pending", kind)
			}
			seen[kind] = true
		case <-ctx.Done():
			t.Fatal("not every job was cancelled")
		}
	}
	select {
	case <-joined:
		t.Fatal("admitted maintenance before checkpoints completed")
	default:
	}
	unblock()
	if err := <-joined; err != nil {
		t.Fatal(err)
	}
	if s.DatabaseMaintenanceBusy() {
		t.Fatal("resumed service still busy")
	}
}

func TestInactiveServiceRejectsMaintenance(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cancelled := newService()
	cancelled.ctx = ctx
	for _, s := range []*Service{newService(), cancelled} {
		if err := s.StartReset("cache"); !errors.Is(err, model.ErrBusy) {
			t.Fatalf("reset admitted on inactive service: %v", err)
		}
		if _, err := s.PauseForDatabaseMaintenance(t.Context()); !errors.Is(err, model.ErrBusy) {
			t.Fatalf("maintenance admitted on inactive service: %v", err)
		}
	}
}

func TestInactiveServiceRejectsCacheAndPlayback(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	closed := newService()
	closed.ctx, closed.closed = t.Context(), true
	cancelled := newService()
	cancelled.ctx = ctx
	for _, s := range []*Service{newService(), cancelled, closed} {
		if _, err := s.Debrid.cacheFlightTriggered("torbox", "key", "resource", nil, model.AIOConfig{}, "playback", false); !errors.Is(err, model.ErrConflict) {
			t.Fatalf("cache admitted on inactive service: %v", err)
		}
		s.Debrid.launchBackgroundChecks(t.Context(), "torbox", "key", "resource", []string{"hash"}, model.AIOConfig{CacheMinutes: 5}, false, "playback")
		s.Debrid.enqueueCleanup(t.Context(), "key", "hash")
		if len(s.Debrid.flights) != 0 || len(s.Debrid.refreshActive) != 0 {
			t.Fatal("inactive service started a refresh")
		}
		if _, err := s.Player.PlaybackWithPreferences(t.Context(), "torbox", "provider", "record", "movie", "tt1234567", model.StreamPreferences{Mode: "all"}); !errors.Is(err, model.ErrConflict) {
			t.Fatalf("playback admitted on inactive service: %v", err)
		}
	}
}

// An index build outlasts the time a restore waits for background work. It
// must stop at once, and an abandoned pause must let the next build start.
func TestDatabaseMaintenanceStopsIndexBuild(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s := newService()
	s.ctx = ctx
	building := make(chan struct{})
	stopped := make(chan error, 1)
	go func() {
		_, err := s.indexTick(func(ctx context.Context) (bool, error) {
			close(building)
			<-ctx.Done()
			return false, ctx.Err()
		})
		stopped <- err
	}()
	<-building
	resume, err := s.PauseForDatabaseMaintenance(ctx)
	if err != nil {
		t.Fatalf("maintenance waited for an index build: %v", err)
	}
	if err = <-stopped; !errors.Is(err, context.Canceled) {
		t.Fatalf("index build: %v", err)
	}
	build := func(context.Context) (bool, error) { return true, nil }
	if changed, _ := s.indexTick(build); changed {
		t.Fatal("an index build started during maintenance")
	}
	resume(ctx, false)
	if changed, err := s.indexTick(build); err != nil || !changed {
		t.Fatalf("index build after maintenance: changed=%v err=%v", changed, err)
	}
}

// A restore replaces the rows that tell which temporary items to remove.
func TestDatabaseMaintenanceWaitsForDebridChecksAndTheirCleanup(t *testing.T) {
	ctx, s, _ := testService(t)
	account := newAllDebridAccount()
	account.uploadDelay = 200 * time.Millisecond
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) { account.serve(w, r) })
	const key = "synthetic-key"
	check := func(hash string) error {
		_, err := s.Debrid.adCheck(ctx, key, strings.Repeat(hash, 40))
		return err
	}
	checked := make(chan error, 1)
	go func() { checked <- check("a") }()
	<-account.received
	resume, err := s.PauseForDatabaseMaintenance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := s.DB.Availability.AIOCleanup(ctx, fingerprint(key))
	if err != nil || len(jobs) != 0 || account.left() != 0 {
		t.Fatalf("maintenance began before the cleanup: jobs=%v left=%d err=%v", jobs, account.left(), err)
	}
	if err := <-checked; err != nil {
		t.Fatalf("maintenance interrupted a check: %v", err)
	}
	if err := check("b"); !errors.Is(err, context.Canceled) || account.uploads.Load() != 1 {
		t.Fatalf("a check started during maintenance: %v", err)
	}
	resume(ctx, false)
	if err := check("b"); err != nil {
		t.Fatalf("check after maintenance: %v", err)
	}
}
