package software

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"testing"
)

type testMSIXRow struct {
	id      string
	version string
	path    string
	hash    []byte
}

// buildTestWinGetMSIX constructs a minimal valid SQLite 3 Public/index.db
// matching Microsoft WinGet's source.msix schema and wraps it in a ZIP archive.
func buildTestWinGetMSIX(t *testing.T, rows []testMSIXRow) []byte {
	t.Helper()
	const pageSize = 4096

	idMap := map[string]int64{}
	var idRows []sqliteTestRow
	verMap := map[string]int64{}
	var verRows []sqliteTestRow
	ppMap := map[string]int64{}
	var ppRows []sqliteTestRow
	var manifestRows []sqliteTestRow

	internID := func(s string) int64 {
		if v, ok := idMap[s]; ok {
			return v
		}
		v := int64(len(idRows) + 1)
		idMap[s] = v
		idRows = append(idRows, sqliteTestRow{rowid: v, cols: []any{nil, s}})
		return v
	}
	internVer := func(s string) int64 {
		if v, ok := verMap[s]; ok {
			return v
		}
		v := int64(len(verRows) + 1)
		verMap[s] = v
		verRows = append(verRows, sqliteTestRow{rowid: v, cols: []any{nil, s}})
		return v
	}
	internPath := func(full string) int64 {
		segs := strings.Split(full, "/")
		var parent int64
		key := ""
		for _, seg := range segs {
			if key == "" {
				key = seg
			} else {
				key += "/" + seg
			}
			if v, ok := ppMap[key]; ok {
				parent = v
				continue
			}
			v := int64(len(ppRows) + 1)
			ppMap[key] = v
			var pVal any
			if parent > 0 {
				pVal = parent
			}
			ppRows = append(ppRows, sqliteTestRow{rowid: v, cols: []any{nil, pVal, seg}})
			parent = v
		}
		return parent
	}

	for i, r := range rows {
		id := internID(r.id)
		ver := internVer(r.version)
		pp := internPath(r.path)
		var h any
		if len(r.hash) > 0 {
			h = r.hash
		}
		manifestRows = append(manifestRows, sqliteTestRow{
			rowid: int64(i + 1),
			cols:  []any{nil, id, int64(1), int64(1), ver, int64(1), pp, h},
		})
	}

	masterRows := []sqliteTestRow{
		{rowid: 1, cols: []any{"table", "ids", "ids", int64(2), "CREATE TABLE [ids](rowid INTEGER PRIMARY KEY, [id] TEXT NOT NULL)"}},
		{rowid: 2, cols: []any{"table", "versions", "versions", int64(3), "CREATE TABLE [versions](rowid INTEGER PRIMARY KEY, [version] TEXT NOT NULL)"}},
		{rowid: 3, cols: []any{"table", "pathparts", "pathparts", int64(4), "CREATE TABLE [pathparts](rowid INTEGER PRIMARY KEY, [parent] INT64, [pathpart] TEXT NOT NULL)"}},
		{rowid: 4, cols: []any{"table", "manifest", "manifest", int64(5), "CREATE TABLE [manifest](rowid INTEGER PRIMARY KEY, [id] INT64 NOT NULL, [name] INT64 NOT NULL, [moniker] INT64 NOT NULL, [version] INT64 NOT NULL, [channel] INT64 NOT NULL, [pathpart] INT64 NOT NULL, hash BLOB)"}},
	}

	db := make([]byte, 5*pageSize)
	copy(db[:16], "SQLite format 3\x00")
	binary.BigEndian.PutUint16(db[16:18], pageSize)
	db[18], db[19] = 1, 1
	binary.BigEndian.PutUint32(db[28:32], 5)
	binary.BigEndian.PutUint32(db[56:60], 1) // UTF-8

	writeSQLiteLeafPage(t, db[0:pageSize], 100, masterRows)
	writeSQLiteLeafPage(t, db[pageSize:2*pageSize], 0, idRows)
	writeSQLiteLeafPage(t, db[2*pageSize:3*pageSize], 0, verRows)
	writeSQLiteLeafPage(t, db[3*pageSize:4*pageSize], 0, ppRows)
	writeSQLiteLeafPage(t, db[4*pageSize:5*pageSize], 0, manifestRows)

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	fw, err := zw.Create("Public/index.db")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(db); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return zipBuf.Bytes()
}

type sqliteTestRow struct {
	rowid int64
	cols  []any
}

func appendSQLiteVarint(dst []byte, v uint64) []byte {
	var tmp [9]byte
	if v > 0x00ffffffffffffff {
		tmp[8] = byte(v)
		v >>= 8
		for i := 7; i >= 0; i-- {
			tmp[i] = byte(v&0x7f) | 0x80
			v >>= 7
		}
		return append(dst, tmp[:]...)
	}
	n := 0
	for {
		tmp[n] = byte(v & 0x7f)
		v >>= 7
		n++
		if v == 0 {
			break
		}
	}
	for i := n - 1; i >= 0; i-- {
		b := tmp[i]
		if i > 0 {
			b |= 0x80
		}
		dst = append(dst, b)
	}
	return dst
}

func encodeSQLiteRecord(t *testing.T, cols []any) []byte {
	t.Helper()
	var serials, body []byte
	for _, col := range cols {
		switch v := col.(type) {
		case nil:
			serials = appendSQLiteVarint(serials, 0)
		case int64:
			switch {
			case v == 0:
				serials = appendSQLiteVarint(serials, 8)
			case v == 1:
				serials = appendSQLiteVarint(serials, 9)
			case v >= -128 && v <= 127:
				serials = appendSQLiteVarint(serials, 1)
				body = append(body, byte(int8(v)))
			default:
				serials = appendSQLiteVarint(serials, 6)
				body = binary.BigEndian.AppendUint64(body, uint64(v))
			}
		case string:
			serials = appendSQLiteVarint(serials, uint64(len(v)*2+13))
			body = append(body, v...)
		case []byte:
			serials = appendSQLiteVarint(serials, uint64(len(v)*2+12))
			body = append(body, v...)
		default:
			t.Fatalf("unsupported sqlite test col type %T", col)
		}
	}
	hdrLen := len(serials) + 1
	for {
		enc := appendSQLiteVarint(nil, uint64(hdrLen))
		if len(enc)+len(serials) == hdrLen {
			out := make([]byte, 0, hdrLen+len(body))
			out = append(out, enc...)
			out = append(out, serials...)
			out = append(out, body...)
			return out
		}
		hdrLen = len(enc) + len(serials)
	}
}

func writeSQLiteLeafPage(t *testing.T, page []byte, hdrOff int, rows []sqliteTestRow) {
	t.Helper()
	page[hdrOff] = 0x0d
	binary.BigEndian.PutUint16(page[hdrOff+3:hdrOff+5], uint16(len(rows)))
	cursor := len(page)
	ptrOff := hdrOff + 8
	for i, row := range rows {
		rec := encodeSQLiteRecord(t, row.cols)
		var cell []byte
		cell = appendSQLiteVarint(cell, uint64(len(rec)))
		cell = appendSQLiteVarint(cell, uint64(row.rowid))
		cell = append(cell, rec...)
		cursor -= len(cell)
		if cursor < ptrOff+len(rows)*2 {
			t.Fatalf("test sqlite leaf page overflowed")
		}
		copy(page[cursor:], cell)
		binary.BigEndian.PutUint16(page[ptrOff+i*2:ptrOff+i*2+2], uint16(cursor))
	}
	binary.BigEndian.PutUint16(page[hdrOff+5:hdrOff+7], uint16(cursor))
}

func TestCaskFlowIconsParserValidation(t *testing.T) {
	sha1A := strings.Repeat("a", 40)
	sha1B := strings.Repeat("b", 40)
	raw := `{
		"version": 1,
		"hashes": {
			"vlc": "` + sha1A + `",
			"4k-video-downloader+": "` + sha1B + `",
			"1password@7": "` + strings.ToUpper(sha1A) + `",
			"taps/user/repo/app": "` + sha1A + `",
			"../evil": "` + sha1A + `",
			"bad-hash": "not-a-sha1"
		}
	}`
	icons, skipped, err := ParseCaskFlowIcons(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("ParseCaskFlowIcons failed: %v", err)
	}
	if skipped != 3 || len(icons) != 3 {
		t.Fatalf("expected 3 icons and 3 skipped, got len=%d skipped=%d icons=%+v", len(icons), skipped, icons)
	}
	if icons[0].ExternalID != "1password@7" || icons[0].IconRef != "caskflow:1password@7" || icons[0].SourceHash != sha1A {
		t.Fatalf("unexpected sorted first entry: %+v", icons[0])
	}
	if icons[1].ExternalID != "4k-video-downloader+" || icons[1].IconRef != "caskflow:4k-video-downloader+" {
		t.Fatalf("unexpected second entry: %+v", icons[1])
	}
	if icons[2].ExternalID != "vlc" || icons[2].IconRef != "caskflow:vlc" || icons[2].Provider != IconProviderCaskFlow {
		t.Fatalf("unexpected third entry: %+v", icons[2])
	}

	for _, bad := range []string{
		`{"version": 2, "hashes": {"vlc": "` + sha1A + `"}}`,
		`{"version": 1}`,
		`{"version": 1, "hashes": {}}`,
		`{"version": 1, "hashes": {"../bad": "` + sha1A + `"}}`,
		`{"version": 1, "hashes": {"vlc": "` + sha1A + `"}} trailing`,
		`[]`,
	} {
		if _, _, err := ParseCaskFlowIcons(strings.NewReader(bad)); err == nil {
			t.Fatalf("expected ParseCaskFlowIcons to reject %s", bad)
		}
	}
}

func TestWinGetSourceMSIXAndManifestIconSelection(t *testing.T) {
	hashOld := sha256.Sum256([]byte("old"))
	hashNew := sha256.Sum256([]byte("new"))
	hash7z := sha256.Sum256([]byte("7z"))
	msix := buildTestWinGetMSIX(t, []testMSIXRow{
		{id: "Mozilla.Firefox", version: "160.0", path: "manifests/m/Mozilla/Firefox/160.0/16cd", hash: hashOld[:]},
		{id: "Mozilla.Firefox", version: "161.0.1", path: "manifests/m/Mozilla/Firefox/161.0.1/0c35", hash: hashNew[:]},
		{id: "Mozilla.Firefox", version: "161.0", path: "manifests/m/Mozilla/Firefox/161.0/1979", hash: hashOld[:]},
		{id: "7zip.7zip", version: "26.06", path: "manifests/7/7zip/7zip/26.06/67fd", hash: hash7z[:]},
		{id: "Evil.Traversal", version: "1.0", path: "manifests/e/Evil/../Escape/1.0/16cd", hash: hashOld[:]},
		{id: "InvalidNoDot", version: "1.0", path: "manifests/i/Invalid/1.0/16cd", hash: hashOld[:]},
	})

	manifests, skipped, err := ParseWinGetSourceMSIX(context.Background(), bytes.NewReader(msix), int64(len(msix)))
	if err != nil {
		t.Fatalf("ParseWinGetSourceMSIX failed: %v", err)
	}
	if len(manifests) != 2 || skipped != 2 {
		t.Fatalf("expected 2 valid manifests and 2 skipped, got len=%d skipped=%d manifests=%+v", len(manifests), skipped, manifests)
	}
	if manifests[0].PackageID != "7zip.7zip" || manifests[0].ManifestPath != "manifests/7/7zip/7zip/26.06/67fd" || manifests[0].ManifestHash != hex.EncodeToString(hash7z[:]) {
		t.Fatalf("unexpected 7zip manifest: %+v", manifests[0])
	}
	if manifests[1].PackageID != "mozilla.firefox" || manifests[1].Version != "161.0.1" || manifests[1].ManifestPath != "manifests/m/Mozilla/Firefox/161.0.1/0c35" || manifests[1].ManifestHash != hex.EncodeToString(hashNew[:]) {
		t.Fatalf("expected semantic latest Firefox 161.0.1, got %+v", manifests[1])
	}

	// Verify strict URL allowlist and deterministic best-icon selection.
	icoHash := strings.Repeat("1", 64)
	pngHash := strings.Repeat("2", 64)
	darkPngHash := strings.Repeat("3", 64)
	yamlDoc := `
PackageIdentifier: Mozilla.Firefox
Icons:
  - IconUrl: https://evil.example/icons/` + pngHash + `.png
    IconFileType: png
    IconResolution: 256x256
    IconTheme: default
  - IconUrl: http://cdn.winget.microsoft.com/icons/` + pngHash + `.png
    IconFileType: png
  - IconUrl: https://cdn.winget.microsoft.com/icons/` + icoHash + `.ico
    IconFileType: ico
    IconResolution: custom
    IconTheme: default
  - IconUrl: https://cdn.winget.microsoft.com/icons/` + darkPngHash + `.png
    IconFileType: png
    IconResolution: 256x256
    IconTheme: dark
  - IconUrl: https://cdn.winget.microsoft.com/icons/` + pngHash + `.png
    IconFileType: png
    IconResolution: 128x128
    IconTheme: default
`
	if got := ParseWinGetManifestIcon([]byte(yamlDoc)); got != "winget:"+pngHash+".png" {
		t.Fatalf("expected default-theme PNG over dark PNG and ICO, got %q", got)
	}
	if got := ParseWinGetManifestIcon([]byte("PackageIdentifier: No.Icon\nPackageName: Plain\n")); got != "" {
		t.Fatalf("expected empty icon for manifest without Icons, got %q", got)
	}
	if got := ParseWinGetManifestIcon([]byte("Icons:\n  - IconUrl: https://evil.example/a.ico\n")); got != "" {
		t.Fatalf("expected untrusted IconUrl host to be rejected, got %q", got)
	}
	if got := ParseWinGetIconURL("https://cdn.winget.microsoft.com/icons/" + icoHash + ".ico?sig=1"); got != "" {
		t.Fatalf("expected query string to be rejected, got %q", got)
	}
}

func TestMergeCatalogIconPriorityAndExactMatching(t *testing.T) {
	wgHashFF := strings.Repeat("a", 64)
	wgHash7z := strings.Repeat("b", 64)
	entries := []SourceEntry{
		{
			Source: "winget", ExternalID: "Mozilla.Firefox", Name: "Mozilla Firefox",
			Vendor: "Mozilla", VendorNorm: "mozilla", ProductNorm: "firefox",
			HomepageKey: "host:firefox.com", Platforms: []string{"windows"},
		},
		{
			Source: "homebrew", ExternalID: "firefox", Name: "Mozilla Firefox",
			ProductNorm: "mozilla firefox", HomepageKey: "host:firefox.com", Platforms: []string{"macos"},
		},
		{
			Source: "winget", ExternalID: "Mozilla.Firefox.ESR", Name: "Mozilla Firefox ESR",
			Vendor: "Mozilla", VendorNorm: "mozilla", ProductNorm: "firefox esr",
			Platforms: []string{"windows"},
		},
		{
			Source: "homebrew", ExternalID: "firefox@esr", Name: "Mozilla Firefox ESR",
			ProductNorm: "mozilla firefox esr", Platforms: []string{"macos"},
		},
		{
			Source: "winget", ExternalID: "7zip.7zip", Name: "7-Zip",
			Vendor: "Igor Pavlov", VendorNorm: "igor pavlov", ProductNorm: "7 zip",
			Platforms: []string{"windows"},
		},
		{
			// NVD-only entry whose name matches a CaskFlow token must NOT get a fuzzy icon match.
			Source: "nvd", ExternalID: "cpe:2.3:a:unrelated:vlc", Name: "VLC",
			Vendor: "Unrelated", VendorNorm: "unrelated", ProductNorm: "vlc",
			Platforms: []string{"linux"},
		},
	}
	icons := []IconEntry{
		{Provider: IconProviderCaskFlow, ExternalID: "firefox", IconRef: "caskflow:firefox"},
		{Provider: IconProviderCaskFlow, ExternalID: "vlc", IconRef: "caskflow:vlc"},
		{Provider: IconProviderWinGet, ExternalID: "mozilla.firefox", IconRef: "winget:" + wgHashFF + ".ico"},
		{Provider: IconProviderWinGet, ExternalID: "7zip.7zip", IconRef: "winget:" + wgHash7z + ".ico"},
	}

	merged, stats := MergeCatalog(entries, icons, DefaultImportSelection())
	if stats.IconsMatched != 3 {
		t.Fatalf("expected exactly 3 matched icons (no fuzzy NVD match), got %d (%+v)", stats.IconsMatched, merged)
	}
	byKey := map[string]MergedSoftware{}
	for _, m := range merged {
		byKey[m.SoftwareKey] = m
	}
	if got := byKey["winget:mozilla.firefox"].Info.IconRef; got != "caskflow:firefox" {
		t.Fatalf("expected CaskFlow 256x256 PNG priority over WinGet ICO, got %q", got)
	}
	if got := byKey["winget:mozilla.firefox.esr"].Info.IconRef; got != "caskflow:firefox" {
		t.Fatalf("expected @esr channel variant to inherit base CaskFlow token, got %q", got)
	}
	if got := byKey["winget:7zip.7zip"].Info.IconRef; got != "winget:"+wgHash7z+".ico" {
		t.Fatalf("expected WinGet icon for Windows-only app, got %q", got)
	}
	if got := byKey["cpe:a:unrelated:vlc"].Info.IconRef; got != "" {
		t.Fatalf("expected no fuzzy icon match for unmerged NVD entry, got %q", got)
	}
}
