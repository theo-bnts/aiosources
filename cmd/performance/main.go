// Command performance runs opt-in regression checks over a disposable local snapshot.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/theo-bnts/aiosources/internal/performance"
)

func run(ctx context.Context, args []string, out, diagnostic io.Writer) int {
	flags := flag.NewFlagSet("performance", flag.ContinueOnError)
	flags.SetOutput(diagnostic)
	flags.Usage = func() {
		fmt.Fprintln(diagnostic, "Usage: performance prepare|run|check|configured|if-configured [options]")
		flags.PrintDefaults()
	}
	var opt performance.Options
	flags.StringVar(&opt.Workspace, "workspace", performance.DefaultWorkspace, "private local workspace")
	flags.StringVar(&opt.PGBin, "pg-bin", "", "PostgreSQL 19 binary directory")
	flags.StringVar(&opt.Dump, "dump", "", "PostgreSQL archive for prepare")
	flags.StringVar(&opt.Binary, "binary", "bin/aiosources", "production binary to measure")
	flags.StringVar(&opt.Label, "label", "current", "local report name")
	flags.StringVar(&opt.Baseline, "baseline", "", "reference report to compare against")
	flags.BoolVar(&opt.SaveBaseline, "save-baseline", false, "save a passing run as the local baseline")
	flags.IntVar(&opt.Samples, "samples", 5, "measured repetitions (3–20)")
	if len(args) == 0 {
		flags.Usage()
		return 2
	}
	switch args[0] {
	case "-h", "--help":
		flags.Usage()
		return 0
	case "prepare", "run", "check", "configured", "if-configured":
	default:
		flags.Usage()
		return 2
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	err := performance.Run(ctx, args[0], opt, out)
	switch {
	case ctx.Err() != nil:
		fmt.Fprintln(diagnostic, "Local performance run interrupted.")
		return 130
	case err == nil:
		return 0
	case errors.Is(err, performance.ErrNotConfigured), errors.Is(err, performance.ErrRegression):
		return 1
	case errors.Is(err, performance.ErrPostgresTools):
		fmt.Fprintln(diagnostic, "PostgreSQL 19 tools are required. Use prepare with --pg-bin and a new --workspace when upgrading.")
		return 1
	case errors.Is(err, performance.ErrBaselineEnvironment):
		fmt.Fprintln(diagnostic, "The baseline uses a different environment. Check --samples and the PostgreSQL profile before comparing runs.")
		return 1
	default:
		// Detailed errors may include a private archive path or connection URI.
		fmt.Fprintln(diagnostic, "Local performance check failed. Check the arguments and private workspace diagnostics.")
		return 1
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
