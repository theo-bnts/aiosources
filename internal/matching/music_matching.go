package matching

import (
	"cmp"
	"slices"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/release"
)

func ParseMusicRelease(r model.AIORecord) music.Release {
	return music.ParseRecord(r)
}

func decideMusic(r model.AIORecord, p music.Release, find model.CandidateSearch) (model.AIOMatchResult, error) {
	r.Normalized = p.Normalized
	r.IdentificationType = "music"
	result := model.AIOMatchResult{Record: r, Status: "unmatched", Reason: "insufficient music evidence"}
	policy := r.MatchingPolicy
	if policy == (model.MatchingPolicy{}) {
		policy = model.DefaultMatchingPolicy()
	}
	if !policy.Valid() {
		result.Reason = "invalid identification policy"
		return result, nil
	}
	minimum := max(.92, float64(policy.MinimumSimilarity)/100)
	if r.MusicInformationPending {
		result.Reason = "music information not ready"
		return result, nil
	}
	if p.InvalidID {
		result.Reason = "conflicting or invalid music identifier"
		return result, nil
	}
	if p.Collection {
		result.Reason = "music collection requires review"
		return result, nil
	}

	mbid := p.MBID
	if mbid == "" {
		mbid = p.ReleaseMBID
	}
	hasStrongID := mbid != "" || p.DiscogsID != "" || p.WikidataID != "" || p.Barcode != "" || p.CatalogNumber != ""
	if len([]rune(r.Normalized)) < 2 && !hasStrongID {
		return result, nil
	}

	if !hasStrongID && len(p.Readings) == 0 {
		if r.MusicHints.ArtistMBID != "" || r.VideoType != "" || r.TMDB != "" || r.IMDb != "" || r.TVDB != "" || r.Season != nil || r.Episode != nil {
			return result, nil
		}
		for _, name := range p.Joined {
			if result, err := matchJoinedAlbum(result, p, name, find); err != nil || result.Status != "unmatched" {
				return result, err
			}
		}
		return result, nil
	}

	filter := model.AIOCandidateFilter{
		Type:          "music",
		Title:         r.Normalized,
		MusicBrainz:   mbid,
		DiscogsID:     p.DiscogsID,
		WikidataID:    p.WikidataID,
		Barcode:       p.Barcode,
		CatalogNumber: p.CatalogNumber,
		ExactOnly:     true,
	}
	for _, reading := range p.Readings {
		filter.Titles = append(filter.Titles, model.TitleSpellings(reading.Title)...)
		if !slices.Contains(filter.MusicArtists, reading.Artist) {
			filter.MusicArtists = append(filter.MusicArtists, reading.Artist)
		}
	}
	eligible := []musicCandidate{}
	for {
		works, overflow, err := find(filter)
		if err != nil {
			return result, err
		}
		if overflow {
			result.Status, result.Reason = "ambiguous", "too many music candidates"
			return result, nil
		}
		for _, w := range works {
			if c, ok := newMusicCandidate(p, w, r.Size, mbid, minimum); ok {
				eligible = append(eligible, c)
			}
		}
		// Similar titles are expensive to find and only matter without an exact one.
		if len(eligible) > 0 || !filter.ExactOnly || hasStrongID || len([]rune(r.Normalized)) < 5 {
			break
		}
		filter.ExactOnly = false
	}
	if len(eligible) == 0 {
		return result, nil
	}
	slices.SortFunc(eligible, musicCandidate.compare)
	best := eligible[0]
	rivals := slices.DeleteFunc(eligible[1:], func(c musicCandidate) bool {
		return best.outranks(c, float64(policy.AmbiguityMargin)/100) || music.SameAlbum(best.work, c.work)
	})
	if len(rivals) > 0 || best.otherVersion {
		result.Status, result.Reason = "ambiguous", "multiple matching music releases"
		return result, nil
	}
	result.Status, result.Reason, result.Work = "matched", best.reason, &best.work
	return result, nil
}

type musicCandidate struct {
	work model.AIOWork
	// reading is the index of the most complete reading with this exact name.
	reading                        int
	identified, year, declaredType bool
	// otherVersion is a compilation from another year than the release.
	otherVersion bool
	score        float64
	reason       string
}

func newMusicCandidate(p music.Release, w model.AIOWork, size int64, mbid string, minimum float64) (musicCandidate, bool) {
	c := musicCandidate{work: w, reading: len(p.Readings)}
	if w.Type != "music" {
		return c, false
	}
	c.year = slices.ContainsFunc(p.Years, func(year int) bool { return slices.Contains(w.Years, year) })
	c.declaredType = p.Type != "" && strings.EqualFold(w.Music.PrimaryType, p.Type)
	artist := p.Artist != "" && music.IsCreditedTo(w.Music, p.Artist)
	switch {
	case mbid != "" && w.MusicBrainz == mbid:
		c.reason = "verified MusicBrainz ID"
	case p.DiscogsID != "" && matchesDiscogs(w.Music.DiscogsIDs, p.DiscogsID):
		c.reason = "verified Discogs ID"
	case p.WikidataID != "" && w.Music.WikidataID == p.WikidataID:
		c.reason = "verified Wikidata ID"
	case p.Barcode != "" && slices.Contains(w.Music.Barcodes, p.Barcode):
		c.reason = "verified barcode"
	case p.CatalogNumber != "" && matchesCatalogNumber(w.Music.CatalogNumbers, p.CatalogNumber) && (p.Artist == "" || artist):
		c.reason = "verified catalog number"
	}
	if c.reason != "" {
		c.identified, c.score = true, 1
		return c, true
	}
	if !p.CanHaveSize(size, w.Music) {
		return c, false
	}
	// Never guess homonymous album titles without their artist.
	names := append([]string{w.DisplayTitle}, w.Titles...)
	for i, reading := range p.Readings {
		if music.IsCreditedTo(w.Music, reading.Artist) && slices.ContainsFunc(names, func(name string) bool { return model.SameTitle(name, reading.Title) }) {
			c.reading, c.score, c.reason = i, 1, "exact artist and album"
			if c.year {
				c.reason = "exact artist, album and year"
			}
			c.otherVersion = len(p.Years) > 0 && !c.year && isCompilation(w.Music)
			return c, true
		}
	}
	if !artist || len(p.Years) > 0 && len(w.Years) > 0 && !c.year {
		return c, false
	}
	numbers := extractNumbers(p.Normalized)
	for _, name := range names {
		if normalized := release.Normalize(name); extractNumbers(normalized) == numbers {
			c.score = max(c.score, similarity(p.Normalized, normalized))
		}
	}
	c.reason = "similar album title with artist"
	return c, c.score >= minimum
}

// isCompilation reports whether another album can have the same artist and name.
// "Greatest Hits" comes out again with other songs, other albums are reissued.
func isCompilation(info model.MusicInformation) bool {
	return slices.Contains(info.SecondaryTypes, "compilation") || music.IsCreditedTo(info, music.VariousArtists)
}

// compare sorts the best candidate first.
func (c musicCandidate) compare(other musicCandidate) int {
	return cmp.Or(
		trueFirst(c.identified, other.identified),
		cmp.Compare(c.reading, other.reading),
		trueFirst(c.year, other.year),
		trueFirst(c.declaredType, other.declaredType),
		cmp.Compare(other.score, c.score),
		cmp.Compare(c.work.ID, other.work.ID),
	)
}

func (c musicCandidate) outranks(other musicCandidate, margin float64) bool {
	return c.identified != other.identified || c.reading != other.reading || c.year != other.year ||
		c.declaredType != other.declaredType || c.score-other.score >= margin && margin > 0
}

// matchJoinedAlbum checks every boundary between an artist and an album in one
// exact lookup. A partial artist credit, reordered tokens or a missing year
// cannot establish a boundary.
func matchJoinedAlbum(result model.AIOMatchResult, p music.Release, name string, find model.CandidateSearch) (model.AIOMatchResult, error) {
	words := strings.Fields(name)
	if len(words) < 2 || len(words) > 30 || len([]rune(name)) < 10 {
		return result, nil
	}
	year := p.Years[0]
	filter := model.AIOCandidateFilter{Type: "music", Title: name, Titles: []string{name}, Year: &year, ExactOnly: true}
	whole, overflow, err := find(filter)
	if err != nil {
		return result, err
	}
	if !overflow {
		filter.Titles = nil
		for i := 1; i < len(words); i++ {
			filter.MusicArtists = append(filter.MusicArtists, strings.Join(words[:i], " "))
			filter.Titles = append(filter.Titles, strings.Join(words[i:], " "))
		}
		var split []model.AIOWork
		if split, overflow, err = find(filter); err != nil {
			return result, err
		}
		for _, w := range split {
			if !slices.ContainsFunc(whole, func(other model.AIOWork) bool { return other.ID == w.ID }) {
				whole = append(whole, w)
			}
		}
	}
	if overflow {
		result.Status, result.Reason = "ambiguous", "too many music candidates"
		return result, nil
	}
	type joinedAlbum struct {
		work   *model.AIOWork
		proven bool
	}
	article := func(artist string) string { return strings.TrimPrefix(artist, "the ") }
	plausible := []joinedAlbum{}
	for i := range whole {
		w := &whole[i]
		if w.Type != "music" || !slices.Contains(w.Years, year) || !p.CanHaveSize(result.Record.Size, w.Music) {
			continue
		}
		credit := article(release.Normalize(w.Music.ArtistCredit))
		album, split := strings.CutPrefix(article(name), credit+" ")
		primary := release.Normalize(w.DisplayTitle)
		hasTitle := func(title string) bool {
			return primary == title || slices.ContainsFunc(w.Titles, func(t string) bool { return release.Normalize(t) == title })
		}
		// A full, unsplit album or an edition alias can rule out a split.
		// Only the primary album title can independently establish one.
		if hasTitle(name) || split && hasTitle(album) {
			plausible = append(plausible, joinedAlbum{w, split && album == primary && len([]rune(credit)) >= 3 && len([]rune(album)) >= 3})
		}
	}
	plausible = slices.CompactFunc(plausible, func(a, b joinedAlbum) bool { return a.proven == b.proven && music.SameAlbum(*a.work, *b.work) })
	if len(plausible) > 1 {
		result.Status, result.Reason = "ambiguous", "multiple matching music releases"
	} else if len(plausible) == 1 && plausible[0].proven {
		result.Work = plausible[0].work
		result.Record.Normalized = release.Normalize(result.Work.DisplayTitle)
		result.Status, result.Reason = "matched", "exact artist, album and year"
	}
	return result, nil
}

func matchesDiscogs(stored []string, query string) bool {
	for _, v := range stored {
		if v == query {
			return true
		}
		if _, bare, ok := strings.Cut(v, ":"); ok && bare == query {
			return true
		}
	}
	return false
}

func matchesCatalogNumber(stored []string, normQuery string) bool {
	for _, v := range stored {
		if music.CatalogNumber(v) == normQuery {
			return true
		}
	}
	return false
}
