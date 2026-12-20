package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"
)

func put(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestNoticesAreGroupedInNameOrderAndIncludeEveryLicenseFile(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, dir := range []string{"a", "b"} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	put(t, "a/LICENCE.md", " First\r\n")
	put(t, "a/NOTICE", "Second\n")
	put(t, "a/README", "unrelated")
	put(t, "b/COPYING.txt", "Other")
	got, err := snapshots{}.section("Example", map[string]string{"Zulu": "a", "Beta": "b", "Alpha": "a"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "Example\n\n=======\n\n\nAlpha\nZulu\n\nFirst\n\nSecond\n\n\nBeta\n\nOther"; got != want {
		t.Errorf("got %q", got)
	}
}

func TestMissingLicenseRequiresVerifiedSnapshot(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("licenses", 0700); err != nil {
		t.Fatal(err)
	}
	s := snapshots{"module": {File: "upstream.txt", SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("exact\n")))}}
	put(t, "licenses/upstream.txt", "exact\n")
	if _, err := s.license(".", "missing"); err == nil {
		t.Fatal("missing snapshot accepted")
	}
	if got, err := s.license(".", "module"); err != nil || got != "exact" {
		t.Fatal(got, err)
	}
	put(t, "licenses/upstream.txt", "exact")
	if _, err := s.license(".", "module"); err == nil {
		t.Fatal("altered snapshot accepted")
	}
}

func TestCertificateBuilderMustMatch(t *testing.T) {
	s := snapshots{certificate: {Builder: "golang:exact"}}
	line := "FROM --platform=$BUILDPLATFORM golang:exact AS backend\n"
	if err := s.checkBuilder(line); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", line + line, strings.Replace(line, "exact", "different", 1)} {
		if s.checkBuilder(invalid) == nil {
			t.Fatalf("unexpected builder accepted: %s", invalid)
		}
	}
}

func TestFrontendIncludesEmittedBuildHelpersAndRequiresRuntimePackages(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, name := range []string{"vite", "tailwindcss", "runtime"} {
		dir := "web/node_modules/" + name
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		put(t, dir+"/package.json", fmt.Sprintf(`{"name":%q,"version":"1"}`, name))
	}
	put(t, "web/package-lock.json", `{"packages":{"":{},"node_modules/optional":{"optional":true},"node_modules/vite":{"dev":true},"node_modules/tailwindcss":{"dev":true},"node_modules/dev":{"dev":true},"node_modules/runtime":{}}}`)
	found, err := frontend()
	if err != nil || len(found) != 3 || found["vite 1"] == "" || found["tailwindcss 1"] == "" || found["runtime 1"] == "" {
		t.Fatal(found, err)
	}
	if err := os.Remove("web/node_modules/runtime/package.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := frontend(); err == nil {
		t.Fatal("missing dependency accepted")
	}
}
