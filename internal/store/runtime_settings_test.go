package store

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func defaultRuntimeSection(section string) model.RuntimeSection {
	result := model.RuntimeSection{Revision: 1, Values: map[string]int{}}
	for key, field := range model.RuntimeFields(section) {
		result.Values[key] = field.Default
	}
	return result
}

func TestTimeoutDefaultsUpgrade(t *testing.T) {
	for _, tc := range []struct {
		name     string
		before   int
		after    int
		revision int64
	}{
		{"old default", 5, 20, 9},
		{"custom", 10, 10, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, db := releasedDatabase(t, 112)
			if err := db.migrateThrough(ctx, 121); err != nil {
				t.Fatal(err)
			}
			if _, err := db.pool.Exec(ctx, `
UPDATE aiosources.runtime_settings SET values=values || '{"torznab_seconds":42}',revision=4 WHERE section='connections';
INSERT INTO aiosources.settings(key,value) VALUES ('other.setting','plain text')`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.settings(key,value)
 VALUES ('aiosource.config.v2',jsonb_build_object('response_seconds',$1::int,'revision',8,'cache_minutes',120,'extra','keep')::text)`, tc.before); err != nil {
				t.Fatal(err)
			}
			prefs := model.TorznabPreferences{ResultPreferences: model.ResultPreferences{ResponseSeconds: 5}}
			grant, err := db.Sharing.CreateShare(ctx, model.ShareInput{Format: "torznab", Name: "Custom timeout", Enabled: true, Scope: "all", Fields: CatalogFields(), TorznabPreferences: &prefs})
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := db.Migrate(ctx); err != nil {
					t.Fatal(err)
				}
				policy, err := db.Runtime.RuntimeSection(ctx, "connections")
				if err != nil || policy.Revision != 5 || !maps.Equal(policy.Values, map[string]int{"stremio_seconds": 25, "torznab_seconds": 42, "catalog_seconds": 25}) {
					t.Fatal("unexpected connection settings", policy, err)
				}
				c, err := db.AIOConfig(ctx)
				if err != nil || c.ResponseSeconds != tc.after || c.Revision != tc.revision || c.CacheMinutes != 120 {
					t.Fatal("unexpected cache settings", c.ResponseSeconds, c.Revision, c.CacheMinutes, err)
				}
				var extra string
				if err := db.pool.QueryRow(ctx, `SELECT value::jsonb->>'extra' FROM aiosources.settings WHERE key='aiosources.config.v2'`).Scan(&extra); err != nil || extra != "keep" {
					t.Fatal("lost unrelated configuration", err)
				}
				share, err := db.Sharing.Share(ctx, grant.Share.ID)
				if err != nil || share.TorznabPreferences == nil || share.TorznabPreferences.ResponseSeconds != 5 {
					t.Fatal("changed explicit connection timeout", err)
				}
			}
		})
	}
}

func TestRuntimeSettingsPreserveSectionsRevisionsAndEffectiveValues(t *testing.T) {
	ctx, dsn, db := activityDatabase(t)
	if c, err := db.AIOConfig(ctx); err != nil || c.ResponseSeconds != 20 {
		t.Fatal("unexpected stream timeout default", c.ResponseSeconds, err)
	}
	peer, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	for _, section := range model.RuntimeSections() {
		initial, err := db.Runtime.RuntimeSection(ctx, section)
		if err != nil || !initial.Valid(section) {
			t.Fatal(section, initial, err)
		}
		for key, field := range model.RuntimeFields(section) {
			if initial.Values[key] != field.Default {
				t.Fatal("changed default", section, key)
			}
			if value, err := peer.Runtime.RuntimeValue(ctx, section, key); err != nil || value != field.Default {
				t.Fatal("effective default", value, err)
			}
		}
	}
	historyBefore, _ := db.Runtime.RuntimeSection(ctx, "history")
	initial, _ := db.Runtime.RuntimeSection(ctx, "connections")
	initial.Values["torznab_seconds"] = 45
	if err := db.Runtime.UpdateRuntimeSection(ctx, "connections", initial); err != nil {
		t.Fatal(err)
	}
	if value, err := db.Runtime.ConnectionTimeout(ctx, "torznab"); err != nil || value != 45*time.Second {
		t.Fatal("saved timeout not enforced", value, err)
	}
	if err := db.Runtime.UpdateRuntimeSection(ctx, "connections", initial); !errors.Is(err, model.ErrConflict) {
		t.Fatal("stale update accepted", err)
	}
	initial.Values["extra"] = 1
	if err := db.Runtime.UpdateRuntimeSection(ctx, "connections", initial); !errors.Is(err, model.ErrInvalid) {
		t.Fatal("unknown field accepted", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		value, err := peer.Runtime.ConnectionTimeout(ctx, "torznab")
		if err != nil {
			t.Fatal(err)
		}
		if value == 45*time.Second {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("peer retained obsolete policy")
		}
		time.Sleep(20 * time.Millisecond)
	}
	current, _ := db.Runtime.RuntimeSection(ctx, "history")
	if current.Revision != historyBefore.Revision || current.Values["days"] != 7 {
		t.Fatal("another section was overwritten", current)
	}
}

func TestRuntimeSectionsRejectIncompleteAndUnboundedPolicies(t *testing.T) {
	for _, section := range model.RuntimeSections() {
		for key, field := range model.RuntimeFields(section) {
			for _, invalid := range []int{field.Min - 1, field.Max + 1} {
				value := defaultRuntimeSection(section)
				value.Values[key] = invalid
				if value.Valid(section) {
					t.Fatal(section, key, invalid)
				}
			}
			value := defaultRuntimeSection(section)
			delete(value.Values, key)
			if value.Valid(section) {
				t.Fatal("missing field accepted", section, key)
			}
		}
	}
}

func TestHistoryPolicyActuallyChangesDiagnosticExpiry(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	provider := model.Provider{ID: "retention-policy-source", Adapter: "http_json"}
	run := mirrorClaim(t, ctx, db, provider, model.ModeFull)
	run, err := db.SavePage(ctx, run, model.Page{Items: []model.Record{coverageRecord("retained")}, Done: true}, "complete")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, run, model.StatusSucceeded)
	ageCollectionHistory(t, ctx, db, run.ID)
	policy, _ := db.Runtime.RuntimeSection(ctx, "history")
	policy.Values["days"] = 30
	if err := db.Runtime.UpdateRuntimeSection(ctx, "history", policy); err != nil {
		t.Fatal(err)
	}
	drainHistory(t, ctx, db)
	if _, err := db.Runs.GetRun(ctx, run.ID); err != nil {
		t.Fatal("history was removed before selected expiry", err)
	}
	policy, _ = db.Runtime.RuntimeSection(ctx, "history")
	policy.Values["days"] = 1
	if err := db.Runtime.UpdateRuntimeSection(ctx, "history", policy); err != nil {
		t.Fatal(err)
	}
	drainHistory(t, ctx, db)
	if _, err := db.Runs.GetRun(ctx, run.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatal("configured expiry was not enforced", err)
	}
	if len(mirrorRows(t, ctx, db, provider.ID)) != 1 {
		t.Fatal("retention changed published data")
	}
}

func TestAutomaticRecoveryOptOutPreservesManualResumeAndCheckpoint(t *testing.T) {
	ctx, dsn, db := activityDatabase(t)
	run := mirrorClaim(t, ctx, db, model.Provider{ID: "recovery-policy-source", Adapter: "http_json"}, model.ModeFull)
	run, err := db.SavePage(ctx, run, model.Page{Next: []byte(`{"page":2}`)}, "checkpoint")
	if err != nil {
		t.Fatal(err)
	}
	policy, _ := db.Runs.CollectionSettings(ctx)
	policy.AutoResumeInterrupted = false
	if err := db.Runs.UpdateCollectionSettings(ctx, policy); err != nil {
		t.Fatal(err)
	}
	db.Close()
	restarted, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if err := restarted.Runs.RecoverInterrupted(ctx, map[string]bool{run.ProviderID: true}); err != nil {
		t.Fatal(err)
	}
	paused, err := restarted.Runs.GetRun(ctx, run.ID)
	if err != nil || paused.Status != model.StatusPaused || string(paused.Cursor) != string(run.Cursor) {
		t.Fatal("checkpoint not held for manual recovery", err)
	}
	resumed, err := restarted.Runs.ResumeRun(ctx, run.ID, run.Config)
	if err != nil || resumed.Status != model.StatusQueued || string(resumed.Cursor) != string(run.Cursor) {
		t.Fatal("manual recovery was blocked", err)
	}
}

func TestRuntimePolicyWaitingReadsRespectTheirOwnCancellation(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	if _, err := tx.Exec(ctx, `LOCK TABLE aiosources.runtime_settings IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { _, err := db.Runtime.RuntimeValue(ctx, "debrid", "cache_jobs"); result <- err }()
	waitForBlockedTransaction(t, ctx, db, int32(tx.Conn().PgConn().PID()))
	short, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	if _, err := db.Runtime.RuntimeValue(short, "debrid", "cache_jobs"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("waiting read ignored its deadline", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestConnectionBudgetsKeepTheirAdmissionLeaseUntilDeliveryEnds(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	policy, _ := db.Runtime.RuntimeSection(ctx, "connections")
	for key := range policy.Values {
		policy.Values[key] = 120
	}
	if err := db.Runtime.UpdateRuntimeSection(ctx, "connections", policy); err != nil {
		t.Fatal(err)
	}
	for format, begin := range map[string]func(context.Context, string, string) (*CatalogDownload, error){"catalog": db.BeginCatalogDownload, "torznab": db.BeginTorznabRequest, "stremio": db.BeginStremioRequest} {
		input := model.ShareInput{Name: "Configured budget", Format: format, Enabled: true, Scope: "all", Fields: CatalogFields()}
		if format == "stremio" {
			input.StreamPreferences = &model.StreamPreferences{Mode: "all"}
		}
		credential, err := db.Sharing.CreateShare(ctx, input)
		if err != nil {
			t.Fatal(format, err)
		}
		active, err := begin(ctx, credential.Share.ID, credential.Password)
		if err != nil {
			t.Fatal(format, err)
		}
		remaining := time.Until(active.deadline)
		if remaining < 119*time.Second || remaining > 121*time.Second {
			t.Fatal("configured deadline was not used", format, remaining)
		}
		var lease time.Time
		if err := db.pool.QueryRow(ctx, `SELECT lease_until FROM aiosources.share_requests WHERE id=$1`, active.id).Scan(&lease); err != nil || lease.Before(active.deadline.Add(4*time.Second)) {
			t.Fatal("lease ended before response authorization", format, err)
		}
		if err := active.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAIOSourcesUpgradePreservesConfigurationAndIncidentHistory(t *testing.T) {
	ctx, db := releasedDatabase(t, 112)
	if err := db.migrateThrough(ctx, 130); err != nil {
		t.Fatal(err)
	}
	const settings = `{"revision":7,"tmdb_secret":"test_ref","trackers":{},"extra":"preserved"}`
	if _, err := db.pool.Exec(ctx, "INSERT INTO aiosources.settings(key,value) VALUES ('aiosource.config.v2', $1)", settings); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, "INSERT INTO aiosources.activity_logs(event_id,level,kind,message) VALUES ('test-incident','warn','aiosource.incident','Test incident')"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		if got, err := db.Setting(ctx, "aiosources.config.v2"); err != nil || got != settings {
			t.Fatal("configuration changed during migration", err)
		}
		var kind string
		if err := db.pool.QueryRow(ctx, "SELECT kind FROM aiosources.activity_logs WHERE event_id='test-incident'").Scan(&kind); err != nil || kind != "aiosources.incident" {
			t.Fatal("missing migrated incident", err)
		}
	}
}
