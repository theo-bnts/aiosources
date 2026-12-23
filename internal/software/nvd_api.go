package software

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"time"
)

// NVDAPIResponse captures one page from the NVD CPE 2.0 REST API.
type NVDAPIResponse struct {
	ResultsPerPage      int
	StartIndex          int
	TotalResults        int
	ProductCount        int
	Entries             []SourceEntry
	SkippedDeprecated   int
	SkippedHardware     int
	InvalidProducts     int
	LatestModified      *time.Time
	LatestDeprecation   *time.Time
	UndatedDeprecations bool
}

// ParseNVDAPIResponse decodes one paginated NVD CPE 2.0 REST API response and
// aggregates active (part, vendor, product) entries.
func ParseNVDAPIResponse(r io.Reader) (NVDAPIResponse, error) {
	var raw struct {
		ResultsPerPage *int                `json:"resultsPerPage"`
		StartIndex     *int                `json:"startIndex"`
		TotalResults   *int                `json:"totalResults"`
		Products       []nvdProductWrapper `json:"products"`
	}
	dec := json.NewDecoder(r)
	if err := dec.Decode(&raw); err != nil {
		return NVDAPIResponse{}, err
	}
	if err := requireJSONEnd(dec); err != nil {
		return NVDAPIResponse{}, err
	}
	if raw.ResultsPerPage == nil || raw.StartIndex == nil || raw.TotalResults == nil || raw.Products == nil {
		return NVDAPIResponse{}, errors.New("NVD CPE page is missing pagination or product data")
	}
	out := NVDAPIResponse{
		ResultsPerPage: *raw.ResultsPerPage,
		StartIndex:     *raw.StartIndex,
		TotalResults:   *raw.TotalResults,
		ProductCount:   len(raw.Products),
	}
	if out.ResultsPerPage < 0 || out.StartIndex < 0 || out.TotalResults < out.StartIndex ||
		out.ProductCount != min(out.ResultsPerPage, out.TotalResults-out.StartIndex) ||
		(out.StartIndex < out.TotalResults && out.ProductCount == 0) {
		return NVDAPIResponse{}, errors.New("incomplete NVD CPE page")
	}
	agg := make(map[string]*nvdAggregate, len(raw.Products))
	for _, w := range raw.Products {
		c, ok := ParseCPE23(w.CPE.CPEName)
		if w.CPE.Deprecated {
			out.SkippedDeprecated++
			if ok && c.Part != "h" {
				if modified, ok := parseNVDTime(w.CPE.LastModified); !ok {
					out.UndatedDeprecations = true
				} else if out.LatestDeprecation == nil || modified.After(*out.LatestDeprecation) {
					out.LatestDeprecation = &modified
				}
			}
			continue
		}
		if !ok {
			out.InvalidProducts++
			continue
		}
		if c.Part == "h" {
			out.SkippedHardware++
			continue
		}
		key := c.CanonicalID()
		if key == "" {
			out.InvalidProducts++
			continue
		}
		item, exists := agg[key]
		if !exists {
			item = newNVDAggregate(c)
			agg[key] = item
		}
		modified, _ := parseNVDTime(w.CPE.LastModified)
		item.absorb(c, w.CPE, modified)
		if item.entry.LastModifiedAt != nil && (out.LatestModified == nil || item.entry.LastModifiedAt.After(*out.LatestModified)) {
			ts := *item.entry.LastModifiedAt
			out.LatestModified = &ts
		}
	}
	out.Entries = make([]SourceEntry, 0, len(agg))
	for _, item := range agg {
		out.Entries = append(out.Entries, item.finalize())
	}
	slices.SortFunc(out.Entries, func(a, b SourceEntry) int {
		return strings.Compare(a.ExternalID, b.ExternalID)
	})
	return out, nil
}
