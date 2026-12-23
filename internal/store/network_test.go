package store

import (
	"errors"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/testutil"
)

func TestNetworkSettingsRevisionsSecretsDeletionAndAtomicLogs(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	settings, err := db.Connections.NetworkSettings(ctx)
	if err != nil || settings.Revision < 1 || settings.Default != model.NetworkSystem || len(settings.Proxies) != 0 {
		t.Fatal("Existing installations must keep their system connection by default")
	}
	initialRevision := settings.Revision
	settings.Proxies = []model.NetworkProxy{{ID: "warp", Name: "WARP", URL: "socks5://127.0.0.1:40000", Enabled: false, UsernameRef: "proxy-user", PasswordRef: "proxy-password"}}
	if err := db.Connections.UpdateNetworkSettings(ctx, settings); !errors.Is(err, model.ErrInvalid) {
		t.Fatal("Network settings referenced missing credentials")
	}
	for _, name := range []string{"proxy-user", "proxy-password"} {
		if err := db.PutSecret(ctx, name, []byte("synthetic-encrypted-value")); err != nil {
			t.Fatal(err)
		}
	}
	settings.Overrides["source:sample"] = "warp"
	if err := db.Connections.UpdateNetworkSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	if err := db.Connections.UpdateNetworkSettings(ctx, settings); !errors.Is(err, model.ErrConflict) {
		t.Fatal("A stale administrator overwrote network settings")
	}
	if err := testutil.DeleteSecret(ctx, db, "proxy-password"); !errors.Is(err, model.ErrConflict) {
		t.Fatal("A configured proxy lost its authentication secret")
	}
	saved, err := db.Connections.NetworkSettings(ctx)
	if err != nil || saved.Revision != initialRevision+1 || saved.Proxies[0].Enabled || saved.Overrides["source:sample"] != "warp" {
		t.Fatal("Saving changed activation or scoped routing")
	}
	var logs int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.activity_logs WHERE kind='network.settings_changed' AND service='network' AND message='Network connections changed'`).Scan(&logs); err != nil || logs != 1 {
		t.Fatal("Failed settings writes changed logs or successful writes were not recorded")
	}
	if err := db.DeleteSourceData(ctx, "sample", nil); err != nil {
		t.Fatal(err)
	}
	saved, err = db.Connections.NetworkSettings(ctx)
	if err != nil || len(saved.Overrides) != 0 || saved.Revision != initialRevision+2 || len(saved.Proxies) != 1 {
		t.Fatal("Deleting a source retained its route or removed a shared proxy")
	}
	saved.Proxies = nil
	if err := db.Connections.UpdateNetworkSettings(ctx, saved); err != nil {
		t.Fatal(err)
	}
	if err := testutil.DeleteSecret(ctx, db, "proxy-password"); err != nil {
		t.Fatal("An unused proxy secret could not be explicitly removed")
	}
	saved, err = db.Connections.NetworkSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saved.Proxies = []model.NetworkProxy{{ID: "mediaflow", Name: "Relay", Type: model.NetworkMediaFlow, URL: "https://relay.example.test", APIPasswordRef: "proxy-password"}}
	if err := db.Connections.UpdateNetworkSettings(ctx, saved); !errors.Is(err, model.ErrInvalid) {
		t.Fatal("A password-only proxy accepted a missing secret")
	}
	if err := db.PutSecret(ctx, "proxy-password", []byte("synthetic-encrypted-value")); err != nil {
		t.Fatal(err)
	}
	if err := db.Connections.UpdateNetworkSettings(ctx, saved); err != nil {
		t.Fatal(err)
	}
	if err := testutil.DeleteSecret(ctx, db, "proxy-password"); !errors.Is(err, model.ErrConflict) {
		t.Fatal("A password-only proxy lost its credential")
	}
}
