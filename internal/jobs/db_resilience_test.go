package jobs

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/connectors"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/providers"
)

func TestFinishRunAndSavePageRetryDeadlockWithoutRefetch(t *testing.T) {
	for _, stage := range []string{"finish_run", "save_page"} {
		t.Run(stage, func(t *testing.T) {
			ctx, dsn, db := schedulerDatabase(t)
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"items":[{"id":"one","title":"Synthetic release"}],"total":1}`))
			}))
			t.Cleanup(server.Close)
			registry, err := providers.New(t.TempDir(), connectors.Validate)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = registry.Close() })
			p := schedulerProvider("deadlock-retry-"+stage, server.URL)
			p.Schedule = model.Schedule{}
			saveScheduledProvider(t, registry, p, "")
			manager := New(db, registry, nil, 1)

			// Seed initial baseline with a Full run so the next run is Incremental.
			seed, err := manager.Enqueue(ctx, model.StartRun{ProviderID: p.ID, Mode: model.ModeFull})
			if err != nil {
				t.Fatal(err)
			}
			collectScheduledAttempt(t, ctx, manager, db, seed.ID, model.StatusSucceeded)
			requests.Store(0)

			// Install a one-shot 40P01 trigger using a non-transactional sequence
			// so the rollback of the first attempt still consumes the fault.
			conn, err := pgx.Connect(ctx, dsn)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conn.Close(context.Background()) })
			if stage == "finish_run" {
				// Clear collection_verified_at so RetainCollectionBaseline updates it during FinishRun.
				if _, err := conn.Exec(ctx, `UPDATE aiosources.torrents SET collection_verified_at=NULL WHERE provider_id=$1`, p.ID); err != nil {
					t.Fatal(err)
				}
			} else {
				// Ensure SavePage actually updates the existing row by changing its title.
				if _, err := conn.Exec(ctx, `UPDATE aiosources.torrents SET fields='{"title":"Older release"}' WHERE provider_id=$1 AND source_id='one'`, p.ID); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := conn.Exec(ctx, `CREATE SEQUENCE aiosources.test_deadlock_seq START 1`); err != nil {
				t.Fatal(err)
			}
			condition := "NEW.collection_verified_at IS DISTINCT FROM OLD.collection_verified_at"
			if stage == "save_page" {
				condition = "NEW.collection_verified_at IS NOT DISTINCT FROM OLD.collection_verified_at"
			}
			if _, err := conn.Exec(ctx, `
CREATE FUNCTION aiosources.inject_once_deadlock() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF `+condition+` AND nextval('aiosources.test_deadlock_seq') = 1 THEN
  RAISE EXCEPTION 'simulated deadlock' USING ERRCODE = '40P01';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER inject_once_deadlock BEFORE UPDATE ON aiosources.torrents
FOR EACH ROW EXECUTE FUNCTION aiosources.inject_once_deadlock();`); err != nil {
				t.Fatal(err)
			}

			if err := manager.Start(ctx); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = manager.Close(cleanup)
			})
			run, err := manager.Enqueue(ctx, model.StartRun{ProviderID: p.ID, Mode: model.ModeIncremental})
			if err != nil {
				t.Fatal(err)
			}
			deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			for {
				got, err := db.Runs.GetRun(deadline, run.ID)
				if err != nil {
					t.Fatal(err)
				}
				if got.Status == model.StatusSucceeded {
					break
				}
				if got.Status == model.StatusFailed || got.Status == model.StatusPaused || got.Status == model.StatusCancelled {
					t.Fatalf("expected retry to succeed, got %+v", got)
				}
				select {
				case <-manager.Done():
					t.Fatal("manager terminated on retryable deadlock")
				case <-time.After(15 * time.Millisecond):
				case <-deadline.Done():
					t.Fatalf("run did not succeed in time: %+v", got)
				}
			}
			if requests.Load() != 1 {
				t.Fatalf("expected source to be fetched exactly once, got %d", requests.Load())
			}
			var lastVal int64
			if err := conn.QueryRow(ctx, `SELECT last_value FROM aiosources.test_deadlock_seq`).Scan(&lastVal); err != nil || lastVal < 2 {
				t.Fatalf("expected injected deadlock to fire and retry, last_value=%d err=%v", lastVal, err)
			}
			select {
			case <-manager.Done():
				t.Fatal("manager closed unexpectedly after retryable deadlock")
			default:
			}
		})
	}
}

func TestFinishRunNonTransientFailureIsolatesRun(t *testing.T) {
	ctx, dsn, db := schedulerDatabase(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[{"id":"one","title":"Synthetic release"}],"total":1}`))
	}))
	t.Cleanup(server.Close)
	registry, err := providers.New(t.TempDir(), connectors.Validate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	failing := schedulerProvider("failing-source", server.URL)
	failing.Schedule = model.Schedule{}
	healthy := schedulerProvider("healthy-source", server.URL)
	healthy.Schedule = model.Schedule{}
	saveScheduledProvider(t, registry, failing, "")
	saveScheduledProvider(t, registry, healthy, "")

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	if _, err := conn.Exec(ctx, `
CREATE FUNCTION aiosources.reject_failing_finish() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.provider_id = 'failing-source' AND NEW.status = 'succeeded' THEN
  RAISE EXCEPTION 'forced check failure' USING ERRCODE = '23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER reject_failing_finish BEFORE UPDATE ON aiosources.runs
FOR EACH ROW EXECUTE FUNCTION aiosources.reject_failing_finish();`); err != nil {
		t.Fatal(err)
	}

	manager := New(db, registry, nil, 2)
	if err := manager.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = manager.Close(cleanup)
	})
	failRun, err := manager.Enqueue(ctx, model.StartRun{ProviderID: failing.ID, Mode: model.ModeFull})
	if err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		got, err := db.Runs.GetRun(deadline, failRun.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == model.StatusFailed {
			break
		}
		select {
		case <-manager.Done():
			t.Fatal("manager terminated on non-transient FinishRun error")
		case <-time.After(15 * time.Millisecond):
		case <-deadline.Done():
			t.Fatalf("failing run was not isolated as failed: %+v", got)
		}
	}

	goodRun, err := manager.Enqueue(ctx, model.StartRun{ProviderID: healthy.ID, Mode: model.ModeFull})
	if err != nil {
		t.Fatal(err)
	}
	for {
		got, err := db.Runs.GetRun(deadline, goodRun.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == model.StatusSucceeded {
			break
		}
		if got.Status == model.StatusFailed || got.Status == model.StatusCancelled {
			t.Fatalf("healthy run failed unexpectedly: %+v", got)
		}
		select {
		case <-manager.Done():
			t.Fatal("manager terminated while running healthy source")
		case <-time.After(15 * time.Millisecond):
		case <-deadline.Done():
			t.Fatalf("healthy run did not succeed: %+v", got)
		}
	}
	select {
	case <-manager.Done():
		t.Fatal("manager closed unexpectedly")
	default:
	}
}

// A database failure during collection is logged with its SQLSTATE. An outage
// resumes by itself from the checkpoint; an error that every attempt would meet
// again stops the run without asking the source for the same page.
func TestSavePageFailureIsLoggedAndResumedWhenTransient(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		failures    int
		want        model.RunStatus
		requests    int32
	}{
		// More failures than the retries of one save.
		{"outage", "40P01", 5, model.StatusSucceeded, 2},
		{"refused data", "23514", 1000, model.StatusFailed, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, dsn, db := schedulerDatabase(t)
			var logs bytes.Buffer
			var logsMu sync.Mutex
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) {
				logsMu.Lock()
				defer logsMu.Unlock()
				return logs.Write(p)
			}), nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				_, _ = w.Write([]byte(`{"items":[{"id":"one","title":"Synthetic release"}],"total":1}`))
			}))
			t.Cleanup(server.Close)
			registry, err := providers.New(t.TempDir(), connectors.Validate)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = registry.Close() })
			p := schedulerProvider("save-failure", server.URL)
			p.Schedule = model.Schedule{}
			saveScheduledProvider(t, registry, p, "")
			conn, err := pgx.Connect(ctx, dsn)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conn.Close(context.Background()) })
			if _, err := conn.Exec(ctx, fmt.Sprintf(`CREATE SEQUENCE aiosources.test_save_seq START 1;
CREATE FUNCTION aiosources.fail_page_saves() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF nextval('aiosources.test_save_seq') <= %d THEN
  RAISE EXCEPTION 'private record text' USING ERRCODE = '%s';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER fail_page_saves BEFORE INSERT ON aiosources.pages
FOR EACH ROW EXECUTE FUNCTION aiosources.fail_page_saves();`, tc.failures, tc.state)); err != nil {
				t.Fatal(err)
			}
			manager := New(db, registry, nil, 1)
			if err := manager.Start(ctx); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = manager.Close(cleanup)
			})
			run, err := manager.Enqueue(ctx, model.StartRun{ProviderID: p.ID, Mode: model.ModeFull})
			if err != nil {
				t.Fatal(err)
			}
			deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			for run.Status != tc.want {
				if run.Status == model.StatusFailed || deadline.Err() != nil {
					t.Fatalf("run ended as %s, want %s: %s", run.Status, tc.want, run.Error)
				}
				time.Sleep(15 * time.Millisecond)
				if run, err = db.Runs.GetRun(ctx, run.ID); err != nil {
					t.Fatal(err)
				}
			}
			if requests.Load() != tc.requests {
				t.Errorf("source served %d requests, want %d", requests.Load(), tc.requests)
			}
			logsMu.Lock()
			defer logsMu.Unlock()
			if text := logs.String(); !strings.Contains(text, "SQLSTATE "+tc.state) || !strings.Contains(text, "provider_id=save-failure") || !strings.Contains(text, "run_id="+run.ID) || strings.Contains(text+run.Error, "private record text") {
				t.Errorf("database failure was not logged safely: %s\n%s", run.Error, text)
			}
		})
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestObserveChangesRemainsResponsiveDuringRecoveryBackoff(t *testing.T) {
	ctx, _, db := schedulerDatabase(t)
	registry, err := providers.New(t.TempDir(), connectors.Validate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	manager := New(db, registry, nil, 1)
	managerCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	manager.ctx = managerCtx
	manager.cancel = cancel
	manager.started = true
	manager.connected = true

	// Close the underlying store so recoverInterrupted fails immediately and
	// schedules the non-blocking recovery backoff timer inside observeChanges.
	db.Close()

	changes := make(chan struct{})
	stopped := make(chan struct{})
	manager.workers.Add(1)
	go func() {
		defer close(stopped)
		manager.observeChanges(changes, func() {})
	}()

	manager.signalRecovery()
	// Give observeChanges a moment to fail recovery and arm its backoff timer.
	time.Sleep(40 * time.Millisecond)

	// Closing changes must immediately cancel active attempts without waiting
	// for the recovery backoff timer.
	attemptCtx, attemptCancel := context.WithCancelCause(managerCtx)
	defer attemptCancel(nil)
	manager.mu.Lock()
	manager.active["in-flight"] = &activeAttempt{cancel: attemptCancel}
	manager.mu.Unlock()

	close(changes)
	select {
	case <-attemptCtx.Done():
	case <-time.After(200 * time.Millisecond):
		t.Fatal("observeChanges was blocked by recovery backoff instead of handling channel close")
	}

	cancel(errShutdown)
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("observeChanges did not exit promptly after shutdown")
	}
}

func TestCancelledFinishRunRecoveryFailureDoesNotMarkFailed(t *testing.T) {
	ctx, dsn, db := schedulerDatabase(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[{"id":"one","title":"Synthetic release"}],"total":1}`))
	}))
	t.Cleanup(server.Close)
	registry, err := providers.New(t.TempDir(), connectors.Validate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	p := schedulerProvider("cancel-recover-source", server.URL)
	p.Schedule = model.Schedule{}
	saveScheduledProvider(t, registry, p, "")

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	// Hold FinishRun's publishStaged inside a test advisory lock so we can
	// deterministically cancel the attempt context while FinishRun is in flight,
	// and fail recoverInterrupted's status transition (23514) to verify
	// FailOrphanedRun is NOT invoked.
	const testGateLock int64 = 776655443322
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, testGateLock); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, testGateLock) })
	if _, err := conn.Exec(ctx, `
CREATE FUNCTION aiosources.hold_finish_publish() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM pg_advisory_xact_lock(776655443322);
 RETURN NEW;
END $$;
CREATE TRIGGER hold_finish_publish BEFORE INSERT ON aiosources.torrents
FOR EACH ROW EXECUTE FUNCTION aiosources.hold_finish_publish();

CREATE FUNCTION aiosources.reject_recovery_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.provider_id = 'cancel-recover-source' AND NEW.status IN ('cancelled', 'paused', 'queued') THEN
  RAISE EXCEPTION 'simulated non-transient recovery error' USING ERRCODE = '23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER reject_recovery_transition BEFORE UPDATE ON aiosources.runs
FOR EACH ROW EXECUTE FUNCTION aiosources.reject_recovery_transition();`); err != nil {
		t.Fatal(err)
	}

	manager := New(db, registry, nil, 1)
	if err := manager.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = manager.Close(cleanup)
	})
	run, err := manager.Enqueue(ctx, model.StartRun{ProviderID: p.ID, Mode: model.ModeFull})
	if err != nil {
		t.Fatal(err)
	}
	// Wait until FinishRun is blocked on the test advisory lock inside publishStaged.
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS(
SELECT 1 FROM pg_locks
WHERE locktype='advisory' AND NOT granted AND ((classid::bigint << 32) | (objid::bigint & 4294967295)) = $1
)`, testGateLock).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("FinishRun did not enter publishStaged gate in time")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Cancel the in-flight attempt directly (as connection/notification drop does)
	// so FinishRun rolls back with context.Canceled and enters recoveryAttempted.
	manager.mu.Lock()
	attempt := manager.active[run.ID]
	manager.mu.Unlock()
	if attempt == nil {
		t.Fatal("expected active attempt while FinishRun is blocked")
	}
	attempt.cancel(errNotifications)
	// Wait until runClaim has exited (active map drained) after recoverInterrupted failed.
	for {
		manager.mu.Lock()
		active := len(manager.active)
		manager.mu.Unlock()
		if active == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("runClaim did not release active attempt promptly")
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, testGateLock); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := conn.QueryRow(ctx, `SELECT status FROM aiosources.runs WHERE id=$1`, run.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status == string(model.StatusFailed) {
		t.Fatal("interrupted FinishRun recovery failure erroneously marked run as failed")
	}
	if status != string(model.StatusRunning) {
		t.Fatalf("expected run to remain running awaiting recovery, got %s", status)
	}
	select {
	case <-manager.Done():
		t.Fatal("manager closed unexpectedly")
	default:
	}

	// Removing the fault lets delayed recovery settle the run cleanly (never failed).
	if _, err := conn.Exec(ctx, `DROP TRIGGER reject_recovery_transition ON aiosources.runs; DROP TRIGGER hold_finish_publish ON aiosources.torrents`); err != nil {
		t.Fatal(err)
	}
	for time.Now().Before(deadline) {
		if err := conn.QueryRow(ctx, `SELECT status FROM aiosources.runs WHERE id=$1`, run.ID).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == string(model.StatusFailed) {
			t.Fatal("delayed recovery erroneously marked interrupted run as failed")
		}
		if status == string(model.StatusPaused) || status == string(model.StatusQueued) || status == string(model.StatusSucceeded) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("delayed recovery did not settle run in time, got %s", status)
}
