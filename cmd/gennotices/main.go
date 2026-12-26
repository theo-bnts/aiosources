// Command gennotices rebuilds the bundled notices after the production web
// build. Missing license files must be reviewed, never inferred from an SPDX ID.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	destination = "web/public/THIRD-PARTY-NOTICES.txt"
	certificate = "Alpine ca-certificates-bundle 20261020-r0"
	ingest      = `Ingest

Portions of AIOSources, including its Torznab client, are derived from Ingest.
The notice below applies to those portions.
https://github.com/moodiness/ingest`
	attribution = `TMDB attribution

This product uses the TMDB API but is not endorsed or certified by TMDB.
The unchanged approved TMDB logo is used for attribution under TMDB's branding terms,
not under the software's MIT license. API access and data have separate terms.
https://developer.themoviedb.org/docs/faq
https://www.themoviedb.org/about/logos-attribution`
)

// The Dockerfile rejects any copied library that is not covered here.
var containerComponents = []string{
	"PostgreSQL (pg_dump, pg_restore, libpq)",
	"OpenSSL (libcrypto, libssl)",
	"LZ4 (liblz4)",
	"Zstandard (libzstd)",
	"zlib (libz)",
	"musl (ld-musl)",
}

type snapshots map[string]struct {
	File, SHA256, Builder string
}

func readJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, value); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func (s snapshots) checkBuilder(dockerfile string) error {
	var builders []string
	for line := range strings.SplitSeq(dockerfile, "\n") {
		if strings.HasPrefix(line, "FROM --platform=$BUILDPLATFORM golang:") {
			builders = append(builders, strings.Fields(line)[2])
		}
	}
	if len(builders) != 1 || builders[0] != s[certificate].Builder {
		return errors.New("review certificate-bundle source and notices for the changed builder")
	}
	return nil
}

func readText(path, checksum string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if checksum != "" && fmt.Sprintf("%x", sha256.Sum256(data)) != checksum {
		return "", fmt.Errorf("upstream license snapshot changed: %s", path)
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("invalid UTF-8 in %s", path)
	}
	return strings.TrimSpace(strings.ReplaceAll(string(data), "\r\n", "\n")), nil
}

func (s snapshots) text(name string) (string, error) {
	entry, ok := s[name]
	if !ok || entry.SHA256 == "" || !filepath.IsLocal(entry.File) {
		return "", fmt.Errorf("review missing license files: %s", name)
	}
	return readText(filepath.Join("licenses", entry.File), entry.SHA256)
}

func (s snapshots) license(dir, name string) (string, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var parts []string
	for _, file := range files {
		base, _, _ := strings.Cut(strings.ToLower(file.Name()), ".")
		switch base {
		case "license", "licence", "copying", "notice":
			if file.IsDir() {
				continue
			}
			text, err := readText(filepath.Join(dir, file.Name()), "")
			if err != nil {
				return "", err
			}
			parts = append(parts, text)
		}
	}
	if len(parts) == 0 {
		return s.text(name)
	}
	return strings.Join(parts, "\n\n"), nil
}

// Sort before grouping so both the names in a block and the blocks themselves
// follow the first dependency name, independent of filesystem or map order.
func (s snapshots) section(title string, dirs map[string]string) (string, error) {
	names := map[string][]string{}
	var order []string
	for _, name := range slices.Sorted(maps.Keys(dirs)) {
		text, err := s.license(dirs[name], name)
		if err != nil {
			return "", err
		}
		if _, ok := names[text]; !ok {
			order = append(order, text)
		}
		names[text] = append(names[text], name)
	}
	blocks := []string{title, strings.Repeat("=", len(title))}
	for _, text := range order {
		blocks = append(blocks, "\n"+strings.Join(names[text], "\n"), text)
	}
	return strings.Join(blocks, "\n\n"), nil
}

func modules() (map[string]string, string, error) {
	version, err := exec.Command("go", "list", "-m", "-f", "{{.GoVersion}}").Output()
	if err != nil {
		return nil, "", err
	}
	goCmd := func(args ...string) ([]byte, error) {
		cmd := exec.Command("go", args...)
		cmd.Env = append(os.Environ(), "GOTOOLCHAIN=go"+strings.TrimSpace(string(version)))
		cmd.Stderr = os.Stderr
		return cmd.Output()
	}
	output, err := goCmd("env", "GOROOT")
	if err != nil {
		return nil, "", err
	}
	goroot := strings.TrimSpace(string(output))
	// Some package managers move the license files out of the host GOROOT. The
	// distribution published by Go, which CI uses, always has them.
	if _, err := os.Stat(filepath.Join(goroot, "LICENSE")); errors.Is(err, os.ErrNotExist) {
		output, err := goCmd("mod", "download", "-json", fmt.Sprintf("golang.org/toolchain@v0.0.1-go%s.%s-%s", strings.TrimSpace(string(version)), runtime.GOOS, runtime.GOARCH))
		if err != nil {
			return nil, "", err
		}
		var published struct{ Dir string }
		if err := json.Unmarshal(output, &published); err != nil {
			return nil, "", err
		}
		goroot = published.Dir
	}
	data, err := goCmd("list", "-deps", "-json=Module", "-tags", "production", "./cmd/aiosources")
	if err != nil {
		return nil, "", err
	}
	type module struct {
		Main               bool
		Path, Version, Dir string
		Replace            *module
	}
	dirs := map[string]string{}
	dec := json.NewDecoder(bytes.NewReader(data))
	for dec.More() {
		var pkg struct{ Module *module }
		if err := dec.Decode(&pkg); err != nil {
			return nil, "", err
		}
		m := pkg.Module
		if m == nil || m.Main {
			continue
		}
		if m.Version == "" {
			m.Version = "local"
		}
		dir := m.Dir
		if m.Replace != nil {
			dir = m.Replace.Dir
		}
		dirs[m.Path+" "+m.Version] = dir
	}
	return dirs, goroot, nil
}

func frontend() (map[string]string, error) {
	var lock struct {
		Packages map[string]struct{ Dev, Optional bool }
	}
	if err := readJSON("web/package-lock.json", &lock); err != nil {
		return nil, err
	}
	dirs := map[string]string{}
	for _, path := range slices.Sorted(maps.Keys(lock.Packages)) {
		entry := lock.Packages[path]
		// Vite's preload helpers and Tailwind's reset styles ship in the bundle.
		emitted := strings.HasSuffix(path, "node_modules/vite") || strings.HasSuffix(path, "node_modules/tailwindcss")
		if path == "" || entry.Dev && !emitted {
			continue
		}
		dir := filepath.Join("web", path)
		var pkg struct{ Name, Version string }
		if err := readJSON(filepath.Join(dir, "package.json"), &pkg); err != nil {
			if entry.Optional && errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("install locked dependencies: %w", err)
		}
		if pkg.Name == "" || pkg.Version == "" {
			return nil, fmt.Errorf("missing package metadata: %s", dir)
		}
		dirs[pkg.Name+" "+pkg.Version] = dir
	}
	return dirs, nil
}

func generate(check bool) error {
	var s snapshots
	if err := readJSON("licenses/upstream.json", &s); err != nil {
		return err
	}
	dockerfile, err := os.ReadFile("Dockerfile")
	if err != nil {
		return err
	}
	if err := s.checkBuilder(string(dockerfile)); err != nil {
		return err
	}
	mods, goroot, err := modules()
	if err != nil {
		return err
	}
	packages, err := frontend()
	if err != nil {
		return err
	}
	if len(mods) == 0 || len(packages) == 0 {
		return errors.New("refusing to write notices for an empty dependency list")
	}
	license, err := readText("LICENSE", "")
	if err != nil {
		return err
	}
	ingestLicense, err := s.text("Ingest")
	if err != nil {
		return err
	}
	standard, err := readText(filepath.Join(goroot, "LICENSE"), "")
	if err != nil {
		return err
	}
	patents, err := readText(filepath.Join(goroot, "PATENTS"), "")
	if err != nil {
		return err
	}
	goSection, err := s.section("Go runtime modules", mods)
	if err != nil {
		return err
	}
	webSection, err := s.section("Frontend libraries, fonts and emitted build helpers", packages)
	if err != nil {
		return err
	}
	containerSection := `Container image components

==========================

The container image copies these unmodified programs and libraries from Alpine Linux packages.`
	for _, name := range containerComponents {
		text, err := s.text(name)
		if err != nil {
			return err
		}
		containerSection += "\n\n\n" + name + "\n\n" + text
	}
	certs, err := s.text(certificate)
	if err != nil {
		return err
	}
	blocks := []string{
		"AIOSources — licenses and third-party notices",
		"Generated by go run ./cmd/gennotices from locked runtime dependencies.\n" +
			"Original notices are reproduced below; third-party components retain their licenses.",
		"AIOSources\n\n" + license, ingest + "\n\n" + ingestLicense, attribution,
		"Go standard library\n\n" + standard, patents,
		goSection, webSection, containerSection, certs,
	}
	var out strings.Builder
	for line := range strings.SplitSeq(strings.Join(blocks, "\n\n"), "\n") {
		out.WriteString(strings.TrimRightFunc(line, unicode.IsSpace))
		out.WriteByte('\n')
	}
	if check {
		current, err := os.ReadFile(destination)
		if err != nil {
			return err
		}
		if string(current) != out.String() {
			return errors.New("third-party notices are out of date. Run make generate")
		}
		return nil
	}
	if err := os.WriteFile(destination, []byte(out.String()), 0644); err != nil {
		return err
	}
	fmt.Printf("Bundled notices: %d Go modules; %d frontend packages\n", len(mods), len(packages))
	return nil
}

func main() {
	check := flag.Bool("check", false, "verify bundled notices without overwriting them")
	flag.Parse()
	if err := generate(*check); err != nil {
		log.Fatal(err)
	}
}
