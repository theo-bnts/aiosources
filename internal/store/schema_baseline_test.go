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

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/testutil"
)

// Released fingerprints verify the real 2.6+ metadata ledger. The obsolete SQL
// before 2.6 is not part of the application or these test installations.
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
	defer postgres.Rollback(tx)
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
	data, err := os.ReadFile("testdata/schema-2.6-checksums.json")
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
	rows, err := db.pool.Query(ctx, `SELECT relname,oid,relfilenode FROM pg_class WHERE relnamespace=$1::regnamespace AND relkind='r' AND relname NOT IN ('schema_migrations','sw_icons','legacy_imports') ORDER BY relname`, applicationSchema)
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
		if name == "aio_shared_availability" {
			file = 0 // A stored column rewrites the table.
		}
		state[name] = fmt.Sprintf("%d:%d:", oid, file)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	for name, prefix := range state {
		var data string
		if err = db.pool.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(j ORDER BY j::text),'[]'::jsonb)::text FROM (SELECT to_jsonb(t)`+map[string]string{
			"aio_match_queue":         "-'kept_version'",
			"aio_public_access":       "-'seeders_enabled'",
			"aio_shared_availability": "-'has_download_file'",
			"aio_state":               "-'matching_policy'-'cache_generation'-'last_sync'-'changes_through'-'applied_through'-'inventory_date'-'recovery_started_at'-'sync_retry_at'-'provider_retry_at'-'sync_failures'-'sync_error'",
			"igdb_state":              "-'main_games'-'dlc'-'expansions'-'sync_failures'-'provider_retry_at'",
			"mb_state":                "-'sync_failures'-'provider_retry_at'-'dump_snapshot'-'dump_step'-'dump_tables_done'-'dump_table'-'dump_line'-'dump_schema_sequence'-'dump_replication_sequence'-'dump_timestamp'-'project_after'-'pruned_generation'",
			"collection_state":        "-'last_full_succeeded_at'",
			"network_settings":        "-'role_routing'-'user_routing'",
			"pages":                   "-'body'-'payload_id'-'payload_retained'-'require_unique_ids'-'reset_staging'",
			"raw_records":             "-'raw'-'payload_id'-'payload_retained'",
			"runs":                    "-'metadata_parent_run_id'",
			"sw_sync_state":           "-'winget_icons_indexed'-'caskflow_icons_indexed'-'winget_icons_etag'-'winget_icons_synced_at'-'caskflow_icons_etag'-'caskflow_icons_synced_at'-'wikidata_icons_indexed'-'wikidata_icons_synced_at'-'sync_failures'-'provider_retry_at'-'merge_generation'-'project_after'",
		}[name]+` AS j FROM `+pgx.Identifier{applicationSchema, name}.Sanitize()+` t WHERE NOT ('`+name+`'='runtime_settings' AND to_jsonb(t)->>'section'='stremio')) items`).Scan(&data); err != nil {
			t.Fatal(err)
		}
		state[name] = prefix + data
	}
	return state
}

func TestUpgradesFromEvery26SchemaPreservePublishedDataAndCheckpoints(t *testing.T) {
	for _, version := range []int{112, 113, 114, 115, 116, 117} {
		t.Run(fmt.Sprintf("%s-%d", applicationSchema, version), func(t *testing.T) {
			ctx, db := releasedDatabase(t, version)
			if _, err := db.pool.Exec(ctx, `UPDATE aiosources.aio_public_access SET search_enabled=false,stremio_enabled=false,torznab_enabled=false,catalog_enabled=false,trending_enabled=false WHERE singleton;
UPDATE aiosources.runtime_settings SET values='{"stremio_seconds":7,"torznab_seconds":8,"catalog_seconds":9}' WHERE section='connections';
INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config,cursor) VALUES('saved','fixture','Example','full','paused','','{"version":1,"id":"fixture","adapter":"json"}','{"page":12}');
INSERT INTO aiosources.pages(run_id,provider_id,page_index,body,content_type,fingerprint) VALUES('saved','fixture',1,'archived response','application/json','first');
INSERT INTO aiosources.pages(run_id,provider_id,page_index,body,content_type,payload_id) VALUES('saved','fixture',2,'','application/json',1);
INSERT INTO aiosources.raw_records(run_id,provider_id,source_id,page_id,page_index,raw,content_type,fields) VALUES('saved','fixture','published',1,1,'archived record','application/json','{"title":"Example film"}');
INSERT INTO aiosources.raw_records(run_id,provider_id,source_id,page_id,page_index,raw,content_type,payload_id) VALUES('saved','fixture','repeated',2,2,'','application/json',1);
INSERT INTO aiosources.legacy_imports(provider_id,source_id) VALUES('fixture','published');
INSERT INTO aiosources.staged_torrents(run_id,provider_id,source_id,fields) VALUES('saved','fixture','pending','{"title":"Pending example"}');
INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('fixture','published','{"title":"Example film"}');
INSERT INTO aiosources.aio_metadata_jobs(media_type,tmdb_id,version,attempts,next_attempt) VALUES('movie','101',5,2,now()+interval '1 hour');
UPDATE aiosources.aio_state SET last_sync='2026-01-04',changes_through='2026-01-03',applied_through='2026-01-02',inventory_date='2026-01-01',recovery_started_at='2026-01-05',sync_retry_at='2026-01-06',provider_retry_at='2026-01-07',sync_failures=3,sync_error='Synthetic failure';
INSERT INTO aiosources.secrets(name,ciphertext) VALUES('example-secret',decode('01020304','hex'));`); err != nil {
				t.Fatal(err)
			}
			before := baselineTableState(t, ctx, db)
			if err := db.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			access, err := db.PublicAccess(ctx)
			if err != nil || access.SeedersEnabled || access.Enabled || access.SearchEnabled || access.StremioEnabled || access.TorznabEnabled || access.CatalogEnabled || access.TrendingEnabled || access.UseInstanceDebrid || access.UseInstanceAnnounces {
				t.Fatal("upgrade changed public access permissions", access, err)
			}
			after := baselineTableState(t, ctx, db)
			for name, state := range before {
				if after[name] != state {
					t.Errorf("upgrade changed protected table %s", name)
				}
			}
			var kept bool
			if err := db.pool.QueryRow(ctx, `SELECT last_sync='2026-01-04' AND changes_through='2026-01-03' AND applied_through='2026-01-02' AND inventory_date='2026-01-01'
 AND recovery_started_at='2026-01-05' AND retry_at='2026-01-06' AND provider_retry_at='2026-01-07' AND sync_failures=3 AND error='Synthetic failure' FROM aiosources.tmdb_state`).Scan(&kept); err != nil || !kept {
				t.Fatal("upgrade lost the TMDB progress or its retry clock", err)
			}
			records, err := db.Catalog.ListRaw(ctx, model.ListOptions{RunID: "saved", Query: "example film"})
			if err != nil || records.Total != 1 || records.Items[0].SourceID != "published" {
				t.Fatal("upgrade lost the processed records", records, err)
			}
			if err := db.Migrate(ctx); err != nil {
				t.Fatal("upgrade is not idempotent", err)
			}
			var count, minVersion int
			if err := db.pool.QueryRow(ctx, `SELECT count(*),min(version) FROM aiosources.schema_migrations`).Scan(&count, &minVersion); err != nil || count != LatestSchemaVersion()-minimumSchemaVersion+1 || minVersion != minimumSchemaVersion {
				t.Fatal("obsolete migration ledger was retained", count, minVersion, err)
			}
			if _, err := db.Retention.PruneHistory(ctx); err != nil {
				t.Fatal("current stored functions are unreadable", err)
			}
		})
	}
}

func TestPre26DatabasesAreRejectedBeforeAnyChanges(t *testing.T) {
	for _, version := range []int{1, 17, 75, 89, 100, 111} {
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
	t.Run("published baseline", func(t *testing.T) {
		ctx, db := sharingDatabase(t)
		var checksum string
		if err := db.pool.QueryRow(ctx, `SELECT checksum FROM aiosources.schema_migrations WHERE version=112`).Scan(&checksum); err != nil {
			t.Fatal(err)
		}
		if checksum != releasedBaselineChecksum {
			t.Fatalf("new installation recorded an incompatible baseline: %s", checksum)
		}
		if err := db.Migrate(ctx); err != nil {
			t.Fatal("released baseline was rejected", err)
		}
		if _, err := db.pool.Exec(ctx, `UPDATE aiosources.schema_migrations SET checksum=$1 WHERE version=112`, schemaChecksum(initialSchema+"\n")); err != nil {
			t.Fatal(err)
		}
		if err := db.Migrate(ctx); err == nil {
			t.Fatal("baseline with an additional byte was accepted")
		}
	})
	t.Run("checksum mismatch", func(t *testing.T) {
		ctx, db := releasedDatabase(t, 114)
		if _, err := db.pool.Exec(ctx, `UPDATE aiosources.schema_migrations SET checksum='modified' WHERE version=95`); err != nil {
			t.Fatal(err)
		}
		if err := db.Migrate(ctx); err == nil {
			t.Fatal("invalid history accepted")
		}
		var maxVersion int
		if err := db.pool.QueryRow(ctx, `SELECT max(version) FROM aiosources.schema_migrations`).Scan(&maxVersion); err != nil || maxVersion != 114 {
			t.Fatal("failed upgrade did not roll back", maxVersion, err)
		}
	})
	t.Run("incomplete baseline", func(t *testing.T) {
		ctx, db := releasedDatabase(t, 112)
		if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.schema_migrations WHERE version=100`); err != nil {
			t.Fatal(err)
		}
		if err := db.Migrate(ctx); err == nil {
			t.Fatal("incomplete history accepted")
		}
		var maxVersion int
		if err := db.pool.QueryRow(ctx, `SELECT max(version) FROM aiosources.schema_migrations`).Scan(&maxVersion); err != nil || maxVersion != 112 {
			t.Fatal("failed upgrade did not roll back", maxVersion, err)
		}
	})
}

func TestNewBaselineSeedsIndependentCatalogIdentitiesAndPolicies(t *testing.T) {
	ids := map[string]bool{}
	for range 2 {
		// The seeded identity is under test: a copied template would repeat it.
		ctx, endpoint := testutil.NewDatabase(t)
		db, err := Open(ctx, endpoint)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		if err := db.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		var id string
		if err := db.pool.QueryRow(ctx, `SELECT instance_id FROM aiosources.catalog_identity`).Scan(&id); err != nil || ids[id] {
			t.Fatal("initial catalog identity is not independent", err)
		}
		ids[id] = true
		access, err := db.PublicAccess(ctx)
		if err != nil || access.Enabled || access.UseInstanceDebrid || access.UseInstanceAnnounces || !access.SearchEnabled || !access.StremioEnabled || !access.TorznabEnabled || !access.CatalogEnabled || !access.TrendingEnabled {
			t.Fatal("unexpected fresh baseline public access defaults", access, err)
		}
		for _, section := range []string{"history", "security", "trusted_security", "stremio", "metadata", "connections", "outgoing"} {
			policy, err := db.Runtime.RuntimeSection(ctx, section)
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
	ctx, db := releasedDatabase(t, 112)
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
