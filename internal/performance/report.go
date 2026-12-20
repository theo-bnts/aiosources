// Package performance runs the local regression suite on an isolated snapshot.
package performance

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"slices"
	"strconv"
)

// Keep the version 1 file format. Only numeric samples, finite case IDs and
// result fingerprints belong here. Payloads and traces stay in private logs.
type report struct {
	Schema      int                `json:"schema"`
	Suite       int                `json:"suite"`
	Dataset     string             `json:"dataset"`
	Environment map[string]any     `json:"environment"`
	Revision    string             `json:"revision"`
	BinaryHash  string             `json:"binary_sha256"`
	Resources   map[string]float64 `json:"resources"`
	Cases       []measurement      `json:"cases"`
	Failures    []failure          `json:"failures"`
}

type measurement struct {
	ID         string    `json:"id"`
	Budget     float64   `json:"budget_ms"`
	Samples    []float64 `json:"samples_ms"`
	Median     float64   `json:"median_ms"`
	P95        float64   `json:"p95_ms"`
	NoiseMS    *float64  `json:"noise_ms,omitempty"`
	NoiseBytes *float64  `json:"noise_bytes,omitempty"`
	Bytes      *float64  `json:"bytes_per_op,omitempty"`
	Allocs     *float64  `json:"allocs_per_op,omitempty"`
	Contract   string    `json:"contract,omitempty"`
	Error      string    `json:"error,omitempty"`
}

// Raw browser samples arrive without summaries. Stored reports must have
// both summaries, including for a zero duration. JSON null is never a timing.
func (m *measurement) UnmarshalJSON(data []byte) error {
	type fields measurement
	var raw struct {
		fields
		Samples []*float64 `json:"samples_ms"`
	}
	raw.Median, raw.P95 = math.NaN(), math.NaN()
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*m = measurement(raw.fields)
	for _, sample := range raw.Samples {
		if sample == nil {
			return errors.New("null performance sample")
		}
		m.Samples = append(m.Samples, *sample)
	}
	return nil
}

type failure struct {
	Case   string  `json:"case"`
	Reason string  `json:"reason"`
	Actual float64 `json:"actual_ms,omitempty"`
	Limit  float64 `json:"limit_ms,omitempty"`
}

// Round the original binary float directly to decimal, including ties to even.
// Multiplication by 1000 first would change some existing report summaries.
func rounded(value float64, digits int) float64 {
	v, _ := strconv.ParseFloat(strconv.FormatFloat(value, 'f', digits, 64), 64)
	return v
}

func median(sorted []float64) float64 {
	i := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[i]
	}
	return (sorted[i-1] + sorted[i]) / 2
}

func (m *measurement) summarize() error {
	if len(m.Samples) == 0 {
		return errors.New("empty performance samples")
	}
	for _, v := range m.Samples {
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return errors.New("invalid performance samples")
		}
	}
	values := slices.Clone(m.Samples)
	slices.Sort(values)
	m.Median = rounded(median(values), 3)
	m.P95 = rounded(values[int(math.Ceil(float64(len(values))*0.95))-1], 3)
	return nil
}

func (r report) absoluteChecks() ([]failure, error) {
	if len(r.Cases) == 0 {
		return nil, errors.New("performance coverage is empty")
	}
	seen := map[string]bool{}
	failures := []failure{}
	for _, c := range r.Cases {
		if c.ID == "" || seen[c.ID] {
			return nil, errors.New("missing or duplicate performance case ID")
		}
		seen[c.ID] = true
		validated := c
		if err := validated.summarize(); err != nil {
			return nil, err
		}
		if c.Median != validated.Median || c.P95 != validated.P95 {
			return nil, errors.New("stored summaries do not match samples")
		}
		if c.Budget <= 0 || math.IsNaN(c.Budget) || math.IsInf(c.Budget, 0) {
			return nil, errors.New("invalid performance budget")
		}
		if c.Error != "" {
			failures = append(failures, failure{Case: c.ID, Reason: c.Error})
		} else if peak := slices.Max(c.Samples); peak > c.Budget {
			failures = append(failures, failure{Case: c.ID, Reason: "time_budget", Actual: peak, Limit: c.Budget})
		}
	}
	// Summed RSS can include shared PostgreSQL mappings more than once.
	if r.Resources["peak_rss_mib"] > 4096 {
		failures = append(failures, failure{Case: "resources", Reason: "memory_budget"})
	}
	return failures, nil
}

var ErrBaselineEnvironment = errors.New("baseline has a different environment")

func (r report) validateBaseline(baseline *report) error {
	if baseline == nil {
		return nil
	}
	prior, err := baseline.absoluteChecks()
	if err != nil || len(prior) != 0 || len(baseline.Failures) != 0 {
		return errors.New("failed or incomplete baseline")
	}
	switch {
	case r.Schema != baseline.Schema:
		return errors.New("baseline has a different schema")
	case r.Dataset != baseline.Dataset:
		return errors.New("baseline has a different dataset")
	case !reflect.DeepEqual(r.Environment, baseline.Environment):
		return ErrBaselineEnvironment
	case r.Suite != baseline.Suite:
		return errors.New("baseline has a different suite")
	}
	return nil
}

func evaluate(r report, baseline *report) ([]failure, error) {
	failures, err := r.absoluteChecks()
	if err != nil || baseline == nil {
		return failures, err
	}
	if err := r.validateBaseline(baseline); err != nil {
		return nil, err
	}
	old := make(map[string]measurement, len(baseline.Cases))
	for _, c := range baseline.Cases {
		old[c.ID] = c
	}
	for _, c := range r.Cases {
		before, ok := old[c.ID]
		if !ok || len(old) != len(r.Cases) {
			return nil, errors.New("performance coverage changed")
		}
		if c.Error == "" {
			failures = append(failures, c.compare(before)...)
		}
	}
	for _, metric := range []struct {
		name  string
		slack float64
	}{{"peak_rss_mib", 128}, {"sampled_cpu_seconds", 2}} {
		before, had := baseline.Resources[metric.name]
		after, has := r.Resources[metric.name]
		if had && has && after > limit(before, metric.slack) {
			failures = append(failures, failure{Case: "resources", Reason: metric.name + "_regression"})
		}
	}
	return failures, nil
}

func limit(before, noise float64) float64 { return max(before*1.20, before+noise) }

func (m measurement) compare(before measurement) []failure {
	var failures []failure
	if m.Contract != before.Contract {
		failures = append(failures, failure{Case: m.ID, Reason: "result_changed"})
	}
	noise := 50.0
	if m.NoiseMS != nil {
		noise = *m.NoiseMS
	}
	if threshold := limit(before.Median, noise); m.Median > threshold {
		failures = append(failures, failure{Case: m.ID, Reason: "median_ms_regression", Actual: m.Median, Limit: rounded(threshold, 3)})
	}
	// A single scheduling pause can determine p95 with five repetitions.
	// Two slow samples are required here. Hard deadlines still apply to each.
	if threshold := limit(before.P95, noise); m.P95 > threshold {
		slow := 0
		for _, v := range m.Samples {
			if v > threshold {
				slow++
			}
		}
		if slow >= 2 {
			failures = append(failures, failure{Case: m.ID, Reason: "p95_ms_regression", Actual: m.P95, Limit: rounded(threshold, 3)})
		}
	}
	noiseBytes := 4096.0
	if m.NoiseBytes != nil {
		noiseBytes = *m.NoiseBytes
	}
	if m.Bytes != nil && before.Bytes != nil && *m.Bytes > limit(*before.Bytes, noiseBytes) {
		failures = append(failures, failure{Case: m.ID, Reason: "bytes_per_op_regression"})
	}
	if m.Allocs != nil && before.Allocs != nil && *m.Allocs > limit(*before.Allocs, 10) {
		failures = append(failures, failure{Case: m.ID, Reason: "allocs_per_op_regression"})
	}
	return failures
}
