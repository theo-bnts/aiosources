package performance

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (db *database) applicationEnv(secret string) []string {
	env := []string{
		"HOME=" + filepath.Join(db.Root, "state"), "TMPDIR=" + db.Root, "LANG=C.UTF-8", "TZ=UTC",
		"GOMAXPROCS=2", "GOMEMLIMIT=512MiB", "DATABASE_URL=" + db.uri(snapshot), "ADMIN_PASSWORD=" + secret,
	}
	for _, key := range []string{"PATH", "SYSTEMROOT"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func (db *database) waitReady(ctx context.Context, p *child, origin string) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	client := http.Client{
		Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/healthz", nil)
	if err != nil {
		return err
	}
	marker := []byte("AIOSources ready at " + origin + " (version ")
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.done:
			return errors.New("owned application exited before readiness")
		case <-tick.C:
			// A temporary port can be taken between allocation and startup.
			// Only probe once our own process has confirmed its bind.
			log, err := os.ReadFile(filepath.Join(db.Root, "application.log"))
			if err != nil {
				return err
			}
			if !bytes.Contains(log, marker) {
				continue
			}
			response, err := client.Do(req)
			if err == nil {
				response.Body.Close()
				if response.StatusCode == http.StatusOK {
					return nil
				}
			}
		}
	}
}

func (db *database) browserMeasurements(ctx context.Context, origin, secret string, samples int) ([]measurement, error) {
	path := filepath.Join(db.Root, "measurements-private.json")
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	env := db.childEnv("PERFORMANCE_ORIGIN="+origin, "PERFORMANCE_ADMIN_PASSWORD="+secret, "PERFORMANCE_SAMPLES="+strconv.Itoa(samples))
	err := db.invoke(ctx, "measure", 20*time.Minute, env, "node", "tools/performance/measure.mjs")
	// The driver writes a final failed case before exiting nonzero. Preserve
	// that diagnostic, but never accept a partial success as a new baseline.
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return nil, err
	}
	var rows []measurement
	if readErr := readJSON(path, &rows); readErr != nil {
		return nil, errors.Join(err, readErr)
	}
	if len(rows) == 0 {
		return nil, errors.New("empty application measurements")
	}
	if err != nil {
		for _, row := range rows {
			if row.Error != "" {
				return rows, nil
			}
		}
		return nil, err
	}
	return rows, nil
}

func (db *database) measureApplication(ctx context.Context, binary string, samples int) (cases []measurement, stats map[string]float64, err error) {
	port, err := unusedPort()
	if err != nil {
		return nil, nil, err
	}
	address := "127.0.0.1:" + strconv.Itoa(port)
	origin, secret := "http://"+address, password()
	pidFile, err := os.ReadFile(filepath.Join(db.data(), "postmaster.pid"))
	if err != nil {
		return nil, nil, err
	}
	first, _, _ := strings.Cut(string(pidFile), "\n")
	postgres, err := strconv.Atoi(first)
	if err != nil || postgres <= 0 {
		return nil, nil, errors.New("invalid database process ID")
	}
	started := time.Now()
	app, err := db.launch("application", db.applicationEnv(secret), binary, "serve", "--bind", address, "--public-url", origin,
		"--data-dir", filepath.Join(db.Root, "state"), "--providers", filepath.Join(db.Root, "providers"), "--workers", "1")
	if err != nil {
		return nil, nil, err
	}
	resources := newUsage(app.pid, postgres)
	stopSampling := resources.start(ctx)
	defer func() {
		app.stop(35 * time.Second)
		stopSampling()
		if err == nil {
			stats, err = resources.values()
		}
	}()
	if err := db.waitReady(ctx, app, origin); err != nil {
		return nil, nil, err
	}
	startup := measurement{ID: "application.startup", Budget: 30000, Samples: []float64{float64(time.Since(started)) / float64(time.Millisecond)}, NoiseMS: new(1000.0), Contract: "ready"}
	rows, err := db.browserMeasurements(ctx, origin, secret, samples)
	if err != nil {
		return nil, nil, err
	}
	return append([]measurement{startup}, rows...), nil, nil
}
