package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/theo-bnts/aiosources/internal/connectors"
	"github.com/theo-bnts/aiosources/internal/jobs"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/providers"
	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/testutil"
	"github.com/theo-bnts/aiosources/internal/vault"
)

func TestRemoteSummaryUsesCurrentDefinitionsAndEndpointBoundCheckpoint(t *testing.T) {
	ctx, databaseURL := testutil.NewDatabase(t)
	db, err := store.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	secrets, err := vault.New(ctx, db, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := secrets.Put(ctx, "remote-password", "synthetic-remote-password"); err != nil {
		t.Fatal(err)
	}
	registry, err := providers.New(t.TempDir(), connectors.Validate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	definition := `{
  "version": 1,
  "id": "remote-copy",
  "name": "Original remote",
  "adapter": "http_json",
  "url": "https://catalogue.example/api/catalogs/friend",
  "enabled": true,
  "auth": {
    "type": "bearer",
    "secret_ref": "remote-password"
  },
  "http": {"catalog": true},
  "schedule": {"every": "24h", "mode": "incremental"}
}`
	document, err := registry.Save("remote-copy", definition, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Save("local-source", `{"version":1,"id":"local-source","name":"Local","adapter":"http_json","url":"https://local.example/","enabled":false}`, ""); err != nil {
		t.Fatal(err)
	}
	run, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: document.Provider.ID, Config: document.Provider, Mode: model.ModeIncremental})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := db.ClaimNext(ctx)
	if err != nil || claimed == nil || claimed.ID != run.ID {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	cursor, _ := json.Marshal(model.CatalogCursor{Version: 1, InstanceID: "remote-owner", Mode: "full", Done: true, Checkpoint: "complete"})
	if _, err := db.SavePage(ctx, *claimed, model.Page{Next: cursor, Done: true}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := db.FinishRun(ctx, run.ID, model.StatusSucceeded, "", ""); err != nil {
		t.Fatal(err)
	}
	s := &server{options: Options{Store: db, Providers: registry, Jobs: jobs.New(db, registry, secrets.Resolve, 1)}}
	list := func() []remoteSummary {
		t.Helper()
		response := httptest.NewRecorder()
		s.listRemotes(response, httptest.NewRequest(http.MethodGet, "/api/remotes", nil).WithContext(ctx))
		var body struct {
			Items []remoteSummary `json:"items"`
		}
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &body) != nil {
			t.Fatalf("remote summary failed: %d %s", response.Code, response.Body.String())
		}
		return body.Items
	}
	items := list()
	if len(items) != 1 || !items[0].HasCheckpoint || items[0].LastSyncedAt == nil || items[0].LastRun == nil || items[0].LastRun.ID != run.ID {
		t.Fatalf("summary omitted committed remote state or included local definitions: %+v", items)
	}
	if items[0].Sync.IntervalMinutes != 1440 || !items[0].Sync.Enabled || items[0].NextSyncAt == nil || items[0].SyncState != "waiting" {
		t.Fatalf("simple catalog synchronization missing: %+v", items[0])
	}
	schedules, err := s.options.Jobs.Schedules(ctx)
	if err != nil || len(schedules) != 1 || schedules[0].ProviderID != "local-source" {
		t.Fatalf("remote catalog remained in native source schedules: %+v %v", schedules, err)
	}
	updatedJSON := strings.ReplaceAll(strings.ReplaceAll(definition, "Original remote", "Edited remote"), "catalogue.example", "replacement.example")
	updated, err := registry.Save("remote-copy", updatedJSON, document.Revision)
	if err != nil {
		t.Fatal(err)
	}
	items = list()
	if len(items) != 1 || items[0].Name != "Edited remote" || items[0].URL != updated.Provider.URL || items[0].Revision != updated.Revision || items[0].HasCheckpoint || items[0].LastSyncedAt != nil || items[0].SecretRef != "remote-password" {
		t.Fatalf("summary used stale configuration or another endpoint's checkpoint: %+v", items)
	}
}

func TestRemoteSummarySkipsDatabaseQueriesWhenNoRemotesConfigured(t *testing.T) {
	ctx, databaseURL := testutil.NewDatabase(t)
	db, err := store.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	registry, err := providers.New(t.TempDir(), connectors.Validate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	if _, err := registry.Save("local-only", `{"version":1,"id":"local-only","name":"Local","adapter":"http_json","url":"https://local.example/","enabled":true}`, ""); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, `LOCK TABLE aiosources.runs, aiosources.remote_checkpoints IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	s := &server{options: Options{Store: db, Providers: registry, Jobs: jobs.New(db, registry, nil, 1)}}
	response := httptest.NewRecorder()
	s.listRemotes(response, httptest.NewRequest(http.MethodGet, "/api/remotes", nil).WithContext(readCtx))
	var body struct {
		Items []remoteSummary `json:"items"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &body) != nil || len(body.Items) != 0 {
		t.Fatalf("unexpected empty remote response: %d %s", response.Code, response.Body.String())
	}
}
