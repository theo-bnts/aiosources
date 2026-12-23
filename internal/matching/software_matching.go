package matching

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
	"github.com/theo-bnts/aiosources/internal/software"
)

func ParseSoftwareRelease(r model.AIORecord) software.Release {
	return software.ParseRecord(r)
}

func decideSoftware(r model.AIORecord, p software.Release, find model.CandidateSearch) (model.AIOMatchResult, error) {
	r.Normalized = p.Normalized
	r.IdentificationType = "software"
	result := model.AIOMatchResult{Record: r, Status: "unmatched", Reason: "insufficient software evidence"}

	policy := r.MatchingPolicy
	if policy == (model.MatchingPolicy{}) {
		policy = model.DefaultMatchingPolicy()
	}
	if !policy.Valid() {
		result.Reason = "invalid identification policy"
		return result, nil
	}
	minimum := max(.92, float64(policy.MinimumSimilarity)/100)

	if r.SoftwareInformationPending {
		result.Reason = "software information not ready"
		return result, nil
	}
	if p.InvalidID {
		result.Reason = "conflicting or invalid software identifier"
		return result, nil
	}
	if p.Collection {
		result.Reason = "software bundle requires review"
		return result, nil
	}

	hasStrongID := p.SoftwareKey != "" || p.WinGetID != "" || p.HomebrewCask != "" || p.NVDCPE != ""
	if len([]rune(r.Normalized)) < 2 && !hasStrongID {
		return result, nil
	}

	titles := []string{}
	for _, reading := range p.Readings {
		titles = append(titles, model.TitleSpellings(reading.Title)...)
		if p.Vendor != "" {
			titles = append(titles, release.Normalize(p.Vendor+" "+reading.Title))
		}
	}
	filter := model.AIOCandidateFilter{
		Type:           "software",
		Title:          r.Normalized,
		Titles:         titles,
		SoftwareKey:    p.SoftwareKey,
		WinGetID:       p.WinGetID,
		HomebrewCask:   p.HomebrewCask,
		NVDCPE:         p.NVDCPE,
		SoftwareVendor: p.Vendor,
		ExactOnly:      true,
	}
	eligible := []softwareCandidate{}
	for {
		works, overflow, err := find(filter)
		if err != nil {
			return result, err
		}
		if overflow {
			result.Status, result.Reason = "ambiguous", "too many software candidates"
			return result, nil
		}
		for _, w := range works {
			if w.Type != "software" {
				continue
			}
			if c := newSoftwareCandidate(p, w); c.identified != "" || c.plausible(p, minimum) {
				eligible = append(eligible, c)
			}
		}
		// Similar names are expensive to find and only matter without an exact one.
		if len(eligible) > 0 || !filter.ExactOnly || hasStrongID || len([]rune(r.Normalized)) < 5 {
			break
		}
		filter.ExactOnly = false
	}
	if len(eligible) == 0 {
		return result, nil
	}
	slices.SortFunc(eligible, func(a, b softwareCandidate) int { return a.compare(b) })
	best := eligible[0]
	if best.alias && !best.vendor && best.identified == "" {
		// One word is often the generic alias of another product.
		return result, nil
	}
	for _, other := range eligible[1:] {
		if !best.outranks(other, float64(policy.AmbiguityMargin)/100) && !software.SameProduct(best.work, other.work) {
			result.Status, result.Reason = "ambiguous", "multiple matching software entries"
			return result, nil
		}
	}
	result.Status, result.Reason, result.Work = "matched", best.reason(), &best.work
	return result, nil
}

type softwareCandidate struct {
	work model.AIOWork
	// identified is the reason of a verified source identifier.
	identified string
	// reading is the index of the most complete reading with this exact name.
	reading        int
	exact, literal bool
	// alias marks a one-word name that is only a secondary name of the product.
	alias bool
	// vendor is named by the release; brand means the product has its name.
	vendor, brand                      bool
	otherVersion                       bool
	platformMatch, platformContradicts bool
	score                              float64
}

func newSoftwareCandidate(p software.Release, w model.AIOWork) softwareCandidate {
	c := softwareCandidate{work: w, reading: len(p.Readings)}
	names := append([]string{w.DisplayTitle}, w.Titles...)
	switch {
	case p.SoftwareKey != "" && w.SoftwareKey == p.SoftwareKey:
		c.identified = "verified software identifier"
	case p.WinGetID != "" && strings.EqualFold(w.Software.WinGetID, p.WinGetID):
		c.identified = "verified WinGet identifier"
	case p.HomebrewCask != "" && strings.EqualFold(w.Software.HomebrewCask, p.HomebrewCask):
		c.identified = "verified Homebrew Cask token"
	case p.NVDCPE != "" && strings.EqualFold(w.Software.NVDCPE, p.NVDCPE):
		c.identified = "verified NVD CPE identifier"
	}
	if len(p.Platforms) > 0 && len(w.Software.Platforms) > 0 {
		c.platformMatch = slices.ContainsFunc(p.Platforms, func(platform string) bool { return slices.Contains(w.Software.Platforms, platform) })
		c.platformContradicts = !c.platformMatch
	}
	product := func(name string) string { return software.ProductNorm(name, w.Software.Vendor) }
	for i, reading := range p.Readings {
		if !slices.ContainsFunc(names, func(name string) bool {
			return model.SameTitle(reading.Title, name) || model.SameTitle(product(reading.Title), product(name))
		}) {
			continue
		}
		c.reading, c.exact, c.score = i, true, 1
		normalized := release.Normalize(reading.Title)
		c.literal = slices.ContainsFunc(names, func(name string) bool { return release.Normalize(name) == normalized })
		c.alias = !strings.Contains(normalized, " ") && !model.SameTitle(normalized, product(w.DisplayTitle)) &&
			(!model.SameTitle(normalized, software.ProductID(w.SoftwareKey)) || c.platformContradicts)
		number := software.PackageVersion(w)
		c.otherVersion = number != "" && p.Version != "" && !strings.HasPrefix(p.Version+".", number+".") &&
			!strings.Contains(" "+normalized+" ", " "+release.Normalize(number)+" ")
		break
	}
	vendor, hint := software.VendorNorm(w.Software.Vendor), software.VendorNorm(p.Vendor)
	if vendor != "" {
		c.brand = strings.HasPrefix(vendor+" ", p.Normalized+" ")
		c.vendor = hint != "" && (strings.Contains(hint, vendor) || strings.Contains(vendor, hint)) ||
			hint == "" && vendor != p.Normalized && strings.Contains(" "+p.Normalized+" ", " "+vendor+" ")
	}
	if !c.exact {
		numbers := extractNumbers(p.Normalized)
		for _, name := range names {
			// "Arc-Q 3" must not match "Arc-Q 2".
			if normalized := release.Normalize(name); extractNumbers(normalized) == numbers {
				c.score = max(c.score, similarity(p.Normalized, normalized))
			}
		}
	}
	return c
}

func (c softwareCandidate) plausible(p software.Release, minimum float64) bool {
	if p.Vendor != "" && c.work.Software.Vendor != "" && !c.vendor {
		return false
	}
	corroborated := c.vendor || c.platformMatch
	// Mobile apps share generic names with unrelated desktop software.
	if software.IsMobile(p.Platforms) && !corroborated && !c.brand {
		return false
	}
	length := utf8.RuneCountInString(p.Normalized)
	if !c.exact {
		return length >= 5 && c.score >= minimum && (corroborated || len(p.Platforms) == 0)
	}
	if c.otherVersion && strings.Contains(" "+release.Normalize(c.work.DisplayTitle)+" ", " "+release.Normalize(software.PackageVersion(c.work))+" ") {
		return false
	}
	if c.alias && !corroborated {
		return false
	}
	// Short product names, e.g. "VLC", "OBS", "Git".
	if length < 4 && !corroborated {
		return false
	}
	reading := p.Readings[c.reading]
	if !reading.Shortened || c.vendor {
		return true
	}
	// "Example Pro" may be an edition of Example or another product.
	if strings.Contains(release.Normalize(reading.Title), " ") {
		return !c.platformContradicts
	}
	return c.platformMatch && length >= 5
}

// compare sorts the best candidate first.
func (c softwareCandidate) compare(other softwareCandidate) int {
	return cmp.Or(
		trueFirst(c.identified != "", other.identified != ""),
		cmp.Compare(c.reading, other.reading),
		trueFirst(c.literal, other.literal),
		trueFirst(!c.otherVersion, !other.otherVersion),
		trueFirst(c.vendor, other.vendor),
		trueFirst(c.platformMatch, other.platformMatch),
		trueFirst(other.platformContradicts, c.platformContradicts),
		cmp.Compare(other.score, c.score),
		software.ComparePackages(c.work.SoftwareKey, other.work.SoftwareKey),
		cmp.Compare(c.work.ID, other.work.ID),
	)
}

// outranks requires better evidence. An unknown platform is not worse than a
// known one, because most registries describe a single platform.
func (c softwareCandidate) outranks(other softwareCandidate, margin float64) bool {
	if (c.identified != "") != (other.identified != "") || c.reading != other.reading ||
		c.literal != other.literal || c.otherVersion != other.otherVersion || c.vendor != other.vendor {
		return true
	}
	return c.platformMatch && other.platformContradicts || c.score-other.score >= margin && margin > 0
}

func (c softwareCandidate) reason() string {
	switch {
	case c.identified != "":
		return c.identified
	case !c.exact:
		return "similar software title"
	case c.vendor && c.platformMatch:
		return "exact software title, vendor and platform"
	case c.vendor:
		return "exact software title and vendor"
	case c.platformMatch:
		return "exact software title and platform"
	}
	return "exact software title"
}
