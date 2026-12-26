package software

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
)

// defaultSelection matches the settings of a new installation.
func defaultSelection() ImportSelection {
	return SelectionFromConfig(model.AIOConfig{SoftwareIncludeNVD: true, SoftwareExcludePlugins: true, SoftwareIncludeIcons: true})
}

func TestIdentifiersAndCPEParsing(t *testing.T) {
	c, ok := ParseCPE23(`cpe:2.3:a:example:pixelweave:26.0:*:*:*:*:windows:x64:*`)
	if !ok {
		t.Fatal("expected valid CPE 2.3")
	}
	if c.CanonicalID() != "cpe:2.3:a:example:pixelweave" {
		t.Fatalf("unexpected canonical CPE: %q", c.CanonicalID())
	}
	if plats := PlatformsFromCPE(c, "Example Pixelweave 26.0 for Windows"); !slices.Equal(plats, []string{"windows"}) {
		t.Fatalf("unexpected platforms: %v", plats)
	}
	if title := CleanCPETitle("Example Pixelweave 26.0 for Windows", c.Vendor, c.Product); title != "Example Pixelweave" {
		t.Fatalf("unexpected cleaned CPE title: %q", title)
	}

	// Escaped colons in CPE 2.3 must not shift fields.
	esc, ok := ParseCPE23(`cpe:2.3:a:vendor\:inc:my\:app:1.2.3:*:*:*:*:macos:*:*`)
	if !ok || esc.Vendor != "vendorinc" && esc.Product != "myapp" {
		t.Fatalf("unexpected escaped CPE parse: ok=%v %+v", ok, esc)
	}
	if esc.TargetSW != "macos" {
		t.Fatalf("expected target_sw=macos after escaped colons, got %q", esc.TargetSW)
	}

	// Hardware and web plugins / developer libraries filtering.
	wpPlugin, _ := ParseCPE23(`cpe:2.3:a:yoast:yoast_seo:22.0:*:*:*:*:wordpress:*:*`)
	if !IsPluginOrLibrary(wpPlugin, "Yoast SEO 22.0 for WordPress", nil) {
		t.Fatal("expected WordPress plugin to be classified as plugin")
	}
	wpCore, _ := ParseCPE23(`cpe:2.3:a:wordpress:wordpress:6.6:*:*:*:*:*:*:*`)
	if IsPluginOrLibrary(wpCore, "WordPress 6.6", nil) {
		t.Fatal("expected WordPress core itself NOT to be filtered as plugin")
	}
	npmLib, _ := ParseCPE23(`cpe:2.3:a:lodash:lodash:4.17.21:*:*:*:*:node.js:*:*`)
	if !IsPluginOrLibrary(npmLib, "Lodash 4.17.21 for Node.js", nil) {
		t.Fatal("expected Node.js library to be classified as library")
	}
	fw, _ := ParseCPE23(`cpe:2.3:o:netgear:r7000_firmware:1.0.9:*:*:*:*:*:*:*`)
	if !IsPluginOrLibrary(fw, "Netgear R7000 Firmware 1.0.9", nil) {
		t.Fatal("expected firmware to be excluded by ExcludePlugins")
	}
	osCPE, _ := ParseCPE23(`cpe:2.3:o:canonical:ubuntu_linux:24.04:*:*:*:*:*:*:*`)
	if IsPluginOrLibrary(osCPE, "Canonical Ubuntu Linux 24.04", nil) {
		t.Fatal("expected Ubuntu OS NOT to be filtered as plugin/firmware")
	}
	if plats := PlatformsFromCPE(osCPE, "Canonical Ubuntu Linux 24.04"); !slices.Equal(plats, []string{"linux"}) {
		t.Fatalf("expected linux platform for Ubuntu OS, got %v", plats)
	}

	// Homepage normalization & multi-product host exclusion.
	if got := CanonicalHomepageKey("https://www.videolan.org/vlc/"); got != "host:videolan.org" {
		t.Fatalf("unexpected homepage key: %q", got)
	}
	if got := CanonicalHomepageKey("https://github.com/OBSProject/obs-studio/releases"); got != "repo:github.com/obsproject/obs-studio" {
		t.Fatalf("unexpected repo homepage key: %q", got)
	}
	if got := CanonicalHomepageKey("https://sourceforge.net/projects/sevenzip/"); got != "repo:sourceforge.net/sevenzip" {
		t.Fatalf("unexpected sourceforge homepage key: %q", got)
	}
	if got := CanonicalHomepageKey("https://www.microsoft.com/products/example"); got != "" {
		t.Fatalf("expected multi-product vendor host microsoft.com to return empty key, got %q", got)
	}
	if got := CanonicalHomepageKey("https://github.com/microsoft"); got != "" {
		t.Fatalf("expected org-only github URL to return empty key, got %q", got)
	}

	// Natural version comparison.
	if CompareVersions("1.10.0", "1.9.8") <= 0 {
		t.Fatal("expected 1.10.0 > 1.9.8")
	}
	if CompareVersions("2.0.0", "2.0.0-beta.1") <= 0 {
		t.Fatal("expected stable 2.0.0 > prerelease 2.0.0-beta.1")
	}
	if ValidIconRef("caskflow:visual-studio-code") != "caskflow:visual-studio-code" ||
		ValidIconRef("winget:"+strings.Repeat("a", 64)+".ico") != "winget:"+strings.Repeat("a", 64)+".ico" ||
		ValidIconRef("visual-studio-code") != "" ||
		ValidIconRef("wikidata:a/ab/Icon.svg/250px-Icon.svg.png") != "wikidata:a/ab/Icon.svg/250px-Icon.svg.png" ||
		ValidIconRef("wikidata:a/ab/../250px-Icon.svg.png") != "" ||
		ValidIconRef("caskflow:../etc/passwd") != "" {
		t.Fatal("unexpected ValidIconRef validation behavior")
	}
}

func buildTarGz(t *testing.T, files map[string]string) ([]byte, string, string) {
	t.Helper()
	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		body := []byte(files[name])
		hdr := &tar.Header{
			Name:     name,
			Mode:     0o644,
			Size:     int64(len(body)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	tarSum := sha256.Sum256(tarBuf.Bytes())

	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	if _, err := gw.Write(tarBuf.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	gzSum := sha256.Sum256(gzBuf.Bytes())
	return gzBuf.Bytes(), hex.EncodeToString(tarSum[:]), hex.EncodeToString(gzSum[:])
}

func TestStreamImportersAndMeta(t *testing.T) {
	metaText := "lastModifiedDate:2026-11-20T05:00:01-05:00\nsize:12345\ngzSize:456\nsha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n"
	meta, err := ParseNVDMeta(strings.NewReader(metaText))
	if err != nil {
		t.Fatalf("ParseNVDMeta failed: %v", err)
	}
	if meta.LastModifiedAt == nil || meta.SHA256 != "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" {
		t.Fatalf("unexpected meta: %+v", meta)
	}

	nvdChunk := `{
		"resultsPerPage": 5,
		"startIndex": 0,
		"totalResults": 5,
		"products": [
			{"cpe": {"deprecated": false, "cpeName": "cpe:2.3:a:videolan:vlc_media_player:3.0.20:*:*:*:*:windows:*:*", "lastModified": "2026-11-18T10:00:00.000", "titles": [{"title": "VideoLAN VLC Media Player 3.0.20", "lang": "en"}], "refs": [{"ref": "https://www.videolan.org/vlc/", "type": "Product"}]}},
			{"cpe": {"deprecated": false, "cpeName": "cpe:2.3:a:videolan:vlc_media_player:3.0.21:*:*:*:*:linux:*:*", "lastModified": "2026-11-19T10:00:00.000", "titles": [{"title": "VideoLAN VLC Media Player 3.0.21", "lang": "en"}]}},
			{"cpe": {"deprecated": true,  "cpeName": "cpe:2.3:a:old:deprecated_app:1.0:*:*:*:*:*:*:*", "lastModified": "2020-01-01T00:00:00.000"}},
			{"cpe": {"deprecated": false, "cpeName": "cpe:2.3:h:acme:router_x1:1.0:*:*:*:*:*:*:*", "lastModified": "2026-11-19T10:00:00.000"}},
			{"cpe": {"deprecated": false, "cpeName": "unreadable", "lastModified": "2026-11-19T10:00:00.000"}}
		]
	}`
	nvdBytes, tarSHA, _ := buildTarGz(t, map[string]string{
		"nvdcpe-2.0-chunks/nvdcpe-2.0-chunk-00001.json": nvdChunk,
	})
	var nvdEntries []SourceEntry
	nvdStats, err := StreamNVDDump(context.Background(), bytes.NewReader(nvdBytes), tarSHA, 10, func(batch []SourceEntry) error {
		nvdEntries = append(nvdEntries, batch...)
		return nil
	})
	if err != nil {
		t.Fatalf("StreamNVDDump failed: %v", err)
	}
	if nvdStats.SkippedDeprecated != 1 || nvdStats.SkippedHardware != 1 || nvdStats.InvalidProducts != 1 || len(nvdEntries) != 1 {
		t.Fatalf("unexpected NVD stats=%+v entries=%+v", nvdStats, nvdEntries)
	}
	if nvdEntries[0].LatestVersion != "3.0.21" || !slices.Equal(nvdEntries[0].Platforms, []string{"linux", "windows"}) {
		t.Fatalf("unexpected aggregated NVD entry: %+v", nvdEntries[0])
	}
	if _, err := StreamNVDDump(context.Background(), bytes.NewReader(nvdBytes), strings.Repeat("a", 64), 10, func([]SourceEntry) error { return nil }); !errors.Is(err, ErrNVDChecksumMismatch) {
		t.Fatalf("expected ErrNVDChecksumMismatch, got %v", err)
	}

	// Real NIST nvdcpe-2.0.meta publishes the SHA-256 of the concatenated
	// uncompressed JSON chunk payloads (including trailing newlines), not the tar
	// wrapper bytes. Verify multi-chunk content SHA-256 and NUL sanitization.
	chunk1 := `{"products":[{"cpe":{"deprecated":false,"cpeName":"cpe:2.3:a:videolan:vlc_media_player:3.0.21:*:*:*:*:linux:*:*","lastModified":"2026-11-19T10:00:00.000","titles":[{"title":"VLC\u0000 Media Player 3.0.21","lang":"en"}]}}]}` + "\n"
	chunk2 := `{"products":[{"cpe":{"deprecated":false,"cpeName":"cpe:2.3:a:blender:blender:4.2.0:*:*:*:*:linux:*:*","lastModified":"2026-11-20T10:00:00.000","titles":[{"title":"Blender 4.2.0","lang":"en"}]}}]}` + "\n"
	contentHash := sha256.Sum256([]byte(chunk1 + chunk2))
	contentSHA := hex.EncodeToString(contentHash[:])
	multiBytes, multiTarSHA, multiGzSHA := buildTarGz(t, map[string]string{
		"nvdcpe-2.0-chunks/nvdcpe-2.0-chunk-00001.json": chunk1,
		"nvdcpe-2.0-chunks/nvdcpe-2.0-chunk-00002.json": chunk2,
	})
	if contentSHA == multiTarSHA || contentSHA == multiGzSHA {
		t.Fatal("expected content SHA-256 to differ from tar and gzip digests")
	}
	var multiEntries []SourceEntry
	multiStats, err := StreamNVDDump(context.Background(), bytes.NewReader(multiBytes), contentSHA, 10, func(batch []SourceEntry) error {
		multiEntries = append(multiEntries, batch...)
		return nil
	})
	if err != nil {
		t.Fatalf("StreamNVDDump rejected real NIST content SHA-256: %v", err)
	}
	if multiStats.ContentSHA256 != contentSHA || len(multiEntries) != 2 {
		t.Fatalf("unexpected multi-chunk stats=%+v entries=%+v", multiStats, multiEntries)
	}
	for _, entry := range multiEntries {
		if strings.ContainsRune(entry.Name, 0) {
			t.Fatalf("NUL byte leaked into sanitized software entry: %q", entry.Name)
		}
	}

	// WinGet streaming: keeps only latest version, ignores .installer.yaml and IconUrl.
	wingetBytes, _, _ := buildTarGz(t, map[string]string{
		"winget-pkgs-master/manifests/v/VideoLAN/VLC/3.0.20/VideoLAN.VLC.locale.en-US.yaml": "PackageIdentifier: VideoLAN.VLC\nPackageVersion: 3.0.20\nPackageLocale: en-US\nPublisher: VideoLAN\nPackageName: VLC media player\nShortDescription: Old description\nManifestType: defaultLocale\n",
		"winget-pkgs-master/manifests/v/VideoLAN/VLC/3.0.21/VideoLAN.VLC.yaml":              "PackageIdentifier: VideoLAN.VLC\nPackageVersion: 3.0.21\nDefaultLocale: en-US\nManifestType: version\n",
		"winget-pkgs-master/manifests/v/VideoLAN/VLC/3.0.21/VideoLAN.VLC.installer.yaml":    "PackageIdentifier: VideoLAN.VLC\nInstallers: []\nManifestType: installer\n",
		"winget-pkgs-master/manifests/v/VideoLAN/VLC/3.0.21/VideoLAN.VLC.locale.en-US.yaml": "PackageIdentifier: VideoLAN.VLC\nPackageVersion: 3.0.21\nPackageLocale: en-US\nPublisher: VideoLAN\nPackageName: VLC media player\nShortDescription: Free and open source cross-platform multimedia player.\nLicense: GPL-2.0\nPackageUrl: https://www.videolan.org/vlc/\nMonikers:\n  - vlc\nTags:\n  - media\n  - video\nIcons:\n  - IconUrl: https://evil.example/icon.png\nManifestType: defaultLocale\n",
		"winget-pkgs-master/manifests/v/VideoLAN/VLC/3.0.21/VideoLAN.VLC.locale.xx-XX.yaml": "PackageIdentifier: [unreadable\n",
		"winget-pkgs-master/manifests/v/VideoLAN/VLC/3.0.21/VideoLAN.VLC.locale.fr-FR.yaml": "PackageIdentifier: VideoLAN.VLC\nPackageVersion: 3.0.21\nPackageLocale: fr-FR\nPackageName: Lecteur multimédia VLC\nManifestType: locale\n",
	})
	var wingetEntries []SourceEntry
	wgStats, err := StreamWinGetArchive(context.Background(), bytes.NewReader(wingetBytes), 10, func(batch []SourceEntry) error {
		wingetEntries = append(wingetEntries, batch...)
		return nil
	})
	if err != nil {
		t.Fatalf("StreamWinGetArchive failed: %v", err)
	}
	if len(wingetEntries) != 1 || wgStats.PackagesEmitted != 1 || wgStats.InvalidManifests != 1 {
		t.Fatalf("unexpected winget result: stats=%+v entries=%+v", wgStats, wingetEntries)
	}
	if wingetEntries[0].LatestVersion != "3.0.21" || wingetEntries[0].License != "GPL-2.0" || !slices.Contains(wingetEntries[0].Aliases, "Lecteur multimédia VLC") {
		t.Fatalf("unexpected winget entry: %+v", wingetEntries[0])
	}

	// Homebrew Cask streaming: ignores disabled=true.
	brewJSON := `[
		{"token":"vlc","old_tokens":["vlc-old"],"name":["VLC media player","VLC"],"desc":"Multimedia player","homepage":"https://www.videolan.org/vlc/","version":"3.0.21","languages":["en","fr"],"disabled":false},
		{"token":"dead-app","name":["Dead App"],"desc":"Removed","homepage":"https://dead.example","version":"1.0","disabled":true},
		{"token":"not a token","name":["Unusable"],"version":"1.0","disabled":false}
	]`
	var brewEntries []SourceEntry
	brewStats, err := StreamHomebrewCasks(context.Background(), strings.NewReader(brewJSON), 10, func(batch []SourceEntry) error {
		brewEntries = append(brewEntries, batch...)
		return nil
	})
	if err != nil || brewStats.SkippedDisabled != 1 || brewStats.InvalidCasks != 1 || len(brewEntries) != 1 {
		t.Fatalf("unexpected homebrew result: err=%v stats=%+v entries=%+v", err, brewStats, brewEntries)
	}

	// CaskFlow icons parsing.
	iconsJSON := `{
		"version": 1,
		"hashes": {
			"vlc": "6187299a4a96a3fae3e6b8e9da47e60d03321aa8",
			"../evil": "6187299a4a96a3fae3e6b8e9da47e60d03321aa8"
		}
	}`
	icons, skippedIcons, err := ParseCaskFlowIcons(strings.NewReader(iconsJSON))
	if err != nil || len(icons) != 1 || skippedIcons != 1 || icons[0].IconRef != "caskflow:vlc" {
		t.Fatalf("unexpected icons parse: err=%v skipped=%d icons=%+v", err, skippedIcons, icons)
	}

	// Cross-source merge across WinGet + Homebrew + NVD + CaskFlow icons.
	allEntries := append(append(nvdEntries, wingetEntries...), brewEntries...)
	merged, mStats := MergeCatalog(allEntries, icons, defaultSelection())
	if len(merged) != 1 || mStats.IconsMatched != 1 {
		t.Fatalf("expected 1 merged VLC entry with 1 icon, got len=%d stats=%+v merged=%+v", len(merged), mStats, merged)
	}
	vlc := merged[0]
	if vlc.SoftwareKey != "winget:videolan.vlc" {
		t.Fatalf("unexpected canonical software_key: %q", vlc.SoftwareKey)
	}
	if vlc.Info.WinGetID != "VideoLAN.VLC" || vlc.Info.HomebrewCask != "vlc" || vlc.Info.NVDCPE != "cpe:2.3:a:videolan:vlc_media_player" {
		t.Fatalf("expected all 3 external IDs fused, got %+v", vlc.Info)
	}
	if !slices.Equal(vlc.Info.Platforms, []string{"linux", "macos", "windows"}) {
		t.Fatalf("expected platform union [linux macos windows], got %v", vlc.Info.Platforms)
	}
	if vlc.Info.Description != "Free and open source cross-platform multimedia player." {
		t.Fatalf("expected WinGet description priority, got %q", vlc.Info.Description)
	}
	if vlc.Info.IconRef != "caskflow:vlc" || !vlc.Info.HasIcon {
		t.Fatalf("expected CaskFlow icon ref 'caskflow:vlc', got %+v", vlc.Info)
	}
}

func TestMergeCatalogFiltersAndNoFalseMerges(t *testing.T) {
	entries := []SourceEntry{
		{
			Source: "nvd", ExternalID: "cpe:2.3:a:example:pixelweave", Part: "a",
			Name: "Example Pixelweave", Vendor: "Example", VendorNorm: "example", ProductNorm: "pixelweave",
			Platforms: []string{"windows", "macos"},
		},
		{
			Source: "nvd", ExternalID: "cpe:2.3:a:example:pageweave", Part: "a",
			Name: "Example Pageweave", Vendor: "Example", VendorNorm: "example", ProductNorm: "pageweave",
			Platforms: []string{"windows"},
		},
		{
			Source: "nvd", ExternalID: "cpe:2.3:a:yoast:yoast_seo", Part: "a",
			Name: "Yoast SEO", Vendor: "Yoast", VendorNorm: "yoast", ProductNorm: "yoast seo",
			IsPlugin: true,
		},
		{
			Source: "nvd", ExternalID: "cpe:2.3:o:canonical:ubuntu_linux", Part: "o",
			Name: "Ubuntu Linux", Vendor: "Canonical", VendorNorm: "canonical", ProductNorm: "ubuntu linux",
			Platforms: []string{"linux"},
		},
	}

	sel := defaultSelection()
	merged, stats := MergeCatalog(entries, nil, sel)
	if len(merged) != 2 || stats.Filtered != 2 {
		t.Fatalf("expected 2 entries (Pixelweave + Pageweave) and 2 filtered (plugin + OS), got len=%d stats=%+v", len(merged), stats)
	}

	sel.IncludeOS = true
	sel.Platforms = []string{"linux"}
	mergedLinux, _ := MergeCatalog(entries, nil, sel)
	if len(mergedLinux) != 1 || mergedLinux[0].Name != "Ubuntu Linux" {
		t.Fatalf("expected only Ubuntu Linux when IncludeOS=true and Platforms=[linux], got %+v", mergedLinux)
	}

	sel.IncludeNVD = false
	mergedNoNVD, _ := MergeCatalog(entries, nil, sel)
	if len(mergedNoNVD) != 0 {
		t.Fatalf("expected 0 entries when IncludeNVD=false, got %+v", mergedNoNVD)
	}
}

func TestMergeCatalogKeepsPackagesWithRegistrySigns(t *testing.T) {
	winget := func(id, name, vendor string) SourceEntry {
		return SourceEntry{Source: "winget", ExternalID: id, Name: name, Vendor: vendor, VendorNorm: VendorNorm(vendor), ProductNorm: ProductNorm(name, vendor)}
	}
	cask := func(token, name string) SourceEntry {
		return SourceEntry{Source: "homebrew", ExternalID: token, Name: name, ProductNorm: ProductNorm(name, "")}
	}
	nvd := func(vendor, product string) SourceEntry {
		cpe, ok := ParseCPE23("cpe:2.3:a:" + vendor + ":" + product)
		if !ok {
			t.Fatal("invalid example", vendor, product)
		}
		entry := newNVDAggregate(cpe).finalize()
		entry.IsPlugin = false
		return entry
	}
	merged, stats := MergeCatalog([]SourceEntry{
		winget("Sample++.Sample++", "Sample++", "Sample++ Team"),
		winget("Samplesoft.Runtime.2015+.x64", "Samplesoft Runtime 2015+", "Samplesoft"),
		cask("example-browser@beta", "Example Browser Beta"),
		cask("example-jdk@17", "Example JDK 17"),
		cask("example-browser", "Example Browser"),
		nvd("sample-plus-plus", `sample\+\+`),
		nvd("syntheticlab", `c\+\+_studio`),
	}, nil, defaultSelection())
	got := map[string]model.SoftwareInformation{}
	for _, item := range merged {
		if CanonicalSoftwareKey(item.SoftwareKey) != item.SoftwareKey {
			t.Error("invalid key", item.SoftwareKey)
		}
		got[item.SoftwareKey] = item.Info
	}
	for _, key := range []string{"winget:sample--.sample--", "winget:samplesoft.runtime.2015-.x64", "brew:example-browser-beta", "brew:example-jdk-17", "brew:example-browser", "cpe:a:syntheticlab:c--_studio"} {
		if _, ok := got[key]; !ok {
			t.Error("missing", key)
		}
	}
	if len(got) != 6 || stats.Skipped != 0 {
		t.Errorf("got %d packages, %+v: %v", len(got), stats, slices.Collect(maps.Keys(got)))
	}
	if info := got["winget:sample--.sample--"]; info.WinGetID != "Sample++.Sample++" || info.NVDCPE == "" {
		t.Errorf("the registry entries of one product were not merged: %+v", info)
	}
}

func TestSoftwareCatalogDistinguishesProductsOnTheSameWebsite(t *testing.T) {
	entries := []SourceEntry{
		{Source: "winget", ExternalID: "Example.PixelbayDesigner", Name: "Pixelbay Designer", VendorNorm: "example", ProductNorm: "pixelbay designer", HomepageKey: "host:pixelbay.example"},
		{Source: "winget", ExternalID: "Example.PixelbayPhoto", Name: "Pixelbay Photo", VendorNorm: "example", ProductNorm: "pixelbay photo", HomepageKey: "host:pixelbay.example"},
		{Source: "nvd", ExternalID: "cpe:2.3:a:example:pixelbay_photo", Name: "Pixelbay Photo", VendorNorm: "example", ProductNorm: "pixelbay photo", HomepageKey: "host:pixelbay.example"},
	}
	works, _ := MergeCatalog(entries, nil, defaultSelection())
	if len(works) != 2 || works[0].Info.NVDCPE != "" || works[1].Info.NVDCPE != entries[2].ExternalID {
		t.Fatalf("the wrong product absorbed the NVD identifier: %+v", works)
	}
}

func TestNVDRejectsIncompletePagination(t *testing.T) {
	for _, body := range []string{
		`{"resultsPerPage":0,"totalResults":0,"products":[]}`,
		`{"resultsPerPage":0,"startIndex":0,"totalResults":0}`,
		`{"resultsPerPage":10,"startIndex":0,"totalResults":10,"products":[]}`,
		`{"resultsPerPage":10,"startIndex":11,"totalResults":10,"products":[]}`,
		`{"resultsPerPage":0,"startIndex":0,"totalResults":0,"products":[]} trailing`,
	} {
		if _, err := ParseNVDAPIResponse(strings.NewReader(body)); err == nil {
			t.Fatalf("accepted invalid paginated response: %s", body)
		}
	}
	const lastPage = `{"resultsPerPage":2,"startIndex":2,"totalResults":3,"products":[{"cpe":{"cpeName":"cpe:2.3:h:example:device:*:*:*:*:*:*:*:*"}}]}`
	page, err := ParseNVDAPIResponse(strings.NewReader(lastPage))
	if err != nil || page.ProductCount != 1 || len(page.Entries) != 0 || page.SkippedHardware != 1 {
		t.Fatalf("pagination should count even filtered source records: %+v, %v", page, err)
	}
	const deprecatedPage = `{"resultsPerPage":1,"startIndex":0,"totalResults":1,"products":[{"cpe":{"deprecated":true,"cpeName":"cpe:2.3:a:example:app:1.2:*:*:*:*:*:*:*","lastModified":"2026-11-20T12:00:00.000"}}]}`
	page, err = ParseNVDAPIResponse(strings.NewReader(deprecatedPage))
	if err != nil || page.LatestDeprecation == nil || page.LatestDeprecation.Format(time.RFC3339) != "2026-11-20T12:00:00Z" || len(page.Entries) != 0 {
		t.Fatalf("deprecation must be distinguishable from a page of filtered records: %+v, %v", page, err)
	}
}

func TestParseRecordAndAntiCollision(t *testing.T) {
	// Year-bearing software must be captured as software and extract canonical title + variant.
	ps := ParseRecord(model.AIORecord{Title: "Example.Pixelweave.2025.v26.0.Multilingual.x64"})
	if ps.Kind != "pc" || ps.Title != "Example Pixelweave" || ps.Version != "26.0" || ps.Architecture != "x64" {
		t.Fatalf("unexpected Example Pixelweave parse: %+v", ps)
	}
	if !slices.Contains(ps.Readings, Reading{Title: "Example Pixelweave 2025"}) || !slices.Contains(ps.Tags, "Multilingual") {
		t.Fatalf("expected 2025 variant and Multilingual tag: %+v", ps)
	}

	// Audio plugin with AAX must NOT be captured by Books or Music, and MUST be captured by Software.
	pluginRec := model.AIORecord{Title: "ExampleAudio.Arc-Q.3.v3.24.VST3.AU.AAX.macOS"}
	if b := books.ParseRecord(pluginRec); b.Kind != "" {
		t.Fatalf("books parser falsely captured audio plugin: %+v", b)
	}
	if m := music.ParseRecord(pluginRec); m.Kind != "" {
		t.Fatalf("music parser falsely captured audio plugin: %+v", m)
	}
	plug := ParseRecord(pluginRec)
	if plug.Kind != "mac" || plug.Title != "ExampleAudio Arc-Q 3" || plug.Version != "3.24" || !slices.Equal(plug.Platforms, []string{"macos"}) {
		t.Fatalf("unexpected audio plugin parse: %+v", plug)
	}
	if !slices.Contains(plug.Tags, "VST3") || !slices.Contains(plug.Tags, "AU") || !slices.Contains(plug.Tags, "AAX") {
		t.Fatalf("expected VST3/AU/AAX tags: %+v", plug.Tags)
	}

	// Portable Windows app.
	vlc := ParseRecord(model.AIORecord{Title: "VLC.Media.Player.3.0.21.Win64.Portable"})
	if vlc.Kind != "pc" || vlc.Title != "VLC Media Player" || vlc.Version != "3.0.21" || !slices.Contains(vlc.Tags, "Portable") {
		t.Fatalf("unexpected VLC parse: %+v", vlc)
	}

	// OS ISO image.
	ubuntu := ParseRecord(model.AIORecord{
		Title:         "Ubuntu.24.04.1.LTS.Desktop.amd64.ISO",
		SoftwareHints: model.SoftwareHints{Categories: []int{4020}},
	})
	if ubuntu.Kind != "iso" || ubuntu.Title != "Ubuntu" || ubuntu.Version != "24.04.1" || !slices.Equal(ubuntu.Platforms, []string{"linux"}) {
		t.Fatalf("unexpected Ubuntu ISO parse: %+v", ubuntu)
	}

	// Android APK.
	apk := ParseRecord(model.AIORecord{Title: "Wavegrove.v8.9.84.ARM64.APK"})
	if apk.Kind != "android" || apk.Title != "Wavegrove" || apk.Architecture != "arm64" || !slices.Equal(apk.Platforms, []string{"android"}) {
		t.Fatalf("unexpected APK parse: %+v", apk)
	}

	// Anti-collision rejections: PC Games (category 4050, storefront or console), Movies, Books, Music, bare titles.
	rejected := []model.AIORecord{
		{Title: "Solartrail.2093.v2.1.x64-GOG"},
		{Title: "Amber.Atlas.v1.12.x64.PS5"},
		{Title: "Cloud.Kite.2.Win64", SoftwareHints: model.SoftwareHints{Categories: []int{4050}}},
		{Title: "Luminest.2025.1080p.WEB-DL.x264"},
		{Title: "Zelo.2021.EPUB"},
		{Title: "Synthetic Tidal Echoes [2013] [FLAC]"},
		{Title: "The Luminest (1999)"},
		{Title: "Project Amber Kite [AAX]"},
	}
	for _, rec := range rejected {
		if got := ParseRecord(rec); got.Kind != "" {
			t.Errorf("expected software parser to reject %q, got %+v", rec.Title, got)
		}
	}

	// Ensure Music also ignores software categories 4000..4070.
	if m := music.ParseRecord(model.AIORecord{
		Title:      "Audacity.3.6.0.Win64",
		MusicHints: model.MusicHints{Categories: []int{4010}},
	}); m.Kind != "" {
		t.Fatalf("music parser should ignore category 4010, got %+v", m)
	}
}

func TestPackageVersionReadsTheCompleteVersion(t *testing.T) {
	for _, tc := range []struct{ key, title, want string }{
		{"winget:samplelang.samplelang.3.12", "Samplelang", "3.12"},
		{"winget:samplesoft.office.8.3", "Example Office", "8.3"},
		{"winget:samplesoft.sdk.10.0.26100", "Example SDK", "10.0.26100"},
		{"winget:samplesoft.tool.v4", "Example Tool", "4"},
		{"winget:samplesoft.editor", "Example Editor", ""},
		{"brew:example-runtime@3", "Example Runtime 3.12", "3.12"},
		{"brew:example-database", "Example Database (16)", "16"},
		{"cpe:2.3:a:samplesoft:editor", "Example Editor 16", ""},
	} {
		if got := PackageVersion(model.AIOWork{SoftwareKey: tc.key, DisplayTitle: tc.title}); got != tc.want {
			t.Errorf("%s: version %q, want %q", tc.key, got, tc.want)
		}
	}
}
