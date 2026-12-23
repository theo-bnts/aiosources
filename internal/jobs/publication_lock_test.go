package jobs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/connectors"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/providers"
)

// Publishing a large Full keeps the queue of its source for minutes. Another
// request for that source must not hold the definitions every page reads.
func TestLongPublicationDoesNotBlockOtherSources(t *testing.T) {
	ctx, dsn, db := schedulerDatabase(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"items":[{"id":"1","title":"Record 1"}],"total":1}`)
	}))
	t.Cleanup(server.Close)
	registry, err := providers.New(t.TempDir(), connectors.Validate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	for _, id := range []string{"publishing", "waiting"} {
		saveScheduledProvider(t, registry, schedulerProvider(id, server.URL), "")
	}
	manager := New(db, registry, nil, 1)
	start := time.Now()
	if _, err := manager.scheduleDue(ctx, start); err != nil {
		t.Fatal(err)
	}
	cancelled, err := manager.Enqueue(ctx, model.StartRun{ProviderID: "publishing", Mode: model.ModeFull})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Runs.RequestCancel(ctx, cancelled.ID); err != nil {
		t.Fatal(err)
	}
	queued, err := manager.Enqueue(ctx, model.StartRun{ProviderID: "publishing", Mode: model.ModeFull})
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.ClaimNext(ctx)
	if err != nil || run == nil || run.ID != queued.ID {
		t.Fatalf("claim collection: %+v %v", run, err)
	}
	if status, message, _ := manager.collect(ctx, *run); status != model.StatusSucceeded {
		t.Fatal(message)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	const held = 776655443401
	if _, err := conn.Exec(ctx, fmt.Sprintf(`SELECT pg_advisory_lock(%[1]d);
CREATE FUNCTION aiosources.test_slow_publication() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN PERFORM pg_advisory_xact_lock(%[1]d); RETURN NEW; END $$;
CREATE TRIGGER test_slow_publication BEFORE INSERT ON aiosources.torrents FOR EACH ROW EXECUTE FUNCTION aiosources.test_slow_publication()`, held)); err != nil {
		t.Fatal(err)
	}
	published := make(chan error, 1)
	go func() {
		_, err := db.FinishRun(ctx, run.ID, model.StatusSucceeded, "", "")
		published <- err
	}()
	for waiting := false; !waiting; time.Sleep(5 * time.Millisecond) {
		if err := conn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_locks WHERE locktype='advisory' AND NOT granted AND database=(SELECT oid FROM pg_database WHERE datname=current_database()))`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}

	due := start.Add(time.Minute)
	next, err := manager.scheduleDue(ctx, due)
	if err != nil || !next.After(due) {
		t.Fatalf("busy source stopped the scheduler or kept it spinning: %v %v", next, err)
	}
	latest, err := db.Runs.LatestRuns(ctx, []string{"publishing", "waiting"})
	if err != nil || latest["waiting"].Status != model.StatusQueued || latest["publishing"].ID != run.ID {
		t.Fatalf("publication blocked another source: %+v %v", latest, err)
	}
	if _, err := manager.Enqueue(ctx, model.StartRun{ProviderID: "publishing", Mode: model.ModeFull}); !errors.Is(err, model.ErrBusy) {
		t.Fatalf("second import was not reported as busy: %v", err)
	}
	if _, err := manager.Resume(ctx, cancelled.ID); !errors.Is(err, model.ErrBusy) {
		t.Fatalf("resumed import was not reported as busy: %v", err)
	}
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, held); err != nil {
		t.Fatal(err)
	}
	if err := <-published; err != nil {
		t.Fatal(err)
	}
	if _, err := manager.scheduleDue(ctx, due.Add(busySourceRetry)); err != nil {
		t.Fatal(err)
	}
	if latest, err = db.Runs.LatestRuns(ctx, []string{"publishing"}); err != nil || latest["publishing"].Status != model.StatusQueued {
		t.Fatalf("schedule was lost after the publication: %+v %v", latest, err)
	}
}
