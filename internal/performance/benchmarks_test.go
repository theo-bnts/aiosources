package performance

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFailedOperationStopsBeforeMissingMeasurements(t *testing.T) {
	t.Setenv("GO", "false")
	db := database{owner: owner{Root: t.TempDir()}}
	if _, err := db.benchmarks(t.Context(), 3); err == nil || !strings.Contains(err.Error(), "synthetic operation checks failed") {
		t.Fatal(err)
	}
}

func TestWarmProfileRequiredAndReplacesColdAccountSamples(t *testing.T) {
	root := t.TempDir()
	write := func(profile, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, profile+".log"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var complete, warm strings.Builder
	for _, id := range requiredBenchmarks() {
		pkg, name, _ := strings.Cut(strings.TrimPrefix(id, "synthetic."), ".")
		fmt.Fprintf(&complete, "pkg: example/internal/%s\n", pkg)
		complete.WriteString(strings.Repeat(name+"-2 1 6000 ns/op 2400 B/op 43 allocs/op\n", 3))
		if strings.HasPrefix(id, accountPrefix) {
			warm.WriteString("pkg: example/internal/debrid\n")
			warm.WriteString(strings.Repeat(name+"-2 100 3000 ns/op 1200 B/op 21 allocs/op\n", 3))
		}
	}
	write("synthetic", complete.String())
	write("synthetic-books", "pkg: example/internal/books\n"+strings.Repeat("BenchmarkBookRelease-2 100 6000 ns/op 2400 B/op 43 allocs/op\n", 3))
	write("synthetic-accounts", "")
	if _, err := readBenchmarks(root, 3); err == nil || !strings.Contains(err.Error(), "warm benchmark profile") {
		t.Fatal(err)
	}
	write("synthetic-accounts", warm.String())
	rows, err := readBenchmarks(root, 3)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, row := range rows {
		names = append(names, row.ID)
		if strings.HasPrefix(row.ID, accountPrefix) && (!slices.Equal(row.Samples, []float64{0.003, 0.003, 0.003}) || *row.Bytes != 1200 || *row.Allocs != 21 || *row.NoiseBytes != 4096) {
			t.Fatalf("incorrect warm measurements: %+v", row)
		}
	}
	if !slices.Equal(names, requiredBenchmarks()) {
		t.Fatalf("changed coverage: %v", names)
	}
	if _, err := readBenchmarks(root, 4); err == nil {
		t.Fatal("missing repetition accepted")
	}
	write("synthetic-books", "pkg: example/internal/books\n"+strings.Repeat("BenchmarkBookRelease-2 100 6000 ns/op\n", 3))
	if _, err := readBenchmarks(root, 3); err == nil {
		t.Fatal("missing allocation measurements accepted")
	}
}

func TestMicrobenchmarkMetricsRemainPerOperation(t *testing.T) {
	rows, err := parseBenchmarks(strings.NewReader("pkg: example/internal/books\nBenchmarkParse-2     100 6000 ns/op 2400 B/op 43 allocs/op\n"))
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	r := rows[0]
	if r.id != "synthetic.books.BenchmarkParse" || !slices.Equal(r.times, []float64{0.006}) || !slices.Equal(r.bytes, []float64{2400}) || !slices.Equal(r.allocs, []float64{43}) {
		t.Fatal(r)
	}
}

func TestBackgroundLogsPreserveCompleteSamples(t *testing.T) {
	rows, err := parseBenchmarks(strings.NewReader(`pkg: example/internal/store
BenchmarkRead/list-2     1 2500000 ns/op 1000 B/op 10 allocs/op
BenchmarkRead/list-2     background maintenance log
another background message
       1 3500000 ns/op 2000 B/op 20 allocs/op
`))
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	r := rows[0]
	if r.id != "synthetic.store.BenchmarkRead/list" || !slices.Equal(r.times, []float64{2.5, 3.5}) || !slices.Equal(r.bytes, []float64{1000, 2000}) || !slices.Equal(r.allocs, []float64{10, 20}) {
		t.Fatal(r)
	}
}

func TestResultWithoutPackageAndHeaderIsNotFabricated(t *testing.T) {
	rows, err := parseBenchmarks(strings.NewReader("BenchmarkParse-2 1 6000 ns/op\npkg: example/internal/store\n       1 2500000 ns/op\nBenchmarkMissing-2 background log\n"))
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestResourceSamplingIsLimitedToOwnedTrees(t *testing.T) {
	u := newUsage(42, 101)
	u.sample("300 201 512 0:01.00\n42 1 2048 0:00.50\n101 1 1024 1-01:10:08\n201 101 512 0:02.30\n404 1 90000 0:59.00\n")
	u.sample("42 1 512 0:01.25\n101 1 1024 1-01:10:10\n202 101 256 0:00.32\n")
	got, err := u.values()
	if err != nil || got["peak_rss_mib"] != 4 || got["sampled_cpu_seconds"] != 3.57 {
		t.Fatal(got, err)
	}
	if _, err := newUsage(42, 101).values(); err == nil {
		t.Fatal("missing memory measurements accepted")
	}
}
