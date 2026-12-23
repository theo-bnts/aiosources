package software

import (
	"strings"
	"time"
	"unicode/utf8"
)

func sanitizeUTF8(s string) string {
	if s == "" || (!strings.ContainsRune(s, 0) && utf8.ValidString(s)) {
		return s
	}
	s = strings.ToValidUTF8(s, "")
	return strings.ReplaceAll(s, "\x00", "")
}

func sanitizeStrings(in []string) []string {
	if len(in) == 0 {
		return in
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if cleaned := strings.TrimSpace(sanitizeUTF8(s)); cleaned != "" {
			out = append(out, cleaned)
		}
	}
	return out
}

func sanitizeSourceEntry(e SourceEntry) SourceEntry {
	e.Name = strings.TrimSpace(sanitizeUTF8(e.Name))
	e.Vendor = strings.TrimSpace(sanitizeUTF8(e.Vendor))
	e.VendorNorm = strings.TrimSpace(sanitizeUTF8(e.VendorNorm))
	e.ProductNorm = strings.TrimSpace(sanitizeUTF8(e.ProductNorm))
	e.Description = strings.TrimSpace(sanitizeUTF8(e.Description))
	e.License = strings.TrimSpace(sanitizeUTF8(e.License))
	e.LatestVersion = strings.TrimSpace(sanitizeUTF8(e.LatestVersion))
	e.HomepageKey = strings.TrimSpace(sanitizeUTF8(e.HomepageKey))
	e.Platforms = sanitizeStrings(e.Platforms)
	e.Tags = sanitizeStrings(e.Tags)
	e.Languages = sanitizeStrings(e.Languages)
	e.Aliases = sanitizeStrings(e.Aliases)
	return e
}

// SourceEntry is a normalized, source-scoped software product record stored in
// sw_source_entries before deterministic cross-source merging and projection.
type SourceEntry struct {
	Source         string // "nvd", "winget", "homebrew"
	ExternalID     string // canonical CPE 2.3 product id, WinGet ID, or Homebrew cask token
	Part           string // "a" (application) or "o" (operating system)
	Name           string
	Vendor         string
	VendorNorm     string
	ProductNorm    string
	Description    string
	License        string
	LatestVersion  string
	HomepageKey    string
	Platforms      []string
	Tags           []string
	Languages      []string
	Aliases        []string
	IsPlugin       bool
	LastModifiedAt *time.Time
}
