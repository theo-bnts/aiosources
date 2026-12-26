package aiosources

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/testutil"
)

type testWinGetIndexEntry struct {
	id      string
	version string
	path    string
	hash    string
}

func buildSoftwareWinGetMSIX(t *testing.T, entries []testWinGetIndexEntry) []byte {
	t.Helper()
	const pageSize = 4096
	type row struct {
		rowid int64
		cols  []any
	}
	appendVarint := func(dst []byte, v uint64) []byte {
		var tmp [9]byte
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
	encodeRec := func(cols []any) []byte {
		var serials, body []byte
		for _, c := range cols {
			switch v := c.(type) {
			case nil:
				serials = appendVarint(serials, 0)
			case int64:
				switch {
				case v == 0:
					serials = appendVarint(serials, 8)
				case v == 1:
					serials = appendVarint(serials, 9)
				default:
					serials = appendVarint(serials, 6)
					body = binary.BigEndian.AppendUint64(body, uint64(v))
				}
			case string:
				serials = appendVarint(serials, uint64(len(v)*2+13))
				body = append(body, v...)
			case []byte:
				serials = appendVarint(serials, uint64(len(v)*2+12))
				body = append(body, v...)
			}
		}
		hdrLen := len(serials) + 1
		for {
			enc := appendVarint(nil, uint64(hdrLen))
			if len(enc)+len(serials) == hdrLen {
				return append(append(enc, serials...), body...)
			}
			hdrLen = len(enc) + len(serials)
		}
	}
	writeLeaf := func(page []byte, hdrOff int, rows []row) {
		page[hdrOff] = 0x0d
		binary.BigEndian.PutUint16(page[hdrOff+3:hdrOff+5], uint16(len(rows)))
		cursor := len(page)
		ptrOff := hdrOff + 8
		for i, r := range rows {
			rec := encodeRec(r.cols)
			cell := append(appendVarint(appendVarint(nil, uint64(len(rec))), uint64(r.rowid)), rec...)
			cursor -= len(cell)
			copy(page[cursor:], cell)
			binary.BigEndian.PutUint16(page[ptrOff+i*2:ptrOff+i*2+2], uint16(cursor))
		}
		binary.BigEndian.PutUint16(page[hdrOff+5:hdrOff+7], uint16(cursor))
	}

	idMap, verMap, ppMap := map[string]int64{}, map[string]int64{}, map[string]int64{}
	var idRows, verRows, ppRows, mRows []row
	for i, e := range entries {
		iid, ok := idMap[e.id]
		if !ok {
			iid = int64(len(idRows) + 1)
			idMap[e.id] = iid
			idRows = append(idRows, row{iid, []any{nil, e.id}})
		}
		vid, ok := verMap[e.version]
		if !ok {
			vid = int64(len(verRows) + 1)
			verMap[e.version] = vid
			verRows = append(verRows, row{vid, []any{nil, e.version}})
		}
		var parent int64
		key := ""
		for _, seg := range strings.Split(e.path, "/") {
			if key == "" {
				key = seg
			} else {
				key += "/" + seg
			}
			pid, ok := ppMap[key]
			if !ok {
				pid = int64(len(ppRows) + 1)
				ppMap[key] = pid
				var pVal any
				if parent > 0 {
					pVal = parent
				}
				ppRows = append(ppRows, row{pid, []any{nil, pVal, seg}})
			}
			parent = pid
		}
		sum := sha256.Sum256([]byte(e.hash))
		mRows = append(mRows, row{int64(i + 1), []any{nil, iid, int64(1), int64(1), vid, int64(1), parent, sum[:]}})
	}
	master := []row{
		{1, []any{"table", "ids", "ids", int64(2), "CREATE TABLE [ids](rowid INTEGER PRIMARY KEY, [id] TEXT NOT NULL)"}},
		{2, []any{"table", "versions", "versions", int64(3), "CREATE TABLE [versions](rowid INTEGER PRIMARY KEY, [version] TEXT NOT NULL)"}},
		{3, []any{"table", "pathparts", "pathparts", int64(4), "CREATE TABLE [pathparts](rowid INTEGER PRIMARY KEY, [parent] INT64, [pathpart] TEXT NOT NULL)"}},
		{4, []any{"table", "manifest", "manifest", int64(5), "CREATE TABLE [manifest](rowid INTEGER PRIMARY KEY, [id] INT64 NOT NULL, [name] INT64 NOT NULL, [moniker] INT64 NOT NULL, [version] INT64 NOT NULL, [channel] INT64 NOT NULL, [pathpart] INT64 NOT NULL, hash BLOB)"}},
	}
	db := make([]byte, 5*pageSize)
	copy(db[:16], "SQLite format 3\x00")
	binary.BigEndian.PutUint16(db[16:18], pageSize)
	db[18], db[19] = 1, 1
	binary.BigEndian.PutUint32(db[28:32], 5)
	binary.BigEndian.PutUint32(db[56:60], 1)
	writeLeaf(db[0:pageSize], 100, master)
	writeLeaf(db[pageSize:2*pageSize], 0, idRows)
	writeLeaf(db[2*pageSize:3*pageSize], 0, verRows)
	writeLeaf(db[3*pageSize:4*pageSize], 0, ppRows)
	writeLeaf(db[4*pageSize:5*pageSize], 0, mRows)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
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
	return buf.Bytes()
}

func buildSoftwareTarGz(t *testing.T, files map[string]string) ([]byte, string) {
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
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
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
	return gzBuf.Bytes(), hex.EncodeToString(tarSum[:])
}

// syntheticWikidata is one free image of the software that only NVD describes.
var syntheticWikidata = map[string]string{
	"/wikidata/query": `{"results":{"bindings":[{"item":{"value":"http://www.wikidata.org/entity/Q1"},"rank":{"value":"2"},"file":{"value":"http://commons.wikimedia.org/wiki/Special:FilePath/Pixelweave%20icon.svg"}}]}}`,
	"/commons/api":    `{"query":{"pages":[` + syntheticCommonsImage("Pixelweave icon.svg", 48, 48, "false") + `]}}`,
	"/wikidata/api":   `{"entities":{"Q1":{"labels":{"en":{"value":"Pixelweave"}},"aliases":{"en":[{"value":"Example Pixelweave"}]}}}}`,
}

const syntheticWikidataIcon = "wikidata:a/ab/Pixelweave_icon.svg/250px-Pixelweave_icon.svg.png"

func syntheticCommonsImage(name string, width, height int, attribution string) string {
	path := strings.ReplaceAll(name, " ", "_")
	return fmt.Sprintf(`{"title":"File:%s","imageinfo":[{"width":%d,"height":%d,"mime":"image/svg+xml","thumburl":"https://thumb.wikimedia.org/wikipedia/commons/thumb/a/ab/%s/250px-%s.png?utm_source=example","extmetadata":{"AttributionRequired":{"value":"%s"}}}]}`,
		name, width, height, path, path, attribution)
}

func useSyntheticWikidata(s *Service, base string) {
	s.Software.SoftwareWikidataQueryURL = base + "/wikidata/query"
	s.Software.SoftwareWikidataURL = base + "/wikidata/api"
	s.Software.SoftwareCommonsURL = base + "/commons/api"
	s.Software.wikimediaRate.setRate(1_000_000)
}

func TestTrustedSoftwareExportRedirectValidation(t *testing.T) {
	for _, allowed := range []string{
		"https://nvd.nist.gov/feeds/json/cpe/2.0/nvdcpe-2.0.tar.gz",
		"https://services.nvd.nist.gov/rest/json/cpes/2.0?startIndex=0",
		"https://codeload.github.com/microsoft/winget-pkgs/tar.gz/refs/heads/master",
		"https://cdn.winget.microsoft.com/cache/source.msix",
		"https://raw.githubusercontent.com/alielsokary/CaskFlow/icons/icons.json",
		softwareWikidataQueryURL,
		softwareWikidataURL,
		softwareCommonsURL,
		"https://formulae.brew.sh/api/cask.json",
	} {
		u, _ := url.Parse(allowed)
		if err := trustedSoftwareExport(&http.Request{URL: u}, nil); err != nil {
			t.Fatalf("trusted URL rejected %q: %v", allowed, err)
		}
	}
	for _, blocked := range []string{
		"http://nvd.nist.gov/feeds/json/cpe/2.0/nvdcpe-2.0.tar.gz",
		"https://evil.example/nvdcpe-2.0.tar.gz",
		"https://nvd.nist.gov:8443/feeds/json/cpe/2.0/nvdcpe-2.0.meta",
		"https://user:pass@formulae.brew.sh/api/cask.json",
		"https://127.0.0.1/index.json",
		"https://github.com/microsoft/winget-pkgs",
	} {
		u, _ := url.Parse(blocked)
		if err := trustedSoftwareExport(&http.Request{URL: u}, nil); err == nil {
			t.Fatalf("untrusted URL accepted %q", blocked)
		}
	}
}

func TestSoftwareFullSyncIncrementalLongPauseFallbackAndReset(t *testing.T) {
	ctx, s, conn := testService(t)
	now := time.Now().UTC()

	nvdChunk := `{
		"resultsPerPage": 3,
		"startIndex": 0,
		"totalResults": 3,
		"products": [
			{"cpe": {"deprecated": false, "cpeName": "cpe:2.3:a:videolan:vlc_media_player:3.0.21:*:*:*:*:linux:*:*", "lastModified": "2026-11-19T10:00:00.000", "titles": [{"title": "VideoLAN VLC Media Player 3.0.21", "lang": "en"}], "refs": [{"ref": "https://www.videolan.org/vlc/", "type": "Product"}]}},
			{"cpe": {"deprecated": false, "cpeName": "cpe:2.3:a:yoast:yoast_seo:22.0:*:*:*:*:wordpress:*:*", "lastModified": "2026-11-19T10:00:00.000", "titles": [{"title": "Yoast SEO 22.0 for WordPress", "lang": "en"}]}},
			{"cpe": {"deprecated": false, "cpeName": "cpe:2.3:o:canonical:ubuntu_linux:24.04:*:*:*:*:*:*:*", "lastModified": "2026-11-19T10:00:00.000", "titles": [{"title": "Canonical Ubuntu Linux 24.04", "lang": "en"}]}}
		]
	}`
	nvdDumpBytes, nvdTarSHA := buildSoftwareTarGz(t, map[string]string{
		"nvdcpe-2.0-chunks/nvdcpe-2.0-chunk-00001.json": nvdChunk,
	})
	wingetBytes, _ := buildSoftwareTarGz(t, map[string]string{
		"winget-pkgs-master/manifests/v/VideoLAN/VLC/3.0.21/VideoLAN.VLC.yaml":              "PackageIdentifier: VideoLAN.VLC\nPackageVersion: 3.0.21\nDefaultLocale: en-US\nManifestType: version\n",
		"winget-pkgs-master/manifests/v/VideoLAN/VLC/3.0.21/VideoLAN.VLC.locale.en-US.yaml": "PackageIdentifier: VideoLAN.VLC\nPackageVersion: 3.0.21\nPackageLocale: en-US\nPublisher: VideoLAN\nPackageName: VLC media player\nShortDescription: Free and open source multimedia player.\nLicense: GPL-2.0\nPackageUrl: https://www.videolan.org/vlc/\nMonikers:\n  - vlc\nManifestType: defaultLocale\n",
		"winget-pkgs-master/manifests/7/7zip/7zip/26.06/7zip.7zip.locale.en-US.yaml":        "PackageIdentifier: 7zip.7zip\nPackageVersion: 26.06\nPackageLocale: en-US\nPublisher: Igor Pavlov\nPackageName: 7-Zip\nShortDescription: File archiver.\nLicense: LGPL-2.1\nManifestType: defaultLocale\n",
	})
	brewJSON := `[{"token":"vlc","name":["VLC media player","VLC"],"desc":"Multimedia player","homepage":"https://www.videolan.org/vlc/","version":"3.0.21","languages":["en","fr"],"disabled":false}]`
	caskFlowJSON := `{"version":1,"hashes":{"vlc":"6187299a4a96a3fae3e6b8e9da47e60d03321aa8","../bad":"6187299a4a96a3fae3e6b8e9da47e60d03321aa8"}}`
	wg7zIconSHA := strings.Repeat("64", 32)
	wgVLCIconSHA := strings.Repeat("aa", 32)
	msixV1 := buildSoftwareWinGetMSIX(t, []testWinGetIndexEntry{
		{id: "VideoLAN.VLC", version: "3.0.21", path: "manifests/v/VideoLAN/VLC/3.0.21/16cd", hash: "vlc-3.0.21"},
		{id: "7zip.7zip", version: "26.06", path: "manifests/7/7zip/7zip/26.06/67fd", hash: "7z-26.06"},
	})
	msixV2 := buildSoftwareWinGetMSIX(t, []testWinGetIndexEntry{
		{id: "VideoLAN.VLC", version: "3.0.21", path: "manifests/v/VideoLAN/VLC/3.0.21/16cd", hash: "vlc-3.0.21"}, // unchanged hash
		{id: "7zip.7zip", version: "26.07", path: "manifests/7/7zip/7zip/26.07/9999", hash: "7z-26.07"},           // icon-less bump
	})
	nvdIncrementalJSON := `{
		"resultsPerPage": 1,
		"startIndex": 0,
		"totalResults": 1,
		"products": [
			{"cpe": {"deprecated": false, "cpeName": "cpe:2.3:a:example:pixelweave:26.0:*:*:*:*:windows:*:*", "lastModified": "2026-11-20T12:00:00.000", "titles": [{"title": "Example Pixelweave 26.0", "lang": "en"}]}}
		]
	}`

	var nvdMetaRev atomic.Int32
	var msixRev atomic.Int32
	var nvdDumpCalls atomic.Int32
	var nvdAPICalls atomic.Int32
	var vlcManifestCalls atomic.Int32
	var sevenZipV2Calls atomic.Int32
	var sawAPIKey atomic.Bool

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/nvd/nvdcpe-2.0.meta":
			sha := nvdTarSHA
			ts := now.Add(-2 * time.Hour).Format(time.RFC3339)
			if nvdMetaRev.Load() >= 1 {
				ts = now.Format(time.RFC3339)
			}
			fmt.Fprintf(w, "lastModifiedDate:%s\nsize:%d\nsha256:%s\n", ts, len(nvdDumpBytes), sha)
		case "/nvd/nvdcpe-2.0.tar.gz":
			nvdDumpCalls.Add(1)
			_, _ = w.Write(nvdDumpBytes)
		case "/nvd/api":
			nvdAPICalls.Add(1)
			if r.Header.Get("apiKey") == "synthetic-nvd-key" {
				sawAPIKey.Store(true)
			}
			_, _ = w.Write([]byte(nvdIncrementalJSON))
		case "/winget.tar.gz":
			if r.Header.Get("If-None-Match") == `"wg-v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"wg-v1"`)
			_, _ = w.Write(wingetBytes)
		case "/cask.json":
			if r.Header.Get("If-None-Match") == `"brew-v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"brew-v1"`)
			_, _ = w.Write([]byte(brewJSON))
		case "/caskflow.json":
			if r.Header.Get("If-None-Match") == `"cf-v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"cf-v1"`)
			_, _ = w.Write([]byte(caskFlowJSON))
		case "/cache/source.msix":
			if msixRev.Load() == 0 {
				if r.Header.Get("If-None-Match") == `"msix-v1"` {
					w.WriteHeader(http.StatusNotModified)
					return
				}
				w.Header().Set("ETag", `"msix-v1"`)
				_, _ = w.Write(msixV1)
				return
			}
			if r.Header.Get("If-None-Match") == `"msix-v2"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"msix-v2"`)
			_, _ = w.Write(msixV2)
		case "/cache/manifests/v/VideoLAN/VLC/3.0.21/16cd":
			vlcManifestCalls.Add(1)
			fmt.Fprintf(w, "PackageIdentifier: VideoLAN.VLC\nIcons:\n- IconFileType: ico\n  IconUrl: https://cdn.winget.microsoft.com/icons/%s.ico\n", wgVLCIconSHA)
		case "/cache/manifests/7/7zip/7zip/26.06/67fd":
			fmt.Fprintf(w, "PackageIdentifier: 7zip.7zip\nIcons:\n- IconFileType: ico\n  IconUrl: https://cdn.winget.microsoft.com/icons/%s.ico\n", wg7zIconSHA)
		case "/cache/manifests/7/7zip/7zip/26.07/9999":
			sevenZipV2Calls.Add(1)
			// Brand-new version whose icon has not been extracted yet.
			fmt.Fprint(w, "PackageIdentifier: 7zip.7zip\nPackageVersion: 26.07\n")
		default:
			if body, ok := syntheticWikidata[r.URL.Path]; ok {
				_, _ = w.Write([]byte(body))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	s.Software.SoftwareNVDMetaURL = upstream.URL + "/nvd/nvdcpe-2.0.meta"
	s.Software.SoftwareNVDDumpURL = upstream.URL + "/nvd/nvdcpe-2.0.tar.gz"
	s.Software.SoftwareNVDAPIBase = upstream.URL + "/nvd/api"
	s.Software.SoftwareWinGetURL = upstream.URL + "/winget.tar.gz"
	s.Software.SoftwareWinGetIndexURL = upstream.URL + "/cache/source.msix"
	s.Software.SoftwareWinGetCacheBase = upstream.URL + "/cache"
	s.Software.SoftwareHomebrewURL = upstream.URL + "/cask.json"
	s.Software.SoftwareCaskFlowIconsURL = upstream.URL + "/caskflow.json"
	useSyntheticWikidata(s, upstream.URL)
	s.Software.SoftwareHTTP = upstream.Client()

	if err := s.Vault.Put(ctx, "software_nvd_key", "synthetic-nvd-key"); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.SoftwareNVDSecret = "software_nvd_key"
	c.SoftwareIncludeNVD = true
	c.SoftwareExcludePlugins = true
	c.SoftwareIncludeOS = false
	c.SoftwareIncludeIcons = true
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	// Secret deletion protection must reject deleting an active NVD secret.
	if err := testutil.DeleteSecret(ctx, s.DB, "software_nvd_key"); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("configured NVD secret could be deleted: %v", err)
	}

	// 1. Initial sync downloads NVD dump + WinGet + Homebrew + CaskFlow, WinGet and Wikidata icon indexes.
	if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
		t.Fatalf("initial software sync failed: %v", err)
	}
	st, err := s.DB.Metadata.Software.SoftwareStatus(ctx)
	if err != nil || !st.Complete || st.Works != 2 || st.Icons != 2 || st.IconsIndexed != 4 ||
		st.WinGetIconsIndexed != 2 || st.CaskFlowIconsIndexed != 1 || st.WikidataIconsIndexed != 1 || st.WinGetEntries != 2 || st.HomebrewEntries != 1 {
		t.Fatalf("unexpected software status after initial sync: %+v %v", st, err)
	}
	var vlcPoster, sevenZipPoster string
	if err = conn.QueryRow(ctx, `SELECT poster_path FROM aiosources.aio_works WHERE software_key='winget:videolan.vlc'`).Scan(&vlcPoster); err != nil || vlcPoster != "caskflow:vlc" {
		t.Fatalf("expected VLC to prefer CaskFlow 256x256 PNG, got %q err=%v", vlcPoster, err)
	}
	if err = conn.QueryRow(ctx, `SELECT poster_path FROM aiosources.aio_works WHERE software_key='winget:7zip.7zip'`).Scan(&sevenZipPoster); err != nil || sevenZipPoster != "winget:"+wg7zIconSHA+".ico" {
		t.Fatalf("expected 7-Zip to use WinGet CDN icon, got %q err=%v", sevenZipPoster, err)
	}

	// 2. Incremental sync: source.msix updates ONLY 7-Zip to an icon-less version; VLC manifest must NOT be refetched and 7-Zip keeps its prior icon.
	nvdMetaRev.Store(1)
	msixRev.Store(1)
	vlcBefore := vlcManifestCalls.Load()
	if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
		t.Fatalf("incremental software sync failed: %v", err)
	}
	if !sawAPIKey.Load() || nvdAPICalls.Load() != 1 {
		t.Fatalf("expected NVD incremental API call with apiKey header, calls=%d sawKey=%v", nvdAPICalls.Load(), sawAPIKey.Load())
	}
	if vlcManifestCalls.Load() != vlcBefore || sevenZipV2Calls.Load() != 1 {
		t.Fatalf("expected incremental manifest hash skip for VLC and 1 fetch for 7-Zip v2: vlc=%d->%d 7zV2=%d", vlcBefore, vlcManifestCalls.Load(), sevenZipV2Calls.Load())
	}
	if err = conn.QueryRow(ctx, `SELECT poster_path FROM aiosources.aio_works WHERE software_key='winget:7zip.7zip'`).Scan(&sevenZipPoster); err != nil || sevenZipPoster != "winget:"+wg7zIconSHA+".ico" {
		t.Fatalf("expected 7-Zip icon to survive icon-less version bump, got %q err=%v", sevenZipPoster, err)
	}
	st, err = s.DB.Metadata.Software.SoftwareStatus(ctx)
	if err != nil || !st.Complete || st.Works != 3 {
		t.Fatalf("expected 3 software works (VLC + 7-Zip + Pixelweave) after incremental sync, got %+v %v", st, err)
	}

	// 3. Long pause (> 110 days, e.g. 125 days) automatically falls back to full NVD snapshot while keeping catalog valid.
	if _, err = conn.Exec(ctx, `UPDATE aiosources.sw_sync_state SET nvd_changes_through=$1 WHERE singleton`, now.Add(-125*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	dumpsBefore := nvdDumpCalls.Load()
	if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
		t.Fatalf("long-pause fallback sync failed: %v", err)
	}
	if nvdDumpCalls.Load() <= dumpsBefore {
		t.Fatal("expected long pause (>110 days) to trigger automatic full NVD dump fallback")
	}
	st, _ = s.DB.Metadata.Software.SoftwareStatus(ctx)
	if st.Works != 2 {
		t.Fatalf("expected 2 works (VLC + 7-Zip) right after full NVD dump pruned stale entries, got %+v", st)
	}

	// 4. Enabling IncludeOS re-projects Ubuntu Linux locally and applies incremental NVD updates.
	c, _ = s.DB.AIOConfig(ctx)
	c.SoftwareIncludeOS = true
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
		t.Fatalf("software re-projection after filter change failed: %v", err)
	}
	st, _ = s.DB.Metadata.Software.SoftwareStatus(ctx)
	if st.Works != 4 {
		t.Fatalf("expected 4 works (VLC + 7-Zip + Ubuntu Linux + incremental Pixelweave) with IncludeOS=true, got %+v", st)
	}

	// 5. Disabling SoftwareIncludeIcons clears every icon provider and strips poster_path.
	c, _ = s.DB.AIOConfig(ctx)
	c.SoftwareIncludeIcons = false
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
		t.Fatalf("software sync after disabling icons failed: %v", err)
	}
	st, _ = s.DB.Metadata.Software.SoftwareStatus(ctx)
	if st.Icons != 0 || st.IconsIndexed != 0 || st.WinGetIconsIndexed != 0 || st.CaskFlowIconsIndexed != 0 || st.WikidataIconsIndexed != 0 || st.WikidataIconsSyncedAt != nil {
		t.Fatalf("expected all icon counters cleared when SoftwareIncludeIcons=false, got %+v", st)
	}

	// 6. Isolated software reset preserves unrelated game works.
	if _, err = conn.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,igdb_id,display_title,years) VALUES('game','777','Keep Game','{2024}')`); err != nil {
		t.Fatal(err)
	}
	if err := s.Reset(ctx, "software"); err != nil {
		t.Fatalf("software reset failed: %v", err)
	}
	var swWorks, gameWorks int
	if err = conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.aio_works WHERE media_type='software'),(SELECT count(*) FROM aiosources.aio_works WHERE media_type='game')`).Scan(&swWorks, &gameWorks); err != nil || swWorks != 0 || gameWorks != 1 {
		t.Fatalf("software reset affected wrong works: sw=%d game=%d err=%v", swWorks, gameWorks, err)
	}
}

func TestSoftwareOperationHistoryDiagnosticsUpToDateAndFailures(t *testing.T) {
	ctx, s, conn := testService(t)
	now := time.Now().UTC()

	nvdChunk := `{"resultsPerPage":1,"startIndex":0,"totalResults":1,"products":[{"cpe":{"deprecated":false,"cpeName":"cpe:2.3:a:videolan:vlc_media_player:3.0.21:*:*:*:*:linux:*:*","lastModified":"2026-11-19T10:00:00.000","titles":[{"title":"VideoLAN VLC Media Player 3.0.21","lang":"en"}]}}]}` + "\n"
	contentSum := sha256.Sum256([]byte(nvdChunk))
	nvdContentSHA := hex.EncodeToString(contentSum[:])
	nvdDumpBytes, _ := buildSoftwareTarGz(t, map[string]string{
		"nvdcpe-2.0-chunks/nvdcpe-2.0-chunk-00001.json": nvdChunk,
	})
	wingetBytes, _ := buildSoftwareTarGz(t, map[string]string{
		"winget-pkgs-master/manifests/v/VideoLAN/VLC/3.0.21/VideoLAN.VLC.locale.en-US.yaml": "PackageIdentifier: VideoLAN.VLC\nPackageVersion: 3.0.21\nPackageLocale: en-US\nPublisher: VideoLAN\nPackageName: VLC media player\nManifestType: defaultLocale\n",
	})
	brewJSON := `[{"token":"vlc","name":["VLC media player"],"desc":"Multimedia player","homepage":"https://www.videolan.org/vlc/","version":"3.0.21","disabled":false}]`
	caskFlowJSON := `{"version":1,"hashes":{"vlc":"6187299a4a96a3fae3e6b8e9da47e60d03321aa8"}}`
	msixBytes := buildSoftwareWinGetMSIX(t, []testWinGetIndexEntry{
		{id: "VideoLAN.VLC", version: "3.0.21", path: "manifests/v/VideoLAN/VLC/3.0.21/16cd", hash: "vlc-3.0.21"},
	})
	wgVLCSHA := strings.Repeat("cc", 32)

	// mode 0 = initial full sync with NIST content SHA-256
	// mode 1 = up-to-date sync (incremental NVD returns 0 changes, others return 304)
	// mode 2 = NVD API key rejected (HTTP 403)
	// mode 3 = NVD checksum mismatch on fresh dump
	var mode atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m := mode.Load()
		switch r.URL.Path {
		case "/nvd/meta":
			sha := nvdContentSHA
			if m == 3 {
				sha = strings.Repeat("b", 64)
			}
			ts := now.Add(-1 * time.Hour).Format(time.RFC3339)
			if m >= 1 {
				ts = now.Format(time.RFC3339)
			}
			fmt.Fprintf(w, "lastModifiedDate:%s\nsize:%d\nsha256:%s\n", ts, len(nvdChunk), sha)
		case "/nvd/dump":
			_, _ = w.Write(nvdDumpBytes)
		case "/nvd/api":
			if m == 2 {
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, "secret-nvd-key-must-never-leak")
				return
			}
			fmt.Fprint(w, `{"resultsPerPage":0,"startIndex":0,"totalResults":0,"products":[]}`)
		case "/winget":
			if m >= 1 && r.Header.Get("If-None-Match") == `"wg-etag"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"wg-etag"`)
			_, _ = w.Write(wingetBytes)
		case "/brew":
			if m >= 1 && r.Header.Get("If-None-Match") == `"brew-etag"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"brew-etag"`)
			_, _ = w.Write([]byte(brewJSON))
		case "/caskflow":
			if m >= 1 && r.Header.Get("If-None-Match") == `"cf-etag"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"cf-etag"`)
			_, _ = w.Write([]byte(caskFlowJSON))
		case "/cache/source.msix":
			if m >= 1 && r.Header.Get("If-None-Match") == `"msix-etag"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"msix-etag"`)
			_, _ = w.Write(msixBytes)
		case "/cache/manifests/v/VideoLAN/VLC/3.0.21/16cd":
			fmt.Fprintf(w, "PackageIdentifier: VideoLAN.VLC\nIcons:\n- IconFileType: ico\n  IconUrl: https://cdn.winget.microsoft.com/icons/%s.ico\n", wgVLCSHA)
		default:
			if body, ok := syntheticWikidata[r.URL.Path]; ok {
				_, _ = w.Write([]byte(body))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	s.Software.SoftwareNVDMetaURL = upstream.URL + "/nvd/meta"
	s.Software.SoftwareNVDDumpURL = upstream.URL + "/nvd/dump"
	s.Software.SoftwareNVDAPIBase = upstream.URL + "/nvd/api"
	s.Software.SoftwareWinGetURL = upstream.URL + "/winget"
	s.Software.SoftwareWinGetIndexURL = upstream.URL + "/cache/source.msix"
	s.Software.SoftwareWinGetCacheBase = upstream.URL + "/cache"
	s.Software.SoftwareHomebrewURL = upstream.URL + "/brew"
	s.Software.SoftwareCaskFlowIconsURL = upstream.URL + "/caskflow"
	useSyntheticWikidata(s, upstream.URL)
	s.Software.SoftwareHTTP = upstream.Client()

	if err := s.Vault.Put(ctx, "sw_history_key", "secret-nvd-key-must-never-leak"); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.SoftwareNVDSecret = "sw_history_key"
	// Keep SoftwareEnabled off during manual syncs so the live automation()
	// worker does not race for the "software" advisory lock.
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}

	// 1. Initial sync verifies real NIST content SHA-256 and records clean results & provider calls.
	if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
		t.Fatalf("initial software sync failed: %v", err)
	}
	runs, err := s.DB.Operations.ListOperations(ctx, model.OperationFilter{Kind: "metadata", Service: "software"})
	if err != nil || runs.Total != 1 {
		t.Fatalf("expected 1 software operation, got %+v %v", runs, err)
	}
	initial := runs.Items[0]
	if initial.Status != "succeeded" || initial.Phase != "completed" || initial.Processed == 0 ||
		initial.Results["nvd_checked"] != 1 || initial.Results["full_import"] != 1 || initial.Results["sources_synced"] != 6 {
		t.Fatalf("unexpected initial software history run: %+v", initial)
	}
	if _, legacy := initial.Results["snapshot_checked"]; legacy {
		t.Fatalf("unexpected snapshot_checked counter on software run: %+v", initial.Results)
	}
	initialEvents, err := s.DB.Operations.OperationEvents(ctx, initial.ID, model.ListOptions{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	seenHTTP := map[string]int{}
	for _, ev := range initialEvents.Items {
		if ev.HTTPStatus > 0 {
			seenHTTP[ev.Phase] = ev.HTTPStatus
		}
	}
	for _, wantPhase := range []string{"software_nvd_meta", "software_nvd_dump", "software_winget", "software_homebrew", "software_caskflow_icons", "software_winget_icons", "software_wikidata_icons"} {
		if seenHTTP[wantPhase] != http.StatusOK {
			t.Fatalf("missing HTTP 200 provider event for %s: %+v", wantPhase, seenHTTP)
		}
	}
	stAfterInitial, err := s.DB.Metadata.Software.SoftwareStatus(ctx)
	if err != nil || stAfterInitial.Position == 0 || stAfterInitial.Phase != "idle" {
		t.Fatalf("unexpected status after initial sync: %+v %v", stAfterInitial, err)
	}

	// 2. Up-to-date sync (0 incremental changes, 304 on other sources) preserves status counters,
	// resets phase to idle, persists nvd_changes_through, and omits false nvd_incremental result.
	mode.Store(1)
	if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
		t.Fatalf("up-to-date software sync failed: %v", err)
	}
	stAfterUpToDate, err := s.DB.Metadata.Software.SoftwareStatus(ctx)
	if err != nil || stAfterUpToDate.Phase != "idle" || stAfterUpToDate.Position != stAfterInitial.Position {
		t.Fatalf("up-to-date sync corrupted status: before=%+v after=%+v err=%v", stAfterInitial, stAfterUpToDate, err)
	}
	if stAfterUpToDate.NVDChangesThrough == nil || !stAfterUpToDate.NVDChangesThrough.After(*stAfterInitial.NVDChangesThrough) {
		t.Fatalf("up-to-date sync dropped updated nvd_changes_through: before=%v after=%v", stAfterInitial.NVDChangesThrough, stAfterUpToDate.NVDChangesThrough)
	}
	runs, err = s.DB.Operations.ListOperations(ctx, model.OperationFilter{Kind: "metadata", Service: "software"})
	if err != nil || runs.Total != 2 {
		t.Fatalf("expected 2 software operations, got %+v %v", runs, err)
	}
	upToDate := runs.Items[0]
	if upToDate.Status != "succeeded" || upToDate.Phase != "up_to_date" || upToDate.Results["nvd_checked"] != 1 {
		t.Fatalf("unexpected up-to-date operation: %+v", upToDate)
	}
	if _, applied := upToDate.Results["nvd_incremental"]; applied {
		t.Fatalf("zero-change incremental check should not report nvd_incremental: %+v", upToDate.Results)
	}

	// 3. Rejected NVD API key persists safe diagnostic error + authentication event code without leaking secret.
	mode.Store(2)
	if _, err = conn.Exec(ctx, `UPDATE aiosources.sw_sync_state SET nvd_changes_through=$1 WHERE singleton`, now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.Software.SyncSoftware(ctx, "manual"); err == nil {
		t.Fatal("expected HTTP 403 NVD API key rejection to fail")
	}
	runs, err = s.DB.Operations.ListOperations(ctx, model.OperationFilter{Kind: "metadata", Service: "software"})
	if err != nil || runs.Total != 3 {
		t.Fatalf("expected 3 software operations, got %+v %v", runs, err)
	}
	failedAuth := runs.Items[0]
	if failedAuth.Status != "failed" || !strings.Contains(failedAuth.Error, "rejected the configured API key") {
		t.Fatalf("expected safe specific failure diagnostic in history, got: %+v", failedAuth)
	}
	encoded, _ := json.Marshal(failedAuth)
	if strings.Contains(string(encoded), "secret-nvd-key-must-never-leak") {
		t.Fatal("API key leaked into operation history")
	}
	authEvents, err := s.DB.Operations.OperationEvents(ctx, failedAuth.ID, model.ListOptions{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	foundAuthErr := false
	for _, ev := range authEvents.Items {
		if ev.Phase == "software_nvd_incremental" && ev.HTTPStatus == http.StatusForbidden && ev.ErrorCode == "authentication" && ev.Errors == 1 {
			foundAuthErr = true
		}
	}
	if !foundAuthErr {
		t.Fatalf("expected authentication error event for HTTP 403, got: %+v", authEvents.Items)
	}

	// 4. Automatic run during RetryAt cooldown must not record an empty succeeded operation.
	// Use SetAIOConfig so toggling SoftwareEnabled does not wake automation().
	c, err = s.DB.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.SoftwareEnabled = true
	if err := s.DB.SetAIOConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.Software.SyncSoftware(ctx, "automatic"); err != nil {
		t.Fatalf("automatic cooldown check returned error: %v", err)
	}
	runs, err = s.DB.Operations.ListOperations(ctx, model.OperationFilter{Kind: "metadata", Service: "software"})
	if err != nil || runs.Total != 3 {
		t.Fatalf("automatic cooldown created unexpected history entry: total=%d", runs.Total)
	}
	c, err = s.DB.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.SoftwareEnabled = false
	if err := s.DB.SetAIOConfig(ctx, c); err != nil {
		t.Fatal(err)
	}

	// 5. Corrupted NVD dump checksum records safe integrity error in history and logs.
	mode.Store(3)
	if _, err = conn.Exec(ctx, `UPDATE aiosources.sw_sync_state SET nvd_changes_through=NULL WHERE singleton`); err != nil {
		t.Fatal(err)
	}
	if err := s.Software.SyncSoftware(ctx, "manual"); err == nil {
		t.Fatal("expected NVD checksum mismatch to fail")
	}
	runs, err = s.DB.Operations.ListOperations(ctx, model.OperationFilter{Kind: "metadata", Service: "software"})
	if err != nil || runs.Total != 4 {
		t.Fatalf("expected 4 software operations, got %+v %v", runs, err)
	}
	if !strings.Contains(runs.Items[0].Error, "integrity verification failed") {
		t.Fatalf("expected safe integrity error message, got: %+v", runs.Items[0])
	}
}

func TestBuildWinGetManifestURLAndTransient404Preservation(t *testing.T) {
	base, _ := url.Parse("https://cdn.winget.microsoft.com/cache")
	got, ok := buildWinGetManifestURL(base, "manifests/a/Arm/Tool/10 2020#1/16cd")
	if !ok || got != "https://cdn.winget.microsoft.com/cache/manifests/a/Arm/Tool/10%202020%231/16cd" {
		t.Fatalf("unexpected escaped manifest URL: ok=%v got=%q", ok, got)
	}
	for _, bad := range []string{
		"",
		"other/a/b/c/d",
		"manifests/a/../secret/1.0/16cd",
		"manifests/a/b/c/1.0/16cd?x=1",
		"manifests\\a\\b\\c\\1.0\\16cd",
	} {
		if u, ok := buildWinGetManifestURL(base, bad); ok {
			t.Fatalf("expected invalid manifest path %q to be rejected, got %q", bad, u)
		}
	}

	// Verify transient 404 on an updated WinGet manifest preserves the prior icon
	// and old SourceHash so the subsequent sync retries and updates cleanly.
	ctx, s, conn := testService(t)
	iconV1 := strings.Repeat("1", 64)
	iconV2 := strings.Repeat("2", 64)
	wingetTar, _ := buildSoftwareTarGz(t, map[string]string{
		"winget-pkgs-master/manifests/7/7zip/7zip/26.06/7zip.7zip.locale.en-US.yaml": "PackageIdentifier: 7zip.7zip\nPackageVersion: 26.06\nPackageLocale: en-US\nPublisher: Igor Pavlov\nPackageName: 7-Zip\nManifestType: defaultLocale\n",
	})
	brewJSON := `[{"token":"other-app","name":["Other App"],"version":"1.0","disabled":false}]`
	cfJSON := `{"version":1,"hashes":{"other-app":"` + strings.Repeat("a", 40) + `"}}`
	msix1 := buildSoftwareWinGetMSIX(t, []testWinGetIndexEntry{
		{id: "7zip.7zip", version: "26.06", path: "manifests/7/7zip/7zip/26.06/67fd", hash: "h1"},
	})
	msix2 := buildSoftwareWinGetMSIX(t, []testWinGetIndexEntry{
		{id: "7zip.7zip", version: "26.07", path: "manifests/7/7zip/7zip/26.07/7777", hash: "h2"},
	})

	var stage atomic.Int32 // 0=v1 OK, 1=v2 404, 2=v2 OK, 3=v2 503
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st := stage.Load()
		switch r.URL.Path {
		case "/winget.tar.gz":
			if r.Header.Get("If-None-Match") == `"wg"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"wg"`)
			_, _ = w.Write(wingetTar)
		case "/cask.json":
			if r.Header.Get("If-None-Match") == `"brew"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"brew"`)
			_, _ = w.Write([]byte(brewJSON))
		case "/caskflow.json":
			if r.Header.Get("If-None-Match") == `"cf"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"cf"`)
			_, _ = w.Write([]byte(cfJSON))
		case "/cache/source.msix":
			if st == 0 {
				w.Header().Set("ETag", `"m1"`)
				_, _ = w.Write(msix1)
				return
			}
			if st == 1 {
				w.Header().Set("ETag", `"m2"`)
				_, _ = w.Write(msix2)
				return
			}
			w.Header().Set("ETag", fmt.Sprintf(`"m%d"`, st+1))
			_, _ = w.Write(msix2)
		case "/cache/manifests/7/7zip/7zip/26.06/67fd":
			fmt.Fprintf(w, "Icons:\n- IconUrl: https://cdn.winget.microsoft.com/icons/%s.ico\n", iconV1)
		case "/cache/manifests/7/7zip/7zip/26.07/7777":
			if st == 1 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if st == 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			fmt.Fprintf(w, "Icons:\n- IconUrl: https://cdn.winget.microsoft.com/icons/%s.png\n", iconV2)
		default:
			if body, ok := syntheticWikidata[r.URL.Path]; ok {
				_, _ = w.Write([]byte(body))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	s.Software.SoftwareWinGetURL = upstream.URL + "/winget.tar.gz"
	s.Software.SoftwareWinGetIndexURL = upstream.URL + "/cache/source.msix"
	s.Software.SoftwareWinGetCacheBase = upstream.URL + "/cache"
	s.Software.SoftwareHomebrewURL = upstream.URL + "/cask.json"
	s.Software.SoftwareCaskFlowIconsURL = upstream.URL + "/caskflow.json"
	useSyntheticWikidata(s, upstream.URL)
	s.Software.SoftwareHTTP = upstream.Client()

	c, _ := s.DB.AIOConfig(ctx)
	c.SoftwareIncludeNVD = false
	c.SoftwareIncludeIcons = true
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}

	if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
		t.Fatalf("stage 0 sync failed: %v", err)
	}
	var poster string
	if err := conn.QueryRow(ctx, `SELECT poster_path FROM aiosources.aio_works WHERE software_key='winget:7zip.7zip'`).Scan(&poster); err != nil || poster != "winget:"+iconV1+".ico" {
		t.Fatalf("stage 0 unexpected poster %q err=%v", poster, err)
	}

	// Stage 1: v2 returns 404 -> sync succeeds, v1 icon stays intact (not pruned!).
	stage.Store(1)
	if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
		t.Fatalf("stage 1 sync failed: %v", err)
	}
	if err := conn.QueryRow(ctx, `SELECT poster_path FROM aiosources.aio_works WHERE software_key='winget:7zip.7zip'`).Scan(&poster); err != nil || poster != "winget:"+iconV1+".ico" {
		t.Fatalf("stage 1 dropped icon on transient 404: %q err=%v", poster, err)
	}

	// Stage 3: sustained 503 after retry updates the software, reports the missing icons and keeps v1 icon intact.
	stage.Store(3)
	if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
		t.Fatalf("stage 3 sync failed: %v", err)
	}
	if kind := softwareActivity(t, ctx, conn); kind != "software.icons_unavailable" {
		t.Fatalf("stage 3 activity = %q", kind)
	}
	if err := conn.QueryRow(ctx, `SELECT poster_path FROM aiosources.aio_works WHERE software_key='winget:7zip.7zip'`).Scan(&poster); err != nil || poster != "winget:"+iconV1+".ico" {
		t.Fatalf("stage 3 corrupted live icon after 503: %q err=%v", poster, err)
	}

	// Stage 2: v2 becomes 200 -> retried automatically because old source_hash was kept, updates to iconV2.
	stage.Store(2)
	if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
		t.Fatalf("stage 2 sync failed: %v", err)
	}
	if err := conn.QueryRow(ctx, `SELECT poster_path FROM aiosources.aio_works WHERE software_key='winget:7zip.7zip'`).Scan(&poster); err != nil || poster != "winget:"+iconV2+".png" {
		t.Fatalf("stage 2 failed to update retried manifest icon: got %q want %q err=%v", poster, "winget:"+iconV2+".png", err)
	}
}

func TestSoftwareSyncResumesInterruptedProjectionWithoutRedownloading(t *testing.T) {
	ctx, s, conn := testService(t)
	wingetTar, _ := buildSoftwareTarGz(t, map[string]string{
		"winget-pkgs-master/manifests/e/Example/ToolOne/1.0/Example.ToolOne.locale.en-US.yaml": "PackageIdentifier: Example.ToolOne\nPackageVersion: 1.0\nPackageLocale: en-US\nPublisher: Example\nPackageName: Tool One\nManifestType: defaultLocale\n",
		"winget-pkgs-master/manifests/e/Example/ToolTwo/1.0/Example.ToolTwo.locale.en-US.yaml": "PackageIdentifier: Example.ToolTwo\nPackageVersion: 1.0\nPackageLocale: en-US\nPublisher: Example\nPackageName: Tool Two\nManifestType: defaultLocale\n",
	})
	brewJSON := `[{"token":"other-app","name":["Other App"],"version":"1.0","disabled":false}]`

	var wingetCalls, brewCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/winget.tar.gz":
			if r.Header.Get("If-None-Match") == `"wg-resume"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			wingetCalls.Add(1)
			w.Header().Set("ETag", `"wg-resume"`)
			_, _ = w.Write(wingetTar)
		case "/cask.json":
			if r.Header.Get("If-None-Match") == `"brew-resume"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			brewCalls.Add(1)
			w.Header().Set("ETag", `"brew-resume"`)
			_, _ = w.Write([]byte(brewJSON))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	s.Software.SoftwareWinGetURL = upstream.URL + "/winget.tar.gz"
	s.Software.SoftwareHomebrewURL = upstream.URL + "/cask.json"
	s.Software.SoftwareHTTP = upstream.Client()

	c, _ := s.DB.AIOConfig(ctx)
	c.SoftwareEnabled = true
	c.SoftwareIncludeNVD = false
	c.SoftwareIncludeIcons = false
	// SaveConfig would wake automation(), whose own update makes this one busy.
	if err := s.DB.SetAIOConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
		t.Fatalf("initial software sync failed: %v", err)
	}
	st, err := s.DB.Metadata.Software.SoftwareStatus(ctx)
	if err != nil || st.Works != 3 || wingetCalls.Load() != 1 || brewCalls.Load() != 1 {
		t.Fatalf("unexpected initial software status: %+v wg=%d brew=%d err=%v", st, wingetCalls.Load(), brewCalls.Load(), err)
	}

	// Simulate an interruption right after projecting ToolOne while ToolTwo is
	// still pending in sw_catalog for the same merge_generation.
	if _, err = conn.Exec(ctx, `DELETE FROM aiosources.aio_works WHERE media_type='software' AND software_key='winget:example.tooltwo'`); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(ctx, `UPDATE aiosources.sw_sync_state SET needs_full_import=TRUE,merge_generation=$1,project_after='winget:example.toolone' WHERE singleton`, st.Generation); err != nil {
		t.Fatal(err)
	}
	due, err := s.DB.Metadata.Software.SoftwareDue(ctx, c.SoftwareMinutes)
	if err != nil || !due {
		t.Fatalf("interrupted software projection must make automatic sync due: due=%v err=%v", due, err)
	}
	if err := s.Software.SyncSoftware(ctx, "automatic"); err != nil {
		t.Fatalf("resumed software sync failed: %v", err)
	}
	if wingetCalls.Load() != 1 || brewCalls.Load() != 1 {
		t.Fatalf("resumed software sync re-downloaded unchanged sources: wg=%d brew=%d", wingetCalls.Load(), brewCalls.Load())
	}
	st, err = s.DB.Metadata.Software.SoftwareStatus(ctx)
	if err != nil || !st.Complete || st.Works != 3 || st.MergeGeneration != 0 || st.ProjectAfter != "" {
		t.Fatalf("unexpected software status after resume: %+v err=%v", st, err)
	}
}
