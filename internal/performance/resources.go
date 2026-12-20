package performance

import (
	"context"
	"errors"
	"maps"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// ps prints either [[days-]hours:]minutes:seconds or fractional seconds.
func processSeconds(value string) (float64, error) {
	var total float64
	if days, tail, ok := strings.Cut(value, "-"); ok {
		d, err := strconv.Atoi(days)
		if err != nil {
			return 0, err
		}
		total = float64(d) * 86400
		value = tail
	}
	var seconds float64
	for part := range strings.SplitSeq(value, ":") {
		v, err := strconv.ParseFloat(part, 64)
		if err != nil {
			return 0, err
		}
		seconds = seconds*60 + v
	}
	return total + seconds, nil
}

type usage struct {
	peakKiB      int64
	app          int
	roots        map[int]bool
	initial, cpu map[int]float64
}

func newUsage(app, postgres int) *usage {
	return &usage{app: app, roots: map[int]bool{app: true, postgres: true}, initial: map[int]float64{}, cpu: map[int]float64{}}
}

func (u *usage) sample(output string) {
	type row struct {
		pid, parent int
		rss         int64
		cpu         float64
	}
	var rows []row
	for line := range strings.SplitSeq(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 4 {
			continue
		}
		pid, e1 := strconv.Atoi(fields[0])
		parent, e2 := strconv.Atoi(fields[1])
		rss, e3 := strconv.ParseInt(fields[2], 10, 64)
		cpu, e4 := processSeconds(fields[3])
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
			continue
		}
		rows = append(rows, row{pid, parent, rss, cpu})
	}
	selected := maps.Clone(u.roots)
	for {
		n := len(selected)
		for _, p := range rows {
			if selected[p.parent] {
				selected[p.pid] = true
			}
		}
		if n == len(selected) {
			break
		}
	}
	var rss int64
	first := len(u.cpu) == 0
	for _, p := range rows {
		if !selected[p.pid] {
			continue
		}
		rss += p.rss
		// Exclude PostgreSQL work performed before application startup.
		if first && p.pid != u.app {
			u.initial[p.pid] = p.cpu
		}
		u.cpu[p.pid] = max(u.cpu[p.pid], p.cpu)
	}
	u.peakKiB = max(u.peakKiB, rss)
}

func (u *usage) values() (map[string]float64, error) {
	if u.peakKiB <= 0 {
		return nil, errors.New("owned process memory could not be measured")
	}
	var cpu float64
	for pid, seconds := range u.cpu {
		cpu += max(0, seconds-u.initial[pid])
	}
	return map[string]float64{"peak_rss_mib": rounded(float64(u.peakKiB)/1024, 2), "sampled_cpu_seconds": rounded(cpu, 3)}, nil
}

// Sample only the application and database process trees. The caller stops
// and joins the sampler before reading its state.
func (u *usage) start(ctx context.Context) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			if raw, err := exec.CommandContext(ctx, "ps", "-axo", "pid=,ppid=,rss=,time=").Output(); err == nil {
				u.sample(string(raw))
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}
