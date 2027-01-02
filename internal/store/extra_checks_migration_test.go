package store

import "testing"

func TestExtraStreamChecksRespectDisabledAutomaticChecks(t *testing.T) {
	ctx, db := releasedDatabase(t, 112)
	if err := db.migrateThrough(ctx, 154); err != nil {
		t.Fatal(err)
	}
	for config, extra := range map[string]int{
		`{"revision":4,"auto_cache":true}`:  50,
		`{"revision":4}`:                    50,
		`{"revision":4,"auto_cache":false}`: 0,
	} {
		if err := db.SetSetting(ctx, "aiosources.config.v2", config); err != nil {
			t.Fatal(err)
		}
		if _, err := db.pool.Exec(ctx, `UPDATE aiosources.runtime_settings SET values='{"max_cached":25}',revision=3 WHERE section='stremio'`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.schema_migrations WHERE version>154`); err != nil {
			t.Fatal(err)
		}
		if err := db.migrateThrough(ctx, 155); err != nil {
			t.Fatal(err)
		}
		section, err := db.Runtime.RuntimeSection(ctx, "stremio")
		if err != nil || section.Revision != 4 || section.Values["max_cached"] != 25 || section.Values["extra_checks"] != extra {
			t.Errorf("%s: %+v %v", config, section, err)
		}
	}
}
