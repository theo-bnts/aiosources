package store

import "testing"

func TestAutomaticSeederChecksBecomeOptIn(t *testing.T) {
	ctx, db := releasedDatabase(t, 112)
	if err := db.migrateThrough(ctx, 153); err != nil {
		t.Fatal(err)
	}
	if config, err := db.AIOConfig(ctx); err != nil || config.AutoSeeders {
		t.Fatal("automatic seeder checks are on by default", err)
	}
	for _, setting := range []struct {
		value    string
		revision int64
	}{
		{`{"revision":4,"cache_minutes":90,"auto_seeders":true}`, 5},
		{`{"revision":4,"cache_minutes":90,"auto_seeders":false}`, 4},
		{`{"revision":4,"cache_minutes":90}`, 4},
	} {
		if err := db.SetSetting(ctx, "aiosources.config.v2", setting.value); err != nil {
			t.Fatal(err)
		}
		if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.schema_migrations WHERE version>153`); err != nil {
			t.Fatal(err)
		}
		if err := db.migrateThrough(ctx, 154); err != nil {
			t.Fatal(err)
		}
		config, err := db.AIOConfig(ctx)
		if err != nil || config.AutoSeeders || int64(config.Revision) != setting.revision || config.CacheMinutes != 90 {
			t.Errorf("%s: %+v %v", setting.value, config, err)
		}
	}
}
