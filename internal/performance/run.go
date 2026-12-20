package performance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

const DefaultWorkspace = ".aiosources/performance"

var (
	ErrNotConfigured = errors.New("no local baseline configured")
	ErrRegression    = errors.New("performance checks failed")
	validLabel       = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)
)

type Options struct {
	Workspace, PGBin, Dump, Binary, Label, Baseline string
	SaveBaseline                                    bool
	Samples                                         int
}

func regularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// Run the selected local command from the repository root. No database URL
// is accepted, even when passed via the environment.
func Run(ctx context.Context, command string, opt Options, out io.Writer) (err error) {
	root, err := filepath.Abs(opt.Workspace)
	if err != nil {
		return err
	}
	baselinePath := filepath.Join(root, "baseline.json")
	ci := os.Getenv("CI") != ""
	switch command {
	case "configured":
		if ci || !regularFile(baselinePath) {
			return ErrNotConfigured
		}
		return nil
	case "if-configured":
		if ci || !regularFile(baselinePath) {
			fmt.Fprintln(out, "Private performance gate is local and has not been configured here.")
			return nil
		}
		command = "check"
	case "prepare", "run", "check":
	default:
		return errors.New("unknown performance command")
	}
	if ci {
		return errors.New("private snapshot performance checks must never run in CI")
	}
	if !validLabel.MatchString(opt.Label) || opt.Samples < 3 || opt.Samples > 20 {
		return errors.New("invalid report label or sample count")
	}
	if command == "prepare" {
		if !regularFile(opt.Dump) {
			return errors.New("a readable PostgreSQL dump is required")
		}
		opt.Dump, err = filepath.Abs(opt.Dump)
	} else {
		var status struct{ Complete bool }
		if err := readJSON(filepath.Join(root, "prepared.json"), &status); err != nil || !status.Complete {
			return errors.New("prepare a disposable private snapshot first")
		}
		if !regularFile(opt.Binary) {
			return errors.New("build a production binary before measuring")
		}
		opt.Binary, err = filepath.Abs(opt.Binary)
		if command == "check" && opt.Baseline == "" {
			opt.Baseline = baselinePath
		}
	}
	if err != nil {
		return err
	}
	db, err := openWorkspace(ctx, root, opt.PGBin)
	if err != nil {
		return err
	}
	defer func() {
		if stopErr := db.close(); stopErr != nil {
			err = errors.Join(err, stopErr)
		}
		if err != nil && !errors.Is(err, ErrRegression) {
			_ = privateJSON(filepath.Join(root, "runner-error-private.json"), map[string]string{"error": err.Error()})
		}
	}()
	if command == "prepare" {
		if err := db.start(ctx); err != nil {
			return err
		}
		if err := db.prepare(ctx, opt.Dump); err != nil {
			return err
		}
		fmt.Fprintln(out, "Private snapshot prepared, automatic jobs disabled and stored secrets replaced with synthetic values.")
		return nil
	}
	return db.measure(ctx, opt, out)
}

// Use uname names (Darwin/arm64, Linux/x86_64, etc.) and JSON numeric
// values so persisted v1 profiles round-trip without changing identity.
func environment(ctx context.Context, samples int) (map[string]any, error) {
	output, err := exec.CommandContext(ctx, "uname", "-sm").Output()
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(string(output))
	if len(fields) != 2 {
		return nil, errors.New("cannot establish machine profile")
	}
	return map[string]any{
		"os": fields[0], "architecture": fields[1], "cpu_count": float64(runtime.NumCPU()),
		"app_threads": 2.0, "go_memory_mib": 512.0,
		"pg_major": 19.0, "pg_locale": "builtin:C.UTF-8",
		"pg_shared_buffers_mib": 128.0, "pg_work_mem_mib": 4.0,
		"pg_io_method": "worker", "pg_wal_mib": 1024.0, "book_iterations": 100.0, "account_iterations": 100.0,
		"operation_iterations": 1.0, "operation_allocation_noise_bytes": 32768.0, "relative_tail_samples": 2.0,
		"browser_context": "per-document-navigation", "browser_navigation_noise_ms": 350.0,
		"browser_control_noise_ms": 150.0, "samples": float64(samples),
	}, nil
}

func loadBaseline(path, output string) (*report, error) {
	if path == "" {
		return nil, nil
	}
	input, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if dest, err := os.Stat(output); err == nil && os.SameFile(input, dest) {
		return nil, errors.New("candidate output must not overwrite its baseline")
	}
	var baseline report
	if err := readJSON(path, &baseline); err != nil {
		return nil, err
	}
	return &baseline, nil
}

func (db *database) measure(ctx context.Context, opt Options, out io.Writer) error {
	dir := filepath.Join(db.Root, "reports")
	if err := ensureDirectory(dir); err != nil {
		return err
	}
	path := filepath.Join(dir, opt.Label+".json")
	baseline, err := loadBaseline(opt.Baseline, path)
	if err != nil {
		return err
	}
	var data dataset
	if err := readJSON(filepath.Join(db.Root, "dataset.json"), &data); err != nil {
		return err
	}
	profile, err := environment(ctx, opt.Samples)
	if err != nil {
		return err
	}
	// Reject incompatible reports before starting PostgreSQL or running any workloads.
	r := report{Schema: 1, Suite: 1, Dataset: data.Hash, Environment: profile}
	if err := r.validateBaseline(baseline); err != nil {
		return err
	}
	if err := db.start(ctx); err != nil {
		return err
	}
	cases, err := db.benchmarks(ctx, opt.Samples)
	if err != nil {
		return err
	}
	application, resources, err := db.measureApplication(ctx, opt.Binary, opt.Samples)
	if err != nil {
		return err
	}
	revision, err := exec.CommandContext(ctx, "git", "rev-parse", "HEAD").Output()
	if err != nil {
		return err
	}
	digest, err := digestFile(opt.Binary)
	if err != nil {
		return err
	}
	r.Revision = strings.TrimSpace(string(revision))
	r.BinaryHash = digest
	r.Resources = resources
	r.Cases = append(cases, application...)
	for i := range r.Cases {
		if err := r.Cases[i].summarize(); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return db.saveReport(out, path, r, baseline, opt.SaveBaseline)
}

func (db *database) saveReport(out io.Writer, path string, r report, baseline *report, save bool) error {
	failures, err := evaluate(r, baseline)
	if err != nil {
		return err
	}
	r.Failures = failures
	if err := privateJSON(path, r); err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	for _, f := range failures {
		if err := enc.Encode(f); err != nil {
			return err
		}
	}
	if err := enc.Encode(map[string]any{"cases": len(r.Cases), "failed": len(failures), "compared": baseline != nil}); err != nil {
		return err
	}
	if len(failures) > 0 {
		return ErrRegression
	}
	if save {
		if err := privateJSON(filepath.Join(db.Root, "baseline.json"), r); err != nil {
			return err
		}
		fmt.Fprintln(out, "Complete passing baseline saved locally. Future make check runs include the local performance gate.")
	}
	return nil
}
