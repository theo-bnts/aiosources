package performance

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

const accountPrefix = "synthetic.aiosources.BenchmarkProviderAccountValidation/"

func requiredBenchmarks() []string {
	names := []string{
		"synthetic.books.BenchmarkBookRelease",
		"synthetic.connectors.BenchmarkJSONCollectionPage",
		"synthetic.connectors.BenchmarkHTMLCollectionPage",
		"synthetic.connectors.BenchmarkTorznabCollectionPage",
		"synthetic.jobs.BenchmarkSourceImport/full",
		"synthetic.jobs.BenchmarkSourceImport/incremental",
		"synthetic.store.BenchmarkCatalogReadPaths/title-search",
		"synthetic.store.BenchmarkAdministrationPaths/catalog-export",
		"synthetic.aiosources.BenchmarkMatchingDenseCatalog",
		"synthetic.aiosources.BenchmarkMatchingVariedCatalog",
		"synthetic.aiosources.BenchmarkMetadataRetrieval",
		"synthetic.aiosources.BenchmarkMetadataInventoryReplay",
		"synthetic.aiosources.BenchmarkGameInformation",
		"synthetic.aiosources.BenchmarkGameMatching",
		"synthetic.aiosources.BenchmarkBookImport",
		"synthetic.aiosources.BenchmarkBookChanges",
		"synthetic.aiosources.BenchmarkInformationReset/books",
		"synthetic.aiosources.BenchmarkInformationReset/videos",
	}
	for _, suffix := range []string{"required-only", "additional-field", "all-fields", "successful-records", "record-field-copies", "published-history"} {
		names = append(names, "synthetic.store.BenchmarkStorageChoices/"+suffix)
	}
	for _, suffix := range []string{
		"private-stremio", "public-stremio", "private-torznab", "public-torznab", "private-sharing", "public-sharing",
		"public-download", "private-direct-search", "public-direct-search", "private-search", "public-search",
		"private-releases", "public-releases", "private-manifest", "public-manifest", "identification", "authentication",
	} {
		names = append(names, "synthetic.httpapi.BenchmarkAddonReadFlows/"+suffix)
	}
	for _, service := range model.DebridServices() {
		names = append(names, accountPrefix+service)
	}
	return names
}

type benchmark struct {
	id                   string
	times, bytes, allocs []float64
}

var (
	header = regexp.MustCompile(`^(Benchmark\S+?)(?:-\d+)?\s`)
	timing = regexp.MustCompile(`\s\d+\s+([0-9.]+)\s+ns/op\b(.*)`)
	memory = regexp.MustCompile(`([0-9.]+)\s+B/op\s+([0-9.]+)\s+allocs/op`)
)

func parseBenchmarks(reader io.Reader) ([]*benchmark, error) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(nil, 4<<20)
	var pkg, id string
	var ordered []*benchmark
	byID := map[string]*benchmark{}
	for scanner.Scan() {
		line := scanner.Text()
		if path, ok := strings.CutPrefix(line, "pkg: "); ok {
			pkg, id = filepath.Base(strings.TrimSpace(path)), ""
			continue
		}
		if match := header.FindStringSubmatch(line); match != nil && pkg != "" {
			id = "synthetic." + pkg + "." + match[1]
			// This benchmark moved into debrid. Its published identifier is
			// part of existing baselines and must remain stable.
			if pkg == "debrid" && strings.HasPrefix(match[1], "BenchmarkProviderAccountValidation/") {
				id = "synthetic.aiosources." + match[1]
			}
		}
		// Background logging can split the name and the numeric result.
		match := timing.FindStringSubmatch(line)
		if id == "" || match == nil {
			continue
		}
		b := byID[id]
		if b == nil {
			b = &benchmark{id: id}
			byID[id] = b
			ordered = append(ordered, b)
		}
		ns, err := strconv.ParseFloat(match[1], 64)
		if err != nil {
			return nil, err
		}
		b.times = append(b.times, ns/1e6)
		if mem := memory.FindStringSubmatch(match[2]); mem != nil {
			size, err := strconv.ParseFloat(mem[1], 64)
			if err != nil {
				return nil, err
			}
			count, err := strconv.ParseFloat(mem[2], 64)
			if err != nil {
				return nil, err
			}
			b.bytes = append(b.bytes, size)
			b.allocs = append(b.allocs, count)
		}
		id = ""
	}
	return ordered, scanner.Err()
}

func (b *benchmark) measurement() measurement {
	budget := 5000.0
	for _, kind := range []string{"Matching", "MetadataRetrieval", "BookImport", "Reset", "CatalogRoundTrip"} {
		if strings.Contains(b.id, kind) {
			budget = 15000
			break
		}
	}
	// A one-iteration operation can acquire a pooled HTTP or PostgreSQL
	// buffer after GC. The two warmed profiles keep the tighter allowance.
	noise := 32768.0
	if strings.HasPrefix(b.id, "synthetic.books.") || strings.HasPrefix(b.id, accountPrefix) {
		noise = 4096
	}
	slices.Sort(b.bytes)
	slices.Sort(b.allocs)
	return measurement{ID: b.id, Budget: budget, Samples: b.times, NoiseMS: new(20.0), NoiseBytes: &noise, Contract: "asserted",
		Bytes: new(median(b.bytes)), Allocs: new(median(b.allocs))}
}

func readBenchmarks(root string, samples int) ([]measurement, error) {
	var order []string
	results := map[string]*benchmark{}
	profiles := map[string]string{}
	for _, profile := range []string{"synthetic", "synthetic-books", "synthetic-accounts"} {
		f, err := os.Open(filepath.Join(root, profile+".log"))
		if err != nil {
			return nil, err
		}
		batch, err := parseBenchmarks(f)
		f.Close()
		if err != nil {
			return nil, err
		}
		for _, b := range batch {
			if results[b.id] == nil {
				order = append(order, b.id)
			}
			results[b.id] = b
			profiles[b.id] = profile
		}
	}
	for _, id := range requiredBenchmarks() {
		switch {
		case strings.HasPrefix(id, accountPrefix):
			if profiles[id] != "synthetic-accounts" {
				return nil, fmt.Errorf("missing warm benchmark profile for %s", id)
			}
		case id == "synthetic.books.BenchmarkBookRelease":
			if profiles[id] != "synthetic-books" {
				return nil, fmt.Errorf("missing warm benchmark profile for %s", id)
			}
		default:
			if results[id] == nil {
				return nil, fmt.Errorf("missing benchmark %s", id)
			}
		}
	}
	rows := make([]measurement, 0, len(order))
	for _, id := range order {
		b := results[id]
		if len(b.times) != samples || len(b.bytes) != samples || len(b.allocs) != samples {
			return nil, fmt.Errorf("incomplete benchmark samples for %s", id)
		}
		rows = append(rows, b.measurement())
	}
	return rows, nil
}

func (db *database) benchmarks(ctx context.Context, samples int) ([]measurement, error) {
	env := db.childEnv("TEST_DATABASE_URL="+db.uri("postgres"), "GOMAXPROCS=2", "GOMEMLIMIT=512MiB")
	goBin := os.Getenv("GO")
	if goBin == "" {
		goBin = "go"
	}
	// Warm small stateless operations for 100 iterations to amortize pool
	// initialization. Complete database operations run once per repetition.
	for _, p := range []struct {
		name, pattern, iterations string
		timeout                   time.Duration
		packages                  []string
	}{
		{"synthetic-books", ".", "100x", 2 * time.Minute, []string{"./internal/books"}},
		{"synthetic-accounts", "^BenchmarkProviderAccountValidation$", "100x", 2 * time.Minute, []string{"./internal/debrid"}},
		{"synthetic", ".", "1x", 15 * time.Minute, []string{"./internal/connectors", "./internal/jobs", "./internal/store", "./internal/aiosources", "./internal/httpapi"}},
	} {
		args := []string{"test", "-run=^$", "-bench=" + p.pattern, "-benchmem", "-count=" + strconv.Itoa(samples), "-timeout=10m", "-benchtime=" + p.iterations}
		if err := db.invoke(ctx, p.name, p.timeout, env, goBin, append(args, p.packages...)...); err != nil {
			return nil, fmt.Errorf("synthetic operation checks failed: %w", err)
		}
	}
	return readBenchmarks(db.Root, samples)
}
