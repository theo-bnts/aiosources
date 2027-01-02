package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/statistics"
)

func TestSourceStorageEstimatesIncludePreparedDataWithoutReadingSourceRows(t *testing.T) {
	ctx, db := sharingDatabase(t)
	_, err := db.pool.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields)
 SELECT 'published',n::text,jsonb_build_object('title','Synthetic private title') FROM generate_series(1,200) n`)
	if err != nil {
		t.Fatal(err)
	}
	run := mirrorClaim(t, ctx, db, model.Provider{ID: "prepared", Adapter: "http_json"}, model.ModeFull)
	items := []model.Record{}
	for i := 0; i < 100; i++ {
		items = append(items, model.Record{SourceID: strings.Repeat("x", i+1), Fields: map[string]any{"title": "Synthetic prepared title"}})
	}
	run, err = db.SavePage(ctx, run, model.Page{Items: items}, "")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, run, model.StatusCancelled)
	if _, err = db.pool.Exec(ctx, `ANALYZE aiosources.torrents; ANALYZE aiosources.staged_torrents; ANALYZE aiosources.runs;
 ANALYZE aiosources.run_record_identities; ANALYZE aiosources.run_scope_memberships; ANALYZE aiosources.run_progress_identities`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	readCounts := func() []int64 {
		t.Helper()
		var counts []int64
		if err := tx.QueryRow(ctx, `SELECT ARRAY[pg_stat_get_xact_tuples_returned('aiosources.torrents'::regclass),
 pg_stat_get_xact_tuples_returned('aiosources.staged_torrents'::regclass),pg_stat_get_xact_tuples_returned('aiosources.raw_records'::regclass)]`).Scan(&counts); err != nil {
			t.Fatal(err)
		}
		return counts
	}
	before := readCounts()
	estimates, err := statistics.SourceStorageEstimates(ctx, tx)
	if err != nil {
		t.Fatal(err)
	}
	after := readCounts()
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("storage estimates read source rows: %v -> %v", before, after)
		}
	}
	bySource := map[string]int64{}
	for _, item := range estimates {
		bySource[item.ProviderID] = item.Bytes
	}
	if bySource["published"] <= 0 || bySource["prepared"] <= 0 {
		t.Fatalf("published or retained prepared data omitted: %+v", estimates)
	}
	encoded, err := json.Marshal(estimates)
	if err != nil || strings.Contains(string(encoded), "Synthetic") || strings.Contains(string(encoded), "title") {
		t.Fatalf("estimate exposed record data: %s, %v", encoded, err)
	}
}

func TestSourceStorageEstimatesHandleHistogramsAndSurfaceAvailability(t *testing.T) {
	ctx, db := sharingDatabase(t)
	// Create >100 distinct runs with events so PostgreSQL populates both MCVs
	// and histogram_bounds on events.run_id and exercises run_id attribution.
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config)
 SELECT 'hist-run-'||lpad(n::text,4,'0'),'hist_source','Hist Source','incremental','succeeded','','{}'::jsonb
 FROM generate_series(1,150) n;
 INSERT INTO aiosources.events(run_id,kind,message,data)
 SELECT 'hist-run-'||lpad(n::text,4,'0'),'info','Synthetic event','{}'::jsonb
 FROM generate_series(1,150) n, generate_series(1,3) k;
 ANALYZE aiosources.runs; ANALYZE aiosources.events;`); err != nil {
		t.Fatal(err)
	}
	var hasHistogram bool
	if err := db.pool.QueryRow(ctx, `SELECT histogram_bounds IS NOT NULL FROM pg_stats
 WHERE schemaname='aiosources' AND tablename='events' AND attname='run_id' AND NOT inherited`).Scan(&hasHistogram); err != nil {
		t.Fatal(err)
	}
	if !hasHistogram {
		t.Fatal("expected histogram_bounds on events.run_id for regression check")
	}

	report, err := db.MeasureHealth(ctx, model.HealthDisk{})
	if err != nil {
		t.Fatal(err)
	}
	if !report.SourceStorageAvailable {
		t.Fatalf("expected SourceStorageAvailable=true, got report: %+v", report)
	}
	if !report.ImportStorageAvailable {
		t.Fatalf("expected ImportStorageAvailable=true, got report: %+v", report)
	}
	var gotBytes int64
	for _, item := range report.SourceStorage {
		if item.ProviderID == "hist_source" {
			gotBytes = item.Bytes
		}
	}
	if gotBytes <= 0 {
		t.Fatalf("expected positive storage estimate for hist_source from run_id histogram, got %+v", report.SourceStorage)
	}
	if strings.Contains(fmt.Sprintf("%+v", report.SourceStorage), "Synthetic") {
		t.Fatalf("source storage estimate leaked event content: %+v", report.SourceStorage)
	}
}
