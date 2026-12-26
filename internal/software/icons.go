package software

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

const (
	// IconProviderWinGet identifies icons hosted on Microsoft's official WinGet
	// CDN (https://cdn.winget.microsoft.com/icons/<sha256>.<ext>).
	IconProviderWinGet = "winget"

	// IconProviderCaskFlow identifies 256x256 PNG icons published on the
	// alielsokary/CaskFlow icons branch (MIT).
	IconProviderCaskFlow = "caskflow"

	// IconProviderWikidata identifies Wikidata items (CC0) and their Wikimedia
	// Commons image, limited to the images that require no attribution.
	IconProviderWikidata = "wikidata"

	maxCaskFlowIndexBytes = 32 << 20  // 32 MiB JSON guard
	maxWinGetIndexDBBytes = 512 << 20 // 512 MiB decompressed SQLite guard
	maxWinGetPathDepth    = 16
)

// IconEntry stores lightweight remote icon availability metadata (zero image
// bytes). For WinGet and Wikidata, IconRef may be empty while SourceHash records
// that the latest version of the entry has already been inspected.
type IconEntry struct {
	Provider   string   // "winget", "caskflow" or "wikidata"
	ExternalID string   // lowercase WinGet PackageIdentifier, Homebrew Cask token or Wikidata item
	IconRef    string   // "winget:<sha256>.<ext>", "caskflow:<token>", "wikidata:<thumbnail>", or ""
	SourceHash string   // WinGet manifest SHA-256 hex, CaskFlow Git blob SHA-1 hex or Wikidata image list
	Name       string   // Wikidata only: its items have no package identifier
	Aliases    []string // Wikidata only
}

// WinGetIndexManifest describes the latest compiled manifest location for one
// WinGet package from Microsoft's source.msix index.
type WinGetIndexManifest struct {
	PackageID    string // lowercase validated WinGet PackageIdentifier
	Version      string
	ManifestPath string // validated relative path under manifests/
	ManifestHash string // lowercase hex SHA-256 hash
}

type caskFlowIconsPayload struct {
	Version *int              `json:"version"`
	Hashes  map[string]string `json:"hashes"`
}

// ParseCaskFlowIcons parses CaskFlow's icons.json manifest
// ({"version": 1, "hashes": {"<cask-token>": "<git-blob-sha1>"}}) and returns
// deterministically ordered IconEntry records keyed by validated Homebrew Cask
// token.
func ParseCaskFlowIcons(r io.Reader) (entries []IconEntry, skipped int64, err error) {
	limited := &io.LimitedReader{R: r, N: maxCaskFlowIndexBytes + 1}
	var payload caskFlowIconsPayload
	dec := json.NewDecoder(limited)
	if err := dec.Decode(&payload); err != nil {
		return nil, 0, fmt.Errorf("decode caskflow icons manifest: %w", err)
	}
	if limited.N == 0 {
		return nil, 0, errors.New("caskflow icons manifest exceeds size limit")
	}
	if err := requireJSONEnd(dec); err != nil {
		return nil, 0, err
	}
	if payload.Version == nil || *payload.Version != 1 {
		return nil, 0, errors.New("unsupported caskflow icons manifest version")
	}
	if payload.Hashes == nil {
		return nil, 0, errors.New("caskflow icons manifest is missing hashes")
	}

	seen := make(map[string]struct{}, len(payload.Hashes))
	entries = make([]IconEntry, 0, len(payload.Hashes))
	for rawToken, rawHash := range payload.Hashes {
		token := HomebrewCask(rawToken)
		if token == "" {
			skipped++
			continue
		}
		ref := ValidIconRef(IconProviderCaskFlow + ":" + token)
		if ref == "" {
			skipped++
			continue
		}
		hash := strings.ToLower(strings.TrimSpace(rawHash))
		if hash != "" && (len(hash) != 40 || !isHex(hash)) {
			skipped++
			continue
		}
		if _, dup := seen[token]; dup {
			continue
		}
		seen[token] = struct{}{}
		entries = append(entries, IconEntry{
			Provider:   IconProviderCaskFlow,
			ExternalID: token,
			IconRef:    ref,
			SourceHash: hash,
		})
	}
	if len(entries) == 0 {
		return nil, skipped, errors.New("caskflow icons manifest contains no usable icons")
	}
	slices.SortFunc(entries, func(a, b IconEntry) int {
		return strings.Compare(a.ExternalID, b.ExternalID)
	})
	return entries, skipped, nil
}

// ParseWinGetSourceMSIX extracts Public/index.db from Microsoft's WinGet
// source.msix ZIP archive into a temporary file, scans it with the pure-Go
// read-only SQLite reader, and returns the latest manifest path and hash per
// validated WinGet package identifier.
func ParseWinGetSourceMSIX(ctx context.Context, r io.ReaderAt, size int64) ([]WinGetIndexManifest, int64, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, 0, fmt.Errorf("open winget source.msix: %w", err)
	}
	var indexFile *zip.File
	for _, f := range zr.File {
		normalized := strings.ReplaceAll(strings.TrimPrefix(f.Name, "./"), "\\", "/")
		if strings.EqualFold(normalized, "Public/index.db") {
			indexFile = f
			break
		}
	}
	if indexFile == nil {
		return nil, 0, errors.New("winget source.msix is missing Public/index.db")
	}
	if indexFile.UncompressedSize64 > maxWinGetIndexDBBytes {
		return nil, 0, errors.New("winget index.db exceeds size limit")
	}
	rc, err := indexFile.Open()
	if err != nil {
		return nil, 0, fmt.Errorf("open winget index.db entry: %w", err)
	}
	defer rc.Close()

	tmp, err := os.CreateTemp("", "aiosources-winget-index-*.db")
	if err != nil {
		return nil, 0, fmt.Errorf("create temp winget index file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()

	written, err := io.Copy(tmp, io.LimitReader(rc, maxWinGetIndexDBBytes+1))
	if err != nil {
		return nil, 0, fmt.Errorf("extract winget index.db: %w", err)
	}
	if written > maxWinGetIndexDBBytes {
		return nil, 0, errors.New("winget index.db exceeds size limit")
	}
	return parseWinGetIndexDB(ctx, tmp, written)
}

type wingetPathPart struct {
	parent int64
	part   string
}

func parseWinGetIndexDB(ctx context.Context, r io.ReaderAt, size int64) ([]WinGetIndexManifest, int64, error) {
	db, err := openSQLiteReader(r, size)
	if err != nil {
		return nil, 0, err
	}
	tables, err := db.tables(ctx)
	if err != nil {
		return nil, 0, err
	}
	idsTbl, ok := tables["ids"]
	if !ok {
		return nil, 0, errors.New("winget index.db missing ids table")
	}
	versionsTbl, ok := tables["versions"]
	if !ok {
		return nil, 0, errors.New("winget index.db missing versions table")
	}
	pathpartsTbl, ok := tables["pathparts"]
	if !ok {
		return nil, 0, errors.New("winget index.db missing pathparts table")
	}
	manifestTbl, ok := tables["manifest"]
	if !ok {
		return nil, 0, errors.New("winget index.db missing manifest table")
	}

	idCol, ok := tableColumn(idsTbl, "id", 1)
	if !ok {
		return nil, 0, errors.New("winget index.db ids table missing id column")
	}
	verCol, ok := tableColumn(versionsTbl, "version", 1)
	if !ok {
		return nil, 0, errors.New("winget index.db versions table missing version column")
	}
	ppParentCol, ok := tableColumn(pathpartsTbl, "parent", 1)
	if !ok {
		return nil, 0, errors.New("winget index.db pathparts table missing parent column")
	}
	ppPartCol, ok := tableColumn(pathpartsTbl, "pathpart", 2)
	if !ok {
		return nil, 0, errors.New("winget index.db pathparts table missing pathpart column")
	}
	mIDCol, ok := tableColumn(manifestTbl, "id", 1)
	if !ok {
		return nil, 0, errors.New("winget index.db manifest table missing id column")
	}
	mVerCol, ok := tableColumn(manifestTbl, "version", 4)
	if !ok {
		return nil, 0, errors.New("winget index.db manifest table missing version column")
	}
	mPathCol, ok := tableColumn(manifestTbl, "pathpart", 6)
	if !ok {
		return nil, 0, errors.New("winget index.db manifest table missing pathpart column")
	}
	mHashCol, hasHashCol := tableColumn(manifestTbl, "hash", 7)

	ids := make(map[int64]string, 16384)
	if err := db.scanTable(ctx, idsTbl.rootPage, func(rowid int64, cols []sqliteValue) error {
		if idCol < len(cols) && cols[idCol].kind == sqliteText {
			if valid := WinGetID(cols[idCol].s); valid != "" {
				ids[rowid] = strings.ToLower(valid)
			}
		}
		return nil
	}); err != nil {
		return nil, 0, fmt.Errorf("scan winget ids: %w", err)
	}

	versions := make(map[int64]string, 65536)
	if err := db.scanTable(ctx, versionsTbl.rootPage, func(rowid int64, cols []sqliteValue) error {
		if verCol < len(cols) && cols[verCol].kind == sqliteText {
			versions[rowid] = strings.TrimSpace(sanitizeUTF8(cols[verCol].s))
		}
		return nil
	}); err != nil {
		return nil, 0, fmt.Errorf("scan winget versions: %w", err)
	}

	pathParts := make(map[int64]wingetPathPart, 65536)
	if err := db.scanTable(ctx, pathpartsTbl.rootPage, func(rowid int64, cols []sqliteValue) error {
		if ppPartCol >= len(cols) || cols[ppPartCol].kind != sqliteText {
			return nil
		}
		var parent int64
		if ppParentCol < len(cols) && cols[ppParentCol].kind == sqliteInt && cols[ppParentCol].i > 0 {
			parent = cols[ppParentCol].i
		}
		pathParts[rowid] = wingetPathPart{parent: parent, part: cols[ppPartCol].s}
		return nil
	}); err != nil {
		return nil, 0, fmt.Errorf("scan winget pathparts: %w", err)
	}

	type candidate struct {
		version string
		pathID  int64
		hash    []byte
	}
	best := make(map[string]candidate, len(ids))
	var skipped int64
	if err := db.scanTable(ctx, manifestTbl.rootPage, func(_ int64, cols []sqliteValue) error {
		if mIDCol >= len(cols) || mVerCol >= len(cols) || mPathCol >= len(cols) ||
			cols[mIDCol].kind != sqliteInt || cols[mVerCol].kind != sqliteInt || cols[mPathCol].kind != sqliteInt {
			skipped++
			return nil
		}
		pkgID, ok := ids[cols[mIDCol].i]
		if !ok {
			skipped++
			return nil
		}
		ver := versions[cols[mVerCol].i]
		pathID := cols[mPathCol].i
		if pathID <= 0 {
			skipped++
			return nil
		}
		var hashBytes []byte
		if hasHashCol && mHashCol < len(cols) && cols[mHashCol].kind == sqliteBlob && len(cols[mHashCol].b) > 0 {
			hashBytes = cols[mHashCol].b
		}
		prev, exists := best[pkgID]
		if !exists {
			best[pkgID] = candidate{version: ver, pathID: pathID, hash: hashBytes}
			return nil
		}
		cmp := CompareVersions(ver, prev.version)
		if cmp > 0 || (cmp == 0 && pathID > prev.pathID) {
			best[pkgID] = candidate{version: ver, pathID: pathID, hash: hashBytes}
		}
		return nil
	}); err != nil {
		return nil, 0, fmt.Errorf("scan winget manifests: %w", err)
	}

	out := make([]WinGetIndexManifest, 0, len(best))
	var segBuf [maxWinGetPathDepth]string
	for pkgID, cand := range best {
		fullPath, ok := resolveWinGetPath(pathParts, cand.pathID, segBuf[:0])
		if !ok {
			skipped++
			continue
		}
		if _, valid := ValidWinGetManifestPath(fullPath); !valid {
			skipped++
			continue
		}
		hashHex := ""
		if len(cand.hash) > 0 && len(cand.hash) <= 64 {
			hashHex = hex.EncodeToString(cand.hash)
		} else {
			sum := sha256.Sum256([]byte(cand.version + "\x00" + fullPath))
			hashHex = hex.EncodeToString(sum[:])
		}
		out = append(out, WinGetIndexManifest{
			PackageID:    pkgID,
			Version:      cand.version,
			ManifestPath: fullPath,
			ManifestHash: hashHex,
		})
	}
	if len(out) == 0 {
		return nil, skipped, errors.New("winget index.db contains no usable manifests")
	}
	slices.SortFunc(out, func(a, b WinGetIndexManifest) int {
		return strings.Compare(a.PackageID, b.PackageID)
	})
	return out, skipped, nil
}

func tableColumn(tbl sqliteTableInfo, name string, fallback int) (int, bool) {
	if len(tbl.columns) > 0 {
		idx, ok := tbl.columns[strings.ToLower(name)]
		return idx, ok
	}
	return fallback, fallback >= 0
}

func resolveWinGetPath(parts map[int64]wingetPathPart, leafID int64, buf []string) (string, bool) {
	cur := leafID
	for steps := 0; cur > 0; steps++ {
		if steps >= maxWinGetPathDepth {
			return "", false
		}
		p, ok := parts[cur]
		if !ok {
			return "", false
		}
		buf = append(buf, p.part)
		if p.parent == cur {
			return "", false
		}
		cur = p.parent
	}
	if len(buf) == 0 {
		return "", false
	}
	slices.Reverse(buf)
	return strings.Join(buf, "/"), true
}

type wingetIconYAML struct {
	IconURL        string `yaml:"IconUrl"`
	IconFileType   string `yaml:"IconFileType"`
	IconResolution string `yaml:"IconResolution"`
	IconTheme      string `yaml:"IconTheme"`
}

type wingetMergedManifestIconsYAML struct {
	Icons        []wingetIconYAML `yaml:"Icons"`
	Localization []struct {
		Icons []wingetIconYAML `yaml:"Icons"`
	} `yaml:"Localization"`
}

type scoredWinGetIcon struct {
	ref      string
	typeRank int
	theme    int
	res      int
	topLevel bool
}

// ParseWinGetManifestIcon extracts the best official Microsoft WinGet CDN icon
// reference ("winget:<sha256>.<ext>") from a compiled merged WinGet manifest.
// Arbitrary external IconUrl hosts are strictly rejected.
func ParseWinGetManifestIcon(data []byte) string {
	if len(data) == 0 || !bytes.Contains(data, []byte("IconUrl")) {
		return ""
	}
	var doc wingetMergedManifestIconsYAML
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return ""
	}
	var best scoredWinGetIcon
	consider := func(item wingetIconYAML, topLevel bool) {
		ref := ParseWinGetIconURL(item.IconURL)
		if ref == "" {
			return
		}
		cand := scoredWinGetIcon{
			ref:      ref,
			typeRank: wingetIconTypeRank(item.IconFileType, ref),
			theme:    wingetIconThemeRank(item.IconTheme),
			res:      wingetIconResolutionRank(item.IconResolution),
			topLevel: topLevel,
		}
		if best.ref == "" || compareWinGetIcon(cand, best) > 0 {
			best = cand
		}
	}
	for _, icon := range doc.Icons {
		consider(icon, true)
	}
	for _, loc := range doc.Localization {
		for _, icon := range loc.Icons {
			consider(icon, false)
		}
	}
	return best.ref
}

func wingetIconTypeRank(fileType, ref string) int {
	ext := strings.ToLower(strings.TrimSpace(fileType))
	if ext == "" {
		if dot := strings.LastIndexByte(ref, '.'); dot >= 0 {
			ext = ref[dot+1:]
		}
	}
	switch ext {
	case "png":
		return 3
	case "ico":
		return 2
	case "jpeg", "jpg":
		return 1
	default:
		return 0
	}
}

func wingetIconThemeRank(theme string) int {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case "", "default":
		return 4
	case "light":
		return 3
	case "dark":
		return 2
	case "highcontrast":
		return 1
	default:
		return 0
	}
}

func wingetIconResolutionRank(resolution string) int {
	s := strings.ToLower(strings.TrimSpace(resolution))
	if s == "" || s == "custom" {
		// Multi-resolution ICO containers use "custom" and commonly include up to 256x256.
		return 192
	}
	wStr, hStr, ok := strings.Cut(s, "x")
	if !ok {
		return 0
	}
	w, errW := strconv.Atoi(wStr)
	h, errH := strconv.Atoi(hStr)
	if errW != nil || errH != nil || w <= 0 || h <= 0 {
		return 0
	}
	return min(w, h)
}

func compareWinGetIcon(a, b scoredWinGetIcon) int {
	if a.typeRank != b.typeRank {
		return a.typeRank - b.typeRank
	}
	if a.theme != b.theme {
		return a.theme - b.theme
	}
	if a.res != b.res {
		return a.res - b.res
	}
	if a.topLevel != b.topLevel {
		if a.topLevel {
			return 1
		}
		return -1
	}
	// Deterministic lexicographical tie-breaker (smaller ref wins).
	return strings.Compare(b.ref, a.ref)
}
