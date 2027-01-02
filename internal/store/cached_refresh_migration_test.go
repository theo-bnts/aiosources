package store

import "testing"

func TestFormerRecheckSettingsAreRemoved(t *testing.T) {
	ctx, db := releasedDatabase(t, 112)
	if err := db.migrateThrough(ctx, 158); err != nil {
		t.Fatal(err)
	}
	for _, setting := range []struct {
		value    string
		percent  int
		revision int64
	}{
		{`{"revision":4,"cache_minutes":90,"auto_cache":false}`, 100, 5},
		{`{"revision":4,"cache_minutes":90,"auto_cache":true}`, 50, 5},
		{`{"revision":4,"cache_minutes":90,"auto_cache":false,"uncached_mode":"fixed","uncached_minutes":30}`, 100, 5},
		{`{"revision":4,"cache_minutes":90,"uncached_mode":"fixed","uncached_minutes":30}`, 50, 5},
		{`{"revision":4,"cache_minutes":90}`, 50, 4},
	} {
		if err := db.SetSetting(ctx, "aiosources.config.v2", setting.value); err != nil {
			t.Fatal(err)
		}
		if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.schema_migrations WHERE version>158`); err != nil {
			t.Fatal(err)
		}
		if err := db.migrateThrough(ctx, 159); err != nil {
			t.Fatal(err)
		}
		config, err := db.AIOConfig(ctx)
		if err != nil || config.RefreshPercent != setting.percent || int64(config.Revision) != setting.revision || config.CacheMinutes != 90 {
			t.Errorf("%s: %+v %v", setting.value, config, err)
		}
		var kept bool
		if err := db.pool.QueryRow(ctx, `SELECT value::jsonb ?| '{auto_cache,uncached_mode,uncached_minutes}' FROM aiosources.settings WHERE key='aiosources.config.v2'`).Scan(&kept); err != nil || kept {
			t.Errorf("%s: a former setting is still saved, %v", setting.value, err)
		}
	}
}
