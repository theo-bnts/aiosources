package store

import (
	"errors"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/testutil"
)

func TestDeleteSecretSeesAdmissionCommittedWhileWaiting(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	if err := db.PutSecret(ctx, "credential", []byte("ciphertext")); err != nil {
		t.Fatal(err)
	}
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	var pid int32
	if err := tx.QueryRow(ctx, `SELECT pg_backend_pid() FROM aiosources.secrets WHERE name='credential' FOR KEY SHARE`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	deleted := make(chan error, 1)
	go func() { deleted <- testutil.DeleteSecret(ctx, db, "credential") }()
	waitForBlockedTransaction(t, ctx, db, pid)
	// Model the immutable snapshot commit at the end of an admitted request.
	if _, err := tx.Exec(ctx, `INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config)
VALUES('admitted','source','Source','full','queued','','{"id":"source","auth":{"secret_ref":"credential"}}')`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-deleted; !errors.Is(err, model.ErrConflict) {
		t.Fatalf("deletion missed a newly committed immutable snapshot: %v", err)
	}
	if _, err := db.Secret(ctx, "credential"); err != nil {
		t.Fatalf("admitted collection lost its credential: %v", err)
	}
}

func TestCollectionAdmissionWaitsForSecretDeletion(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	if err := db.PutSecret(ctx, "credential", []byte("ciphertext")); err != nil {
		t.Fatal(err)
	}
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	var pid int32
	if err := tx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM aiosources.secrets WHERE name='credential'`); err != nil {
		t.Fatal(err)
	}
	admitted := make(chan error, 1)
	go func() {
		_, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: "source", Mode: model.ModeFull, Config: model.Provider{ID: "source", Auth: model.Auth{SecretRef: "credential"}}})
		admitted <- err
	}()
	waitForBlockedTransaction(t, ctx, db, pid)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-admitted; !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("collection was admitted with a deleted credential: %v", err)
	}
	runs, err := db.Runs.ListRuns(ctx, model.ListOptions{})
	if err != nil || runs.Total != 0 {
		t.Fatalf("failed admission left runnable work: total=%d error=%v", runs.Total, err)
	}
}

func TestSecretReferencesSurviveActiveRunTransitions(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	names := []string{"token", "username", "password", "header"}
	for _, name := range names {
		if err := db.PutSecret(ctx, name, []byte("ciphertext")); err != nil {
			t.Fatal(err)
		}
	}
	provider := model.Provider{ID: "source", Auth: model.Auth{SecretRef: "token", UsernameRef: "username", PasswordRef: "password"}, HTTP: model.HTTPConfig{SecretHeaders: map[string]string{"X-Key": "header"}}}
	run, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: provider.ID, Config: provider, Mode: model.ModeFull})
	if err != nil {
		t.Fatal(err)
	}
	assertProtected := func() {
		t.Helper()
		for _, name := range names {
			if err := testutil.DeleteSecret(ctx, db, name); !errors.Is(err, model.ErrConflict) {
				t.Fatalf("active snapshot did not protect %s: %v", name, err)
			}
		}
	}
	assertProtected()
	claimed, err := db.ClaimNext(ctx)
	if err != nil || claimed == nil || claimed.ID != run.ID {
		t.Fatalf("claim: run=%v error=%v", claimed, err)
	}
	assertProtected()
	mirrorFinish(t, ctx, db, *claimed, model.StatusPaused)
	assertProtected()
	if _, err := db.Runs.RequestCancel(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if err := testutil.DeleteSecret(ctx, db, name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Runs.ResumeRun(ctx, run.ID, run.Config); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("resume admitted deleted credentials: %v", err)
	}
	stored, err := db.Runs.GetRun(ctx, run.ID)
	if err != nil || stored.Status != model.StatusCancelled {
		t.Fatalf("failed resume changed durable run state: status=%s error=%v", stored.Status, err)
	}
}

func TestDeleteSecretNamesTheRemainingUse(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	if err := db.PutSecret(ctx, "credential", []byte("ciphertext")); err != nil {
		t.Fatal(err)
	}
	secrets, err := db.ListSecrets(ctx)
	if err != nil || len(secrets) != 1 {
		t.Fatal(secrets, err)
	}
	remaining := func(revision int64) string {
		t.Helper()
		err := db.DeleteSecretAtRevision(ctx, "credential", revision)
		if !errors.Is(err, model.ErrConflict) {
			t.Fatalf("protected secret was removed: %v", err)
		}
		if inUse, ok := errors.AsType[*model.SecretInUseError](err); ok {
			return inUse.UsedBy
		}
		return ""
	}
	if got := remaining(secrets[0].Revision + 1); got != "" {
		t.Fatalf("an outdated revision was reported as a use: %q", got)
	}
	for _, use := range []struct{ insert, remove, want string }{
		{`INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config) VALUES('queued','sample','Sample Library','full','queued','','{"id":"sample","auth":{"secret_ref":"credential"}}')`,
			`DELETE FROM aiosources.runs`, "an import of “Sample Library” that is active or can resume"},
		{`INSERT INTO aiosources.settings(key,value) VALUES('aiosources.config.v2','{"igdb_secret":"credential","trackers":null}') ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`,
			`DELETE FROM aiosources.settings WHERE key='aiosources.config.v2'`, "IGDB in Metadata → Games"},
		{`INSERT INTO aiosources.settings(key,value) VALUES('aiosources.config.v2','{"torbox_secret":"credential"}') ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`,
			`DELETE FROM aiosources.settings WHERE key='aiosources.config.v2'`, "TorBox in Debrid"},
		{`INSERT INTO aiosources.settings(key,value) VALUES('aiosources.config.v2','{"trackers":{"sample":{"private":true,"announce_secret":"credential"}}}') ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`,
			`DELETE FROM aiosources.settings WHERE key='aiosources.config.v2'`, "the announce URL of source “sample” in Debrid"},
		{`UPDATE aiosources.network_settings SET proxies='[{"id":"exit","name":"Example exit","password_ref":"credential"}]'`,
			`UPDATE aiosources.network_settings SET proxies='[]'`, "the proxy “Example exit” in Network → Outgoing"},
		{`UPDATE aiosources.virustotal_settings SET api_key_secret='credential'`,
			`UPDATE aiosources.virustotal_settings SET api_key_secret=''`, "VirusTotal in Security → Antivirus"},
		{`INSERT INTO aiosources.notification_channels(id,name,type,secret_ref) VALUES('team','Example channel','ntfy','credential')`,
			`DELETE FROM aiosources.notification_channels`, "the alert channel “Example channel” in Connections → Alerts"},
	} {
		if _, err := db.pool.Exec(ctx, use.insert); err != nil {
			t.Fatal(use.want, err)
		}
		if got := remaining(secrets[0].Revision); got != use.want {
			t.Errorf("remaining use = %q, want %q", got, use.want)
		}
		if _, err := db.pool.Exec(ctx, use.remove); err != nil {
			t.Fatal(use.want, err)
		}
	}
	if err := db.DeleteSecretAtRevision(ctx, "credential", secrets[0].Revision); err != nil {
		t.Fatal(err)
	}
}
