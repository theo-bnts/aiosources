package health

import (
	"context"
	"log/slog"
	"sync"
	"testing"

	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/testutil"
)

func TestDatabaseFailureRetainsLastMeasurementAndFreshLocalSpace(t *testing.T) {
	ctx, endpoint := testutil.NewDatabase(t)
	db, err := store.Open(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	service, err := New(db, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	service.measure(ctx)
	before := service.Report()
	if before == nil || !before.Database.Available || before.Database.MeasuredAt == nil || before.Database.TotalBytes <= 0 || !before.Disk.Available || len(before.Database.Categories) != 8 {
		t.Fatal("initial storage measurement is incomplete")
	}
	db.Close()
	service.measure(ctx)
	after := service.Report()
	if after.Status != "unavailable" || after.Database.Available || after.Database.TotalBytes != before.Database.TotalBytes || !after.Database.MeasuredAt.Equal(*before.Database.MeasuredAt) || !after.Disk.Available || after.Disk.MeasuredAt.Before(before.Disk.MeasuredAt) {
		t.Fatal("database failure fabricated storage values or discarded the last successful measurement")
	}
	if !before.Database.Available || before.Status != "healthy" {
		t.Fatal("failed measurement mutated a previously published snapshot")
	}
}

type capturedLog struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

type recordingHandler struct {
	mu      sync.Mutex
	records []capturedLog
}

func (h *recordingHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *recordingHandler) Handle(_ context.Context, r slog.Record) error {
	attrs := make(map[string]string)
	r.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.String()
		return true
	})
	h.mu.Lock()
	h.records = append(h.records, capturedLog{level: r.Level, msg: r.Message, attrs: attrs})
	h.mu.Unlock()
	return nil
}
func (h *recordingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordingHandler) WithGroup(string) slog.Handler      { return h }

func TestMeasurementFailureLoggingTransitionsOnceAndRecovers(t *testing.T) {
	handler := &recordingHandler{}
	previous := slog.Default()
	slog.SetDefault(slog.New(handler))
	t.Cleanup(func() { slog.SetDefault(previous) })

	if got := measurementFailureDetail(context.DeadlineExceeded); got != "timed out" {
		t.Fatalf("deadline detail = %q, want %q", got, "timed out")
	}
	dbErr := &store.DatabaseError{}
	if got := measurementFailureDetail(dbErr); got != dbErr.Error() {
		t.Fatalf("database error detail = %q, want %q", got, dbErr.Error())
	}

	ctx, endpoint := testutil.NewDatabase(t)
	db, err := store.Open(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	service, err := New(db, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	service.measure(ctx)
	if len(handler.records) != 0 {
		t.Fatalf("initial successful measurement logged unexpectedly: %+v", handler.records)
	}

	service.lastFailure = "timed out"
	service.measure(ctx)
	if len(handler.records) != 1 || handler.records[0].level != slog.LevelInfo || handler.records[0].msg != "Database storage measurement recovered" {
		t.Fatalf("expected one recovery info log, got: %+v", handler.records)
	}

	db.Close()
	service.measure(ctx)
	service.measure(ctx)
	if len(handler.records) != 2 {
		t.Fatalf("expected one failure warning across identical failures, got: %+v", handler.records)
	}
	warn := handler.records[1]
	if warn.level != slog.LevelWarn || warn.msg != "Database storage measurement failed" || warn.attrs["error"] == "" {
		t.Fatalf("unexpected failure warning record: %+v", warn)
	}
}
