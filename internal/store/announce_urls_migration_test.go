package store

import (
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestPublicSourcesForgetTheirFormerPrivateAnnounce(t *testing.T) {
	ctx, db := releasedDatabase(t, 112)
	if err := db.migrateThrough(ctx, 145); err != nil {
		t.Fatal(err)
	}
	for _, setting := range []struct {
		value    string
		revision int64
		trackers map[string]model.AIOTracker
	}{
		{`{"revision":4,"cache_minutes":90,"trackers":{
 "private":{"private":true,"announce_secret":"private_url"},
 "former":{"private":false,"announce_secret":"former_url"},
 "legacy":{"announce":"https://tracker.example/announce","passkey_secret":"legacy_key"},
 "public":{"private":false,"announce_secret":""}}}`, 5, map[string]model.AIOTracker{
			"private": {Private: true, AnnounceSecret: "private_url"}, "former": {}, "legacy": {}, "public": {},
		}},
		{`{"revision":4,"cache_minutes":90,"trackers":{"private":{"private":true,"announce_secret":"private_url"}}}`, 4, map[string]model.AIOTracker{
			"private": {Private: true, AnnounceSecret: "private_url"},
		}},
	} {
		if err := db.SetSetting(ctx, "aiosources.config.v2", setting.value); err != nil {
			t.Fatal(err)
		}
		if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.schema_migrations WHERE version>145`); err != nil {
			t.Fatal(err)
		}
		if err := db.migrateThrough(ctx, 146); err != nil {
			t.Fatal(err)
		}
		config, err := db.AIOConfig(ctx)
		if err != nil || int64(config.Revision) != setting.revision || config.CacheMinutes != 90 || len(config.Trackers) != len(setting.trackers) {
			t.Fatal("upgrade changed other settings", config, err)
		}
		for id, want := range setting.trackers {
			if config.Trackers[id] != want {
				t.Errorf("%s: %+v, want %+v", id, config.Trackers[id], want)
			}
		}
	}
}
