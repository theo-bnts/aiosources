package store

import (
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestSharedDownloadRouteMovesToEachService(t *testing.T) {
	ctx, db := releasedDatabase(t, 112)
	if err := db.migrateThrough(ctx, 135); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.network_settings SET
 proxies='[{"id":"relay","name":"Relay","url":"socks5://relay.example:1080","enabled":true}]',
 overrides='{"downloads":"relay","download:alldebrid":"direct","metadata:tmdb":"direct"}',
 role_routing='{"public":{"downloads":"system"},"trusted":{"download:torbox":"direct"}}',
 user_routing='{"reader":{"downloads":"client_direct","debrid:torbox":"relay"}}'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	settings, err := db.Connections.NetworkSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Validate(); err != nil {
		t.Fatal(err)
	}
	reader := model.NetworkActor{Role: model.NetworkAudienceTrusted, UserID: "reader"}
	trusted := model.NetworkActor{Role: model.NetworkAudienceTrusted, UserID: "other"}
	for _, service := range model.DebridServices() {
		admin, other := "relay", "relay"
		if service == "alldebrid" {
			admin, other = model.NetworkDirect, model.NetworkDirect
		}
		if service == "torbox" {
			other = model.NetworkDirect
		}
		for actor, want := range map[model.NetworkActor]string{
			{Role: model.NetworkAudienceAdmin}:  admin,
			trusted:                             other,
			reader:                              model.NetworkClientDirect,
			{Role: model.NetworkAudiencePublic}: model.NetworkSystem,
		} {
			if got := settings.RouteFor(actor, "download:"+service); got != want {
				t.Errorf("%s download for %+v: %s, want %s", service, actor, got, want)
			}
		}
	}
	if settings.Overrides["metadata:tmdb"] != model.NetworkDirect || settings.UserRouting["reader"]["debrid:torbox"] != "relay" {
		t.Error("another route changed")
	}
}
