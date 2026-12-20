package software

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

const maxWinGetManifestBytes = 256 * 1024

// WinGetStats summarizes a streamed microsoft/winget-pkgs tar.gz import.
type WinGetStats struct {
	ManifestsRead   int64
	PackagesEmitted int64
	SkippedFiles    int64
}

type wingetYAML struct {
	PackageIdentifier string   `yaml:"PackageIdentifier"`
	PackageVersion    string   `yaml:"PackageVersion"`
	PackageLocale     string   `yaml:"PackageLocale"`
	DefaultLocale     string   `yaml:"DefaultLocale"`
	ManifestType      string   `yaml:"ManifestType"`
	PackageName       string   `yaml:"PackageName"`
	Publisher         string   `yaml:"Publisher"`
	ShortDescription  string   `yaml:"ShortDescription"`
	Tags              []string `yaml:"Tags"`
	Monikers          []string `yaml:"Monikers"`
	Moniker           string   `yaml:"Moniker"`
	License           string   `yaml:"License"`
	PackageURL        string   `yaml:"PackageUrl"`
	// Security: Icons / IconUrl are intentionally omitted and never parsed or stored.
}

type wingetPkgState struct {
	pkgDir        string
	pkgID         string
	bestVersion   string
	defaultLocale string
	primary       *wingetYAML
	fallback      *wingetYAML
	aliases       []string
	languages     []string
}

func (p *wingetPkgState) resetVersion(version string) {
	p.bestVersion = version
	p.defaultLocale = ""
	p.primary = nil
	p.fallback = nil
	p.aliases = nil
	p.languages = nil
}

func (p *wingetPkgState) addManifest(m wingetYAML, pathLocale string) {
	if id := WinGetID(m.PackageIdentifier); id != "" {
		p.pkgID = id
	}
	loc := strings.TrimSpace(m.PackageLocale)
	if loc == "" {
		loc = pathLocale
	}
	if loc != "" && len(loc) <= 16 && !slices.Contains(p.languages, loc) && len(p.languages) < 16 {
		p.languages = append(p.languages, loc)
	}
	if name := strings.TrimSpace(m.PackageName); name != "" && !slices.Contains(p.aliases, name) && len(p.aliases) < 16 {
		p.aliases = append(p.aliases, name)
	}
	for _, mon := range m.Monikers {
		mon = strings.TrimSpace(mon)
		if mon != "" && !slices.Contains(p.aliases, mon) && len(p.aliases) < 16 {
			p.aliases = append(p.aliases, mon)
		}
	}
	if mon := strings.TrimSpace(m.Moniker); mon != "" && !slices.Contains(p.aliases, mon) && len(p.aliases) < 16 {
		p.aliases = append(p.aliases, mon)
	}

	mType := strings.ToLower(strings.TrimSpace(m.ManifestType))
	if mType == "version" {
		if dl := strings.TrimSpace(m.DefaultLocale); dl != "" {
			p.defaultLocale = dl
		}
		return
	}
	copyM := m
	switch {
	case mType == "singleton" || mType == "defaultlocale":
		p.primary = &copyM
	case p.defaultLocale != "" && strings.EqualFold(loc, p.defaultLocale):
		p.primary = &copyM
	case p.primary == nil && strings.EqualFold(loc, "en-us"):
		p.primary = &copyM
	case p.fallback == nil && strings.TrimSpace(m.PackageName) != "":
		p.fallback = &copyM
	}
}

func (p *wingetPkgState) finalize() (SourceEntry, bool) {
	chosen := p.primary
	if chosen == nil {
		chosen = p.fallback
	}
	if chosen == nil {
		return SourceEntry{}, false
	}
	id := WinGetID(p.pkgID)
	if id == "" {
		id = WinGetID(chosen.PackageIdentifier)
	}
	if id == "" {
		return SourceEntry{}, false
	}
	name := strings.TrimSpace(chosen.PackageName)
	if name == "" {
		if _, tail, ok := strings.Cut(id, "."); ok {
			name = strings.ReplaceAll(tail, ".", " ")
		}
	}
	if name == "" {
		return SourceEntry{}, false
	}
	vendor := strings.TrimSpace(chosen.Publisher)
	if vendor == "" {
		if head, _, ok := strings.Cut(id, "."); ok {
			vendor = head
		}
	}
	aliases := make([]string, 0, len(p.aliases)+2)
	for _, a := range p.aliases {
		if a != "" && !strings.EqualFold(a, name) && !slices.Contains(aliases, a) {
			aliases = append(aliases, a)
		}
	}
	tags := make([]string, 0, len(chosen.Tags))
	for _, t := range chosen.Tags {
		t = strings.ToLower(strings.TrimSpace(t))
		if t != "" && len(t) <= 64 && !slices.Contains(tags, t) && len(tags) < 16 {
			tags = append(tags, t)
		}
	}
	slices.Sort(tags)
	langs := make([]string, 0, len(p.languages))
	for _, l := range p.languages {
		base, _, _ := strings.Cut(strings.ToLower(l), "-")
		if base != "" && len(base) <= 3 && !slices.Contains(langs, base) {
			langs = append(langs, base)
		}
	}
	slices.Sort(langs)

	version := strings.TrimSpace(chosen.PackageVersion)
	if version == "" {
		version = p.bestVersion
	}
	desc := strings.TrimSpace(chosen.ShortDescription)
	if len(desc) > 1000 {
		desc = desc[:1000]
	}
	lic := strings.TrimSpace(chosen.License)
	if len(lic) > 128 {
		lic = lic[:128]
	}

	return sanitizeSourceEntry(SourceEntry{
		Source:        "winget",
		ExternalID:    id,
		Part:          "a",
		Name:          name,
		Vendor:        vendor,
		VendorNorm:    VendorNorm(vendor),
		ProductNorm:   ProductNorm(name, vendor),
		Description:   desc,
		License:       lic,
		LatestVersion: version,
		HomepageKey:   CanonicalHomepageKey(chosen.PackageURL),
		Platforms:     []string{"windows"},
		Tags:          tags,
		Languages:     langs,
		Aliases:       aliases,
		IsPlugin:      false,
	}), true
}

// StreamWinGetArchive streams the microsoft/winget-pkgs tar.gz archive in
// constant memory per package, keeping only the latest version's version/
// defaultLocale/locale/singleton manifests and skipping .installer.yaml files.
func StreamWinGetArchive(ctx context.Context, r io.Reader, batchSize int, emit func([]SourceEntry) error) (WinGetStats, error) {
	if batchSize <= 0 {
		batchSize = 500
	}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return WinGetStats{}, fmt.Errorf("open winget gzip archive: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	var stats WinGetStats
	var cur *wingetPkgState
	batchMap := make(map[string]SourceEntry, min(batchSize, 1024))

	flushBatch := func() error {
		if len(batchMap) == 0 {
			return nil
		}
		batch := make([]SourceEntry, 0, len(batchMap))
		for _, e := range batchMap {
			batch = append(batch, e)
		}
		clear(batchMap)
		if err := emit(batch); err != nil {
			return err
		}
		stats.PackagesEmitted += int64(len(batch))
		return nil
	}

	commitCurrent := func() error {
		if cur == nil {
			return nil
		}
		if entry, ok := cur.finalize(); ok {
			if existing, dup := batchMap[entry.ExternalID]; !dup || CompareVersions(entry.LatestVersion, existing.LatestVersion) >= 0 {
				batchMap[entry.ExternalID] = entry
			}
		}
		cur = nil
		if len(batchMap) >= batchSize {
			return flushBatch()
		}
		return nil
	}

	for {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return stats, fmt.Errorf("read winget tar header: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		pkgDir, version, pkgID, pathLocale, ok := parseWinGetTarPath(hdr.Name)
		if !ok {
			stats.SkippedFiles++
			continue
		}
		if cur == nil || cur.pkgDir != pkgDir {
			if err := commitCurrent(); err != nil {
				return stats, err
			}
			cur = &wingetPkgState{
				pkgDir:      pkgDir,
				pkgID:       pkgID,
				bestVersion: version,
			}
		} else {
			cmp := CompareVersions(version, cur.bestVersion)
			if cmp < 0 {
				// Older version than already buffered: skip YAML decoding completely.
				stats.SkippedFiles++
				continue
			}
			if cmp > 0 {
				cur.resetVersion(version)
			}
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxWinGetManifestBytes+1))
		if err != nil {
			return stats, fmt.Errorf("read winget manifest %s: %w", hdr.Name, err)
		}
		if len(data) > maxWinGetManifestBytes {
			stats.SkippedFiles++
			continue
		}
		var doc wingetYAML
		if err := yaml.Unmarshal(data, &doc); err != nil {
			stats.SkippedFiles++
			continue
		}
		stats.ManifestsRead++
		cur.addManifest(doc, pathLocale)
	}
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return stats, fmt.Errorf("verify WinGet gzip archive: %w", err)
	}
	if err := commitCurrent(); err != nil {
		return stats, err
	}
	if err := flushBatch(); err != nil {
		return stats, err
	}
	if stats.PackagesEmitted == 0 {
		return stats, errors.New("WinGet archive contains no usable packages")
	}
	return stats, nil
}

// parseWinGetTarPath parses paths of the form:
//
//	winget-pkgs-master/manifests/<bucket>/<Publisher>/<Pkg...>/<Version>/<PackageIdentifier>[.locale.<lang>].yaml
//
// Installer manifests (*.installer.yaml) and non-manifest files return ok=false.
func parseWinGetTarPath(tarPath string) (pkgDir, version, pkgID, locale string, ok bool) {
	cleaned := path.Clean(strings.ReplaceAll(tarPath, "\\", "/"))
	idx := strings.Index(cleaned, "manifests/")
	if idx < 0 {
		return "", "", "", "", false
	}
	rel := cleaned[idx+len("manifests/"):]
	parts := strings.Split(rel, "/")
	// Minimum: <bucket>/<Publisher>/<Package>/<Version>/<file.yaml> => 5 segments.
	if len(parts) < 5 {
		return "", "", "", "", false
	}
	file := parts[len(parts)-1]
	lowFile := strings.ToLower(file)
	if (!strings.HasSuffix(lowFile, ".yaml") && !strings.HasSuffix(lowFile, ".yml")) ||
		strings.HasSuffix(lowFile, ".installer.yaml") ||
		strings.HasSuffix(lowFile, ".installer.yml") {
		return "", "", "", "", false
	}
	stem := file[:strings.LastIndex(file, ".")]
	if locIdx := strings.Index(strings.ToLower(stem), ".locale."); locIdx > 0 {
		pkgID = stem[:locIdx]
		locale = stem[locIdx+len(".locale."):]
	} else {
		pkgID = stem
	}
	if WinGetID(pkgID) == "" {
		return "", "", "", "", false
	}
	version = parts[len(parts)-2]
	pkgDir = strings.Join(parts[:len(parts)-2], "/")
	return pkgDir, version, pkgID, locale, true
}
