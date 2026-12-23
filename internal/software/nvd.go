package software

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ErrNVDChecksumMismatch reports that a streamed nvdcpe-2.0.tar.gz archive did
// not match the SHA-256 digest published in nvdcpe-2.0.meta.
var ErrNVDChecksumMismatch = errors.New("nvd archive sha256 mismatch")

const (
	// MaxNVDIncrementalWindow defines the safe maximum checkpoint age before
	// switching automatically to a full nvdcpe-2.0.tar.gz re-import (NVD API
	// caps individual requests at 120 days).
	MaxNVDIncrementalWindow = 110 * 24 * time.Hour

	// MaxNVDIncrementalResults bounds the volume of incremental CPE records
	// before preferring a full compressed snapshot re-import.
	MaxNVDIncrementalResults = 50000
)

// NVDMeta holds parsed metadata from nvdcpe-2.0.meta.
type NVDMeta struct {
	LastModifiedRaw string
	LastModifiedAt  *time.Time
	Size            int64
	ZipSize         int64
	GzSize          int64
	SHA256          string
}

// ParseNVDMeta parses NIST NVD's key:value .meta feed descriptor.
func ParseNVDMeta(r io.Reader) (NVDMeta, error) {
	var meta NVDMeta
	scanner := bufio.NewScanner(io.LimitReader(r, 64*1024))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.TrimSpace(val)
		switch key {
		case "lastmodifieddate":
			meta.LastModifiedRaw = val
			if ts, ok := parseNVDTime(val); ok {
				meta.LastModifiedAt = &ts
			}
		case "size":
			meta.Size, _ = strconv.ParseInt(val, 10, 64)
		case "zipsize":
			meta.ZipSize, _ = strconv.ParseInt(val, 10, 64)
		case "gzsize":
			meta.GzSize, _ = strconv.ParseInt(val, 10, 64)
		case "sha256":
			low := strings.ToLower(val)
			if len(low) == 64 && isHex(low) {
				meta.SHA256 = low
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return NVDMeta{}, err
	}
	if meta.SHA256 == "" {
		return NVDMeta{}, errors.New("nvd meta file is missing a valid sha256")
	}
	return meta, nil
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func parseNVDTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.000",
		"2006-01-02T15:04:05",
		"2006-01-02T15:04:05.000-07:00",
		"2006-01-02T15:04:05-07:00",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// NVDDumpStats summarizes a streamed nvdcpe-2.0.tar.gz import.
type NVDDumpStats struct {
	ProductsProcessed int64
	EntriesEmitted    int64
	SkippedDeprecated int64
	SkippedHardware   int64
	InvalidProducts   int64
	LatestModified    *time.Time
	ContentSHA256     string
	TarSHA256         string
	GzSHA256          string
}

type nvdProductWrapper struct {
	CPE nvdCPEPayload `json:"cpe"`
}

type nvdCPEPayload struct {
	Deprecated   bool          `json:"deprecated"`
	CPEName      string        `json:"cpeName"`
	LastModified string        `json:"lastModified"`
	Titles       []nvdCPETitle `json:"titles"`
	Refs         []nvdCPERef   `json:"refs"`
}

type nvdCPETitle struct {
	Title string `json:"title"`
	Lang  string `json:"lang"`
}

type nvdCPERef struct {
	Ref  string `json:"ref"`
	Type string `json:"type"`
}

type nvdAggregate struct {
	entry           SourceEntry
	hasNonPlugin    bool
	hasEnglishTitle bool
}

func (a *nvdAggregate) absorb(c CPE23, p nvdCPEPayload, modified time.Time) {
	var refs []string
	var bestHomepage string
	var fallbackHomepage string
	for _, r := range p.Refs {
		if r.Ref == "" {
			continue
		}
		refs = append(refs, r.Ref)
		if key := CanonicalHomepageKey(r.Ref); key != "" {
			t := strings.ToLower(strings.TrimSpace(r.Type))
			if t == "product" || t == "project" {
				if bestHomepage == "" {
					bestHomepage = key
				}
			} else if t == "vendor" || t == "" {
				if fallbackHomepage == "" {
					fallbackHomepage = key
				}
			}
		}
	}
	if a.entry.HomepageKey == "" {
		if bestHomepage != "" {
			a.entry.HomepageKey = bestHomepage
		} else if fallbackHomepage != "" {
			a.entry.HomepageKey = fallbackHomepage
		}
	}

	var rawTitle string
	isEnglish := false
	for _, t := range p.Titles {
		lang := strings.ToLower(strings.TrimSpace(t.Lang))
		if lang == "en" || strings.HasPrefix(lang, "en-") || strings.HasPrefix(lang, "en_") {
			rawTitle = strings.TrimSpace(t.Title)
			isEnglish = true
			break
		}
		if rawTitle == "" && strings.TrimSpace(t.Title) != "" {
			rawTitle = strings.TrimSpace(t.Title)
		}
	}
	cleanedTitle := CleanCPETitle(rawTitle, c.Vendor, c.Product)
	if a.entry.Name == "" || (!a.hasEnglishTitle && isEnglish && cleanedTitle != "") {
		a.entry.Name = productTitle(cleanedTitle, c.Product)
		a.hasEnglishTitle = isEnglish
	}
	if cleanedTitle != "" && cleanedTitle != a.entry.Name && len(a.entry.Aliases) < 12 && !slices.Contains(a.entry.Aliases, cleanedTitle) {
		a.entry.Aliases = append(a.entry.Aliases, cleanedTitle)
	}
	if c.Version != "" && CompareVersions(c.Version, a.entry.LatestVersion) > 0 {
		a.entry.LatestVersion = c.Version
	}
	for _, plat := range PlatformsFromCPE(c, rawTitle) {
		if !slices.Contains(a.entry.Platforms, plat) {
			a.entry.Platforms = append(a.entry.Platforms, plat)
		}
	}
	if c.Language != "" && len(c.Language) <= 8 && !slices.Contains(a.entry.Languages, c.Language) && len(a.entry.Languages) < 16 {
		a.entry.Languages = append(a.entry.Languages, c.Language)
	}
	if !IsPluginOrLibrary(c, rawTitle, refs) {
		a.hasNonPlugin = true
	}
	if !modified.IsZero() && (a.entry.LastModifiedAt == nil || modified.After(*a.entry.LastModifiedAt)) {
		a.entry.LastModifiedAt = &modified
	}
}

func newNVDAggregate(c CPE23) *nvdAggregate {
	vendor := HumanizeCPEToken(c.Vendor)
	return &nvdAggregate{
		entry: SourceEntry{
			Source:      "nvd",
			ExternalID:  c.CanonicalID(),
			Part:        c.Part,
			Vendor:      vendor,
			VendorNorm:  VendorNorm(c.Vendor),
			ProductNorm: ProductNorm(HumanizeCPEToken(c.Product), vendor),
			Platforms:   []string{},
			Tags:        []string{},
			Languages:   []string{},
			Aliases:     []string{},
		},
	}
}

func (a *nvdAggregate) finalize() SourceEntry {
	e := a.entry
	if e.Name == "" {
		e.Name = CleanCPETitle("", e.Vendor, e.ProductNorm)
	}
	if e.ProductNorm == "" {
		e.ProductNorm = ProductNorm(e.Name, e.Vendor)
	}
	e.IsPlugin = !a.hasNonPlugin
	slices.Sort(e.Platforms)
	slices.Sort(e.Languages)
	return sanitizeSourceEntry(e)
}

// StreamNVDDump streams nvdcpe-2.0.tar.gz without loading the archive into RAM,
// verifies SHA-256 (matching the concatenated archive file payloads reported by
// NIST nvdcpe-2.0.meta, as well as the uncompressed tar or compressed tar.gz
// checksum), aggregates active (part, vendor, product) entries, and emits
// bounded batches.
func StreamNVDDump(ctx context.Context, r io.Reader, expectedSHA256 string, batchSize int, emit func([]SourceEntry) error) (NVDDumpStats, error) {
	if batchSize <= 0 {
		batchSize = 1000
	}
	gzHasher := sha256.New()
	rawTee := io.TeeReader(r, gzHasher)
	gzReader, err := gzip.NewReader(rawTee)
	if err != nil {
		return NVDDumpStats{}, fmt.Errorf("open nvd gzip archive: %w", err)
	}
	defer gzReader.Close()

	tarHasher := sha256.New()
	tarTee := io.TeeReader(gzReader, tarHasher)
	tr := tar.NewReader(tarTee)
	contentHasher := sha256.New()

	var stats NVDDumpStats
	agg := make(map[string]*nvdAggregate, min(batchSize+16, 4096))
	var lastKey string

	flush := func(keepLast bool) error {
		if len(agg) == 0 {
			return nil
		}
		batch := make([]SourceEntry, 0, len(agg))
		for key, item := range agg {
			if keepLast && key == lastKey {
				continue
			}
			batch = append(batch, item.finalize())
			delete(agg, key)
		}
		if len(batch) == 0 {
			return nil
		}
		if err := emit(batch); err != nil {
			return err
		}
		stats.EntriesEmitted += int64(len(batch))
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
			return stats, fmt.Errorf("read nvd tar header: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		entryReader := io.TeeReader(tr, contentHasher)
		if strings.HasSuffix(strings.ToLower(hdr.Name), ".json") {
			if err := streamNVDJSONProducts(ctx, entryReader, func(p nvdCPEPayload) error {
				stats.ProductsProcessed++
				modified, validTime := parseNVDTime(p.LastModified)
				if validTime && (stats.LatestModified == nil || modified.After(*stats.LatestModified)) {
					stats.LatestModified = &modified
				}
				if p.Deprecated {
					stats.SkippedDeprecated++
					return nil
				}
				c, ok := ParseCPE23(p.CPEName)
				if !ok {
					stats.InvalidProducts++
					return nil
				}
				if c.Part == "h" {
					stats.SkippedHardware++
					return nil
				}
				key := c.CanonicalID()
				if key == "" {
					stats.InvalidProducts++
					return nil
				}
				item, exists := agg[key]
				if !exists {
					item = newNVDAggregate(c)
					agg[key] = item
				}
				item.absorb(c, p, modified)
				lastKey = key
				if len(agg) > batchSize {
					return flush(true)
				}
				return nil
			}); err != nil {
				return stats, err
			}
		}
		// Drain any trailing bytes (e.g. final newline after JSON object) so
		// contentHasher covers 100% of every regular file payload in the tar.
		if _, err := io.Copy(io.Discard, entryReader); err != nil {
			return stats, fmt.Errorf("drain nvd tar entry %s: %w", hdr.Name, err)
		}
	}

	// Drain any trailing padding so content, tar and gzip checksums cover full EOF.
	if _, err := io.Copy(io.Discard, tarTee); err != nil {
		return stats, fmt.Errorf("drain nvd gzip stream: %w", err)
	}
	if _, err := io.Copy(io.Discard, rawTee); err != nil {
		return stats, fmt.Errorf("drain nvd raw stream: %w", err)
	}
	stats.ContentSHA256 = hex.EncodeToString(contentHasher.Sum(nil))
	stats.TarSHA256 = hex.EncodeToString(tarHasher.Sum(nil))
	stats.GzSHA256 = hex.EncodeToString(gzHasher.Sum(nil))

	if expected := strings.ToLower(strings.TrimSpace(expectedSHA256)); expected != "" {
		if stats.ContentSHA256 != expected && stats.TarSHA256 != expected && stats.GzSHA256 != expected {
			return stats, fmt.Errorf("%w: expected %s", ErrNVDChecksumMismatch, expected)
		}
	}
	if err := flush(false); err != nil {
		return stats, err
	}
	if stats.EntriesEmitted == 0 {
		return stats, errors.New("NVD CPE archive contains no usable products")
	}
	return stats, nil
}

func streamNVDJSONProducts(ctx context.Context, r io.Reader, handle func(nvdCPEPayload) error) error {
	dec := json.NewDecoder(r)
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return errors.New("expected nvd json object")
	}
	hasProducts := false
	for dec.More() {
		if err := ctx.Err(); err != nil {
			return err
		}
		keyTok, err := dec.Token()
		if err != nil {
			return err
		}
		key, _ := keyTok.(string)
		if key != "products" {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return err
			}
			continue
		}
		if hasProducts {
			return errors.New("duplicate NVD products array")
		}
		hasProducts = true
		arrTok, err := dec.Token()
		if err != nil {
			return err
		}
		if delim, ok := arrTok.(json.Delim); !ok || delim != '[' {
			return errors.New("expected nvd products array")
		}
		for dec.More() {
			if err := ctx.Err(); err != nil {
				return err
			}
			var wrapper nvdProductWrapper
			if err := dec.Decode(&wrapper); err != nil {
				return err
			}
			if err := handle(wrapper.CPE); err != nil {
				return err
			}
		}
		// Consume closing ']'.
		if _, err := dec.Token(); err != nil {
			return err
		}
	}
	if _, err = dec.Token(); err != nil {
		return err
	}
	if !hasProducts {
		return errors.New("NVD CPE file is missing the products array")
	}
	return requireJSONEnd(dec)
}

func requireJSONEnd(dec *json.Decoder) error {
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected content after JSON document")
	}
	return nil
}
