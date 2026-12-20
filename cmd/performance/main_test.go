package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivateChecksNeverRunInCI(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CI", "true")
	for cmd, want := range map[string]int{"configured": 1, "if-configured": 0, "prepare": 1, "run": 1, "check": 1} {
		var out, diagnostic bytes.Buffer
		if got := run(t.Context(), []string{cmd, "--workspace", root}, &out, &diagnostic); got != want {
			t.Errorf("%s returned %d", cmd, got)
		}
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestConfiguredOnlyDetectsAnExistingFile(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CI", "")
	var out bytes.Buffer
	check := func() int { return run(t.Context(), []string{"configured", "--workspace", root}, &out, &out) }
	if check() != 1 {
		t.Fatal("unconfigured workspace detected")
	}
	if err := os.WriteFile(filepath.Join(root, "baseline.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if check() != 0 || out.Len() != 0 {
		t.Fatalf("configured should be silent: %q", out.String())
	}
}

func TestInvalidInputsCannotExposePrivatePathsOrCreateAWorkspace(t *testing.T) {
	root := filepath.Join(t.TempDir(), "private-path")
	t.Setenv("CI", "")
	for _, args := range [][]string{{"prepare", "--dump", root}, {"run", "--label", "../bad"}, {"check", "--samples", "2"}, {"run", "--samples", "21"}, {"run", "--binary", root}} {
		var out bytes.Buffer
		if code := run(t.Context(), append(args, "--workspace", root), &out, &out); code == 0 || strings.Contains(out.String(), root) {
			t.Fatalf("code %d diagnostic %q", code, out.String())
		}
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("workspace created before validation")
	}
}

func TestMissingPostgresToolsGivePrivateSetupInstructions(t *testing.T) {
	t.Setenv("CI", "")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dump := filepath.Join(root, "sensitive.dump")
	if err := os.WriteFile(dump, nil, 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	args := []string{"prepare", "--dump", dump, "--workspace", filepath.Join(root, "workspace"), "--pg-bin", filepath.Join(root, "missing")}
	if code := run(t.Context(), args, &output, &output); code != 1 {
		t.Fatalf("exit code %d", code)
	}
	message := output.String()
	if !strings.Contains(message, "PostgreSQL 19") || !strings.Contains(message, "--pg-bin") || strings.Contains(message, root) {
		t.Fatalf("unexpected setup instructions: %q", message)
	}
}
