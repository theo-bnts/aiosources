package performance

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
)

func sampleReport(t *testing.T, values ...float64) *report {
	t.Helper()
	if len(values) == 0 {
		values = []float64{100, 101, 99, 100, 100}
	}
	row := measurement{ID: "api.search.book", Budget: 5000, Contract: "same-results", Samples: values}
	if err := row.summarize(); err != nil {
		t.Fatal(err)
	}
	return &report{Schema: 1, Suite: 1, Dataset: "synthetic-dataset-hash", Environment: map[string]any{"cpu": 2.0},
		Resources: map[string]float64{"peak_rss_mib": 100, "sampled_cpu_seconds": 2}, Cases: []measurement{row}}
}

func checkReasons(t *testing.T, after, before *report, want ...string) {
	t.Helper()
	failures, err := evaluate(*after, before)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range failures {
		got = append(got, f.Reason)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", failures, want)
	}
}

func checkInvalid(t *testing.T, after, before *report, want string) {
	t.Helper()
	if _, err := evaluate(*after, before); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("wanted error containing %q, got %v", want, err)
	}
}

func TestWarmSamplesReportMedianAndTail(t *testing.T) {
	row := sampleReport(t, 1, 2, 5, 8, 10).Cases[0]
	if row.Median != 5 || row.P95 != 10 {
		t.Fatal(row)
	}
	row = sampleReport(t, 9, 1, 2, 3).Cases[0]
	if row.Median != 2.5 || row.P95 != 9 || row.Samples[0] != 9 {
		t.Fatal(row)
	}
	if rounded(1.2345, 3) != 1.234 || rounded(0.0005, 3) != 0.001 {
		t.Fatal("incompatible report rounding")
	}
}

func TestDifferentResultsFailEvenWhenFaster(t *testing.T) {
	after := sampleReport(t, 1, 1, 1, 1, 1)
	after.Cases[0].Contract = "different-results"
	checkReasons(t, after, sampleReport(t), "result_changed")
}

func TestStableTimingsAndSmallNoisePass(t *testing.T) {
	checkReasons(t, sampleReport(t, 110, 101, 120, 100, 102), sampleReport(t))
}

func TestMaterialSlowdown(t *testing.T) {
	checkReasons(t, sampleReport(t, 170, 180, 170, 180, 170), sampleReport(t), "median_ms_regression", "p95_ms_regression")
}

func TestRelativeTailSlowdownRequiresRepetitionButDeadlinesDoNot(t *testing.T) {
	before := sampleReport(t)
	checkReasons(t, sampleReport(t, 100, 100, 100, 100, 300), before)
	checkReasons(t, sampleReport(t, 100, 100, 100, 300, 300), before, "p95_ms_regression")
	checkReasons(t, sampleReport(t, 100, 100, 100, 100, 6000), before, "time_budget")
}

func TestPooledBufferAllowance(t *testing.T) {
	before, after := sampleReport(t), sampleReport(t)
	before.Cases[0].Bytes = new(64000.0)
	after.Cases[0].NoiseBytes = new(32768.0)
	after.Cases[0].Bytes = new(64000.0 + 16384)
	checkReasons(t, after, before)
	after.Cases[0].Bytes = new(100000.0)
	checkReasons(t, after, before, "bytes_per_op_regression")
}

func TestAbsoluteDeadlineWithoutBaseline(t *testing.T) {
	checkReasons(t, sampleReport(t, 6000, 6000, 6000, 6000, 6000), nil, "time_budget")
}

func TestDeadlineBeyondP95(t *testing.T) {
	samples := slices.Repeat([]float64{100}, 19)
	after := sampleReport(t, append(samples, 6000)...)
	if after.Cases[0].P95 != 100 {
		t.Fatal("wrong p95")
	}
	checkReasons(t, after, nil, "time_budget")
}

func TestBrowserNoiseRetainsRegressionGuard(t *testing.T) {
	browser := func(v float64) *report {
		r := sampleReport(t, v, v, v, v, v)
		r.Cases[0].ID = "browser.search"
		r.Cases[0].NoiseMS = new(350.0)
		return r
	}
	checkReasons(t, browser(400), browser(100))
	checkReasons(t, browser(500), browser(100), "median_ms_regression", "p95_ms_regression")
}

func TestMissingCases(t *testing.T) {
	after := sampleReport(t)
	after.Cases = nil
	checkInvalid(t, after, sampleReport(t), "coverage")
}

func TestFailedBaselinesAndTamperedSummaries(t *testing.T) {
	checkInvalid(t, sampleReport(t), sampleReport(t, 6000), "baseline")
	baseline := sampleReport(t)
	baseline.Failures = []failure{{Reason: "empty_result"}}
	checkInvalid(t, sampleReport(t), baseline, "baseline")
	after := sampleReport(t)
	after.Cases[0].Median = 0
	checkInvalid(t, after, nil, "summaries")
}

func TestChangedCoverageAndInvalidBudgets(t *testing.T) {
	after := sampleReport(t)
	after.Cases[0].ID = "api.other"
	checkInvalid(t, after, sampleReport(t), "coverage changed")
	for _, b := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		after.Cases[0].Budget = b
		checkInvalid(t, after, nil, "budget")
	}
}

func TestDifferentDumpOrMachineCannotClaimSpeedup(t *testing.T) {
	for name, mutate := range map[string]func(*report){
		"schema":      func(r *report) { r.Schema++ },
		"suite":       func(r *report) { r.Suite++ },
		"dataset":     func(r *report) { r.Dataset = "different" },
		"environment": func(r *report) { r.Environment["cpu"] = 4.0 },
	} {
		after := sampleReport(t)
		mutate(after)
		checkInvalid(t, after, sampleReport(t), name)
	}
}

func TestOperationFailuresAreVisible(t *testing.T) {
	after := sampleReport(t)
	after.Cases[0].Error = "empty_result"
	got, err := evaluate(*after, nil)
	if err != nil || !slices.Equal(got, []failure{{Case: "api.search.book", Reason: "empty_result"}}) {
		t.Fatal(got, err)
	}
}

func TestDuplicateIDsAndInvalidSamples(t *testing.T) {
	after := sampleReport(t)
	after.Cases = append(after.Cases, after.Cases...)
	checkInvalid(t, after, nil, "duplicate")
	for _, values := range [][]float64{nil, {math.NaN()}, {math.Inf(1)}, {-1}} {
		row := measurement{Samples: values}
		if err := row.summarize(); err == nil {
			t.Errorf("accepted %v", values)
		}
	}
}

func TestMemoryAndAllocations(t *testing.T) {
	before, after := sampleReport(t), sampleReport(t)
	before.Cases[0].Bytes, before.Cases[0].Allocs = new(10000.0), new(100.0)
	after.Cases[0].Bytes, after.Cases[0].Allocs = new(20000.0), new(200.0)
	after.Resources = map[string]float64{"peak_rss_mib": 300, "sampled_cpu_seconds": 10}
	checkReasons(t, after, before, "bytes_per_op_regression", "allocs_per_op_regression", "peak_rss_mib_regression", "sampled_cpu_seconds_regression")
}

func TestRSSCeilingAndRelativeGuard(t *testing.T) {
	before, after := sampleReport(t), sampleReport(t)
	before.Resources["peak_rss_mib"] = 1950
	after.Resources["peak_rss_mib"] = 2200
	checkReasons(t, after, before)
	after.Resources["peak_rss_mib"] = 2500
	checkReasons(t, after, before, "peak_rss_mib_regression")
	after.Resources["peak_rss_mib"] = 4097
	checkReasons(t, after, nil, "memory_budget")
}

func TestReportV1RoundTripKeepsZeroAllocationMetrics(t *testing.T) {
	base := sampleReport(t)
	base.Cases[0].Bytes, base.Cases[0].Allocs = new(0.0), new(0.0)
	raw, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var stored report
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	checkReasons(t, base, &stored)
	base.Cases[0].Allocs = new(11.0)
	checkReasons(t, base, &stored, "allocs_per_op_regression")
}

func TestStoredReportsRequireNumericSamplesAndSummaries(t *testing.T) {
	var row measurement
	if err := json.Unmarshal([]byte(`{"samples_ms":[0,null,0]}`), &row); err == nil {
		t.Fatal("null treated as a zero timing")
	}
	if err := json.Unmarshal([]byte(`{"id":"api.search.book","budget_ms":5000,"samples_ms":[0]}`), &row); err != nil {
		t.Fatal(err)
	}
	r := sampleReport(t)
	r.Cases[0] = row
	checkInvalid(t, r, nil, "summaries")
	if err := r.Cases[0].summarize(); err != nil {
		t.Fatal(err)
	}
	checkReasons(t, r, nil)
}
