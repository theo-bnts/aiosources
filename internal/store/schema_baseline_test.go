package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/theo-bnts/aiosources/internal/testutil"
)

// Released fingerprints verify the real 2.3+ metadata ledger. The obsolete SQL
// before 2.3 is not part of the application or these test installations.
func releasedDatabase(t *testing.T, version int) (context.Context, *Store) {
	t.Helper()
	ctx, endpoint := testutil.NewDatabase(t)
	db, err := Open(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rollback(tx)
	if _, err = tx.Exec(ctx, `CREATE SCHEMA aiosources;CREATE TABLE aiosources.schema_migrations(version INTEGER PRIMARY KEY,checksum TEXT NOT NULL,applied_at TIMESTAMPTZ NOT NULL DEFAULT now());`+initialSchema); err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations {
		if m.version > version {
			break
		}
		if _, err = tx.Exec(ctx, m.sql); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile("testdata/schema-2.3-checksums.json")
	if err != nil {
		t.Fatal(err)
	}
	var checksums []struct {
		Version   int
		Canonical string
	}
	if err = json.Unmarshal(data, &checksums); err != nil {
		t.Fatal(err)
	}
	for _, m := range checksums {
		if m.Version > version {
			break
		}
		if _, err = tx.Exec(ctx, `INSERT INTO aiosources.schema_migrations(version,checksum) VALUES($1,$2)`, m.Version, m.Canonical); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return ctx, db
}

func baselineTableState(t *testing.T, ctx context.Context, db *Store) map[string]string {
	t.Helper()
	rows, err := db.pool.Query(ctx, `SELECT relname,oid,relfilenode FROM pg_class WHERE relnamespace=$1::regnamespace AND relkind='r' AND relname<>'schema_migrations' ORDER BY relname`, applicationSchema)
	if err != nil {
		t.Fatal(err)
	}
	state := map[string]string{}
	for rows.Next() {
		var name string
		var oid, file uint32
		if err = rows.Scan(&name, &oid, &file); err != nil {
			t.Fatal(err)
		}
		state[name] = fmt.Sprintf("%d:%d:", oid, file)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	for name, prefix := range state {
		var data string
		if err = db.pool.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(j ORDER BY j::text),'[]'::jsonb)::text FROM (SELECT CASE WHEN '`+name+`'='runtime_settings' AND to_jsonb(t)->>'section'='security' THEN jsonb_set(to_jsonb(t)-'revision','{values}',((to_jsonb(t)->'values')-'enrollment_minutes') || jsonb_build_object(
 'session_hours',CASE WHEN (to_jsonb(t)->'values'->>'session_hours')::int=12 THEN 24 ELSE (to_jsonb(t)->'values'->>'session_hours')::int END,
 'session_limit',CASE WHEN (to_jsonb(t)->'values'->>'session_limit')::int=256 THEN 10 ELSE LEAST((to_jsonb(t)->'values'->>'session_limit')::int,100) END,
 'login_global_per_minute',CASE WHEN (to_jsonb(t)->'values'->>'login_global_per_minute')::int=60 THEN GREATEST(50,(to_jsonb(t)->'values'->>'login_per_minute')::int) ELSE (to_jsonb(t)->'values'->>'login_global_per_minute')::int END))
 WHEN '`+name+`'='runtime_settings' AND to_jsonb(t)->>'section'='connections' AND to_jsonb(t)->>'revision'='1'
  AND to_jsonb(t)->'values'='{"stremio_seconds":70,"torznab_seconds":20,"catalog_seconds":20}'::jsonb
 THEN to_jsonb(t) || '{"revision":2,"values":{"stremio_seconds":5,"torznab_seconds":5,"catalog_seconds":5}}'::jsonb
 ELSE to_jsonb(t) END-'localized_posters'-'original_language'-'storage_options'-'metadata_filters'`+map[string]string{
			"storage_settings":  "-'options'",
			"collection_state":  "-'last_full_succeeded_at'",
			"aio_public_access": "-'use_instance_debrid'-'use_instance_announces'-'expose_sources'-'trending_enabled'",
			"admin_security":    "-'active_secret'-'pending_secret'-'pending_expires_at'-'pending_session_id'-'last_step'-'recovery_hashes'",
			"catalog_tracking":  "-'initialized'-'seed_generation'-'seed_next_seq'-'seed_floor'-'seed_provider'-'seed_source'-'entity_seed_pending'-'entity_seed_work_id'",
		}[name]+` AS j FROM `+pgx.Identifier{applicationSchema, name}.Sanitize()+` t WHERE NOT ('`+name+`'='runtime_settings' AND to_jsonb(t)->>'section' IN ('trusted_security','stremio'))) items`).Scan(&data); err != nil {
			t.Fatal(err)
		}
		state[name] = prefix + data
	}
	return state
}

func TestUpgradesFromEvery23SchemaPreservePublishedDataAndCheckpoints(t *testing.T) {
	for _, version := range []int{89, 90, 91, 92, 93} {
		t.Run(fmt.Sprintf("%s-%d", applicationSchema, version), func(t *testing.T) {
			ctx, db := releasedDatabase(t, version)
			if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config,cursor) VALUES('saved','fixture','Example','full','paused','','{"version":1,"id":"fixture","adapter":"json"}','{"page":12}');
INSERT INTO aiosources.staged_torrents(run_id,provider_id,source_id,fields) VALUES('saved','fixture','pending','{"title":"Pending example"}');
INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('fixture','published','{"title":"Example film"}');
INSERT INTO aiosources.secrets(name,ciphertext) VALUES('example-secret',decode('01020304','hex'));`); err != nil {
				t.Fatal(err)
			}
			before := baselineTableState(t, ctx, db)
			if err := db.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			// Newly introduced credential permissions must never authorize
			// instance accounts or announces on an existing public instance,
			// and Trending must inherit the existing Search choice.
			access, err := db.PublicAccess(ctx)
			if err != nil || access.UseInstanceDebrid || access.UseInstanceAnnounces || access.TrendingEnabled != access.SearchEnabled {
				t.Fatal("upgrade changed public credential or trending permissions", access, err)
			}
			after := baselineTableState(t, ctx, db)
			for name, state := range before {
				if after[name] != state {
					t.Errorf("upgrade changed protected table %s", name)
				}
			}
			if err := db.Migrate(ctx); err != nil {
				t.Fatal("upgrade is not idempotent", err)
			}
			var count, minVersion int
			if err := db.pool.QueryRow(ctx, `SELECT count(*),min(version) FROM aiosources.schema_migrations`).Scan(&count, &minVersion); err != nil || count != LatestSchemaVersion()-minimumSchemaVersion+1 || minVersion != minimumSchemaVersion {
				t.Fatal("obsolete migration ledger was retained", count, minVersion, err)
			}
			if _, err := db.PruneHistory(ctx); err != nil {
				t.Fatal("current stored functions are unreadable", err)
			}
		})
	}
}

func TestUpgradeDropsEmptyMigrationTombstoneSchema(t *testing.T) {
	ctx, db := releasedDatabase(t, 93)
	if _, err := db.pool.Exec(ctx, `CREATE SCHEMA legacy_tombstone;
CREATE TABLE legacy_tombstone.schema_migrations(version INTEGER PRIMARY KEY,checksum TEXT NOT NULL,applied_at TIMESTAMPTZ NOT NULL DEFAULT now());
INSERT INTO legacy_tombstone.schema_migrations(version,checksum) VALUES(1,'application-data-moved-to-aiosources');`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var exists bool
	if err := db.pool.QueryRow(ctx, `SELECT to_regnamespace('legacy_tombstone') IS NOT NULL`).Scan(&exists); err != nil || exists {
		t.Fatal("empty migration tombstone schema was not cleaned up", exists, err)
	}
}

func TestPre23DatabasesAreRejectedBeforeAnyChanges(t *testing.T) {
	for _, version := range []int{1, 17, 75, 88} {
		t.Run(fmt.Sprintf("%s-%d", applicationSchema, version), func(t *testing.T) {
			ctx, endpoint := testutil.NewDatabase(t)
			db, err := Open(ctx, endpoint)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.pool.Exec(ctx, `CREATE SCHEMA aiosources;CREATE TABLE aiosources.schema_migrations(version INT PRIMARY KEY,checksum TEXT NOT NULL);CREATE TABLE aiosources.saved_data(value TEXT);INSERT INTO aiosources.saved_data VALUES('preserved')`); err != nil {
				t.Fatal(err)
			}
			if _, err = db.pool.Exec(ctx, `INSERT INTO aiosources.schema_migrations VALUES($1,'older-release')`, version); err != nil {
				t.Fatal(err)
			}
			before := baselineTableState(t, ctx, db)
			if err = db.Migrate(ctx); !errors.Is(err, errUpgradeRequired) {
				t.Fatal("missing actionable upgrade error", err)
			}
			if after := baselineTableState(t, ctx, db); !reflect.DeepEqual(before, after) {
				t.Fatal("unsupported data was modified")
			}
		})
	}
}

func TestBaselineRejectsTamperedHistoryAtomically(t *testing.T) {
	ctx, db := releasedDatabase(t, 92)
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.schema_migrations SET checksum='modified' WHERE version=17`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err == nil {
		t.Fatal("invalid history accepted")
	}
	var maxVersion int
	if err := db.pool.QueryRow(ctx, `SELECT max(version) FROM aiosources.schema_migrations`).Scan(&maxVersion); err != nil || maxVersion != 92 {
		t.Fatal("failed upgrade did not roll back", maxVersion, err)
	}
}

func TestNewBaselineSeedsIndependentCatalogIdentitiesAndPolicies(t *testing.T) {
	ids := map[string]bool{}
	for range 2 {
		ctx, db := sharingDatabase(t)
		var id string
		if err := db.pool.QueryRow(ctx, `SELECT instance_id FROM aiosources.catalog_identity`).Scan(&id); err != nil || ids[id] {
			t.Fatal("initial catalog identity is not independent", err)
		}
		ids[id] = true
		for _, section := range []string{"history", "security", "metadata", "connections", "outgoing"} {
			policy, err := db.RuntimeSection(ctx, section)
			if err != nil || !policy.Valid(section) {
				t.Fatal("initial policy missing", section, err)
			}
		}
	}
}

func TestApplicationConnectionsPreserveConfiguredSearchPaths(t *testing.T) {
	ctx, endpoint := testutil.NewDatabase(t)
	original, err := pgx.Connect(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close(ctx)
	var before string
	if err = original.QueryRow(ctx, `SHOW search_path`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	db, err := Open(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, pool := range []*pgxpool.Pool{db.pool, db.backgroundPool, db.collectionPool} {
		var after string
		if err = pool.QueryRow(ctx, `SHOW search_path`).Scan(&after); err != nil || after != applicationSchema+","+before {
			t.Fatal("connection search path changed", err)
		}
	}
}

func TestSupportedUpgradeKeepsSearchExtensionsAndRejectsFutureVersions(t *testing.T) {
	ctx, db := releasedDatabase(t, 92)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := db.pool.QueryRow(ctx, `SELECT similarity('example','example')=1 AND 'example'::text % 'example'`).Scan(&ok); err != nil || !ok {
		t.Fatal("search extension disappeared", err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.schema_migrations(version,checksum) VALUES($1,'future')`, LatestSchemaVersion()+1); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err == nil {
		t.Fatal("future database accepted")
	}
}
