package matching

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

type Candidate struct {
	EntryID      string            `json:"entryId"`
	WorkID       string            `json:"workId"`
	Source       string            `json:"source"`
	SourceID     string            `json:"sourceId"`
	Type         string            `json:"mediaType"`
	Titles       []string          `json:"titles"`
	Years        []int             `json:"years"`
	SeasonYears  map[int]int       `json:"seasonYears"`
	EpisodeYears map[string]int    `json:"episodeYears"`
	IDs          map[string]string `json:"externalIds"`
}
type SourceIDs struct {
	TMDB string `json:"tmdb"`
	IMDb string `json:"imdb"`
	TVDB string `json:"tvdb"`
}
type Decision struct {
	Status, Reason string
	Winner         *Candidate
	partial        bool
}
type evidence struct {
	c                       Candidate
	score, titleScore       float64
	literal, exact, partial bool
	second                  bool
	year, reissue           bool
	id, eligible            bool
	seasons                 seasonEvidence
	reason                  string
}

type seasonEvidence int

const (
	seasonsUnknown seasonEvidence = iota
	seasonsAired
	seasonsImpossible
)

// A series that never came close to the advertised season cannot be the release.
// The next one is not excluded: releases often split or number seasons otherwise.
// Every series has a first season, so that one proves nothing, and neither do
// missing dates.
func releasedSeasons(seasons []int, aired map[int]int) seasonEvidence {
	if len(seasons) == 0 || len(aired) == 0 || slices.Max(seasons) < 2 {
		return seasonsUnknown
	}
	last := 0
	for season := range aired {
		last = max(last, season)
	}
	if slices.Max(seasons) > last+1 {
		return seasonsImpossible
	}
	if slices.ContainsFunc(seasons, func(season int) bool { return aired[season] == 0 }) {
		return seasonsUnknown
	}
	return seasonsAired
}

// airedEpisodes tells that the catalog knows every episode of the release.
func airedEpisodes(p release.Parsed, aired map[string]int) bool {
	return len(p.Seasons) == 1 && len(p.Episodes) > 0 &&
		!slices.ContainsFunc(p.Episodes, func(episode int) bool { return aired[model.EpisodeKey(p.Seasons[0], episode)] == 0 })
}

func (ids SourceIDs) tmdb(c Candidate) bool {
	return ids.TMDB != "" && c.Source == "tmdb" && ids.TMDB == c.SourceID
}

func (ids SourceIDs) imdb(c Candidate) bool {
	return ids.IMDb != "" && c.IDs["imdb"] != "" && model.CanonicalIMDb(ids.IMDb) == model.CanonicalIMDb(c.IDs["imdb"])
}

func (ids SourceIDs) tvdb(c Candidate) bool {
	return ids.TVDB != "" && ids.TVDB == c.IDs["tvdb"]
}

// TMDB and IMDb each name one work and must never contradict each other. Once
// one of them agrees, an ID missing from the catalog is merely unknown, and
// TVDB cannot object: it numbers films and series separately and replaces its
// own entries.
func (ids SourceIDs) compare(c Candidate) (agrees, conflicts, unverified bool) {
	primary := ids.tmdb(c) || ids.imdb(c)
	conflicts = ids.TMDB != "" && c.Source == "tmdb" && !ids.tmdb(c) ||
		ids.IMDb != "" && c.IDs["imdb"] != "" && !ids.imdb(c) ||
		ids.TVDB != "" && c.IDs["tvdb"] != "" && !ids.tvdb(c) && !primary
	unverified = !primary && (ids.TMDB != "" && c.Source != "tmdb" || ids.IMDb != "" && c.IDs["imdb"] == "" || ids.TVDB != "" && c.IDs["tvdb"] == "")
	return primary || ids.tvdb(c), conflicts, unverified
}

// The release adds words to a complete alias, such as a studio or a director, or
// stops before its subtitle. A title starting differently is another work.
func partialTitle(title, alias string) bool {
	return utf8.RuneCountInString(alias) >= 4 && strings.Contains(" "+title+" ", " "+alias+" ") ||
		utf8.RuneCountInString(title) >= 4 && strings.HasPrefix(alias, title+" ")
}

// Films keep their release years in every country. A year long after the first
// one is a reissue, which release names do not use.
func reissueYear(c Candidate, year *int) bool {
	return year != nil && c.Type == "movie" && len(c.Years) > 0 && *year > slices.Min(c.Years)+1 && *year != c.Years[0]
}

// Works sharing the exact title are told apart only by evidence that some of
// them have and the others contradict. Nothing is excluded without a survivor.
func excludeHomonyms(es []evidence, supported, contradicted func(evidence) bool) {
	if !slices.ContainsFunc(es, func(e evidence) bool { return e.eligible && e.exact && supported(e) }) {
		return
	}
	for i := range es {
		if e := &es[i]; e.exact && !e.id && contradicted(*e) {
			e.eligible, e.reason = false, "less compatible homonym"
		}
	}
}

func extractNumbers(s string) string { return strings.Join(model.TitleNumbers(s), ",") }

func similarity(a, b string) float64 {
	return model.TitleSimilarity(a, b)
}
func ChooseMatch(p release.Parsed, candidates []Candidate, ids SourceIDs, overflow bool, observed release.SourceEpisode) Decision {
	return ChooseMatchWithPolicy(p, candidates, ids, overflow, observed, model.DefaultMatchingPolicy())
}

func ChooseMatchWithPolicy(p release.Parsed, candidates []Candidate, ids SourceIDs, overflow bool, observed release.SourceEpisode, policy model.MatchingPolicy) Decision {
	if policy == (model.MatchingPolicy{}) {
		policy = model.DefaultMatchingPolicy()
	}
	if !policy.Valid() {
		return Decision{Status: "unmatched", Reason: "invalid identification policy"}
	}
	minimum := float64(policy.MinimumSimilarity) / 100
	margin := float64(policy.AmbiguityMargin) / 100
	p = release.WithSourceNumbering(p, observed)
	if p.InvalidNumbering {
		return Decision{Status: "unmatched", Reason: "invalid or unsupported numbering range"}
	}
	conflict := func(n *int, values []int) bool {
		return n != nil && (*n < 0 || (len(values) > 0 && !slices.Contains(values, *n)))
	}
	sc, ec := conflict(observed.Season, p.Seasons), conflict(observed.Episode, p.Episodes)
	es := make([]evidence, 0, len(candidates))
	numbers := extractNumbers(p.Normalized)
	pNormRunes := utf8.RuneCountInString(p.Normalized)
	short := !distinctiveTitle(p.Normalized)
	pSingleChar := utf8.RuneCountInString(release.NFC(strings.TrimSpace(p.Title))) == 1
	for _, c := range candidates {
		e := evidence{c: c, seasons: releasedSeasons(p.Seasons, c.SeasonYears)}
		compatible := 0.0
		hasCompatible := false
		exactChar := false
		for _, title := range c.Titles {
			alias := release.Normalize(title)
			s := similarity(p.Normalized, alias)
			e.titleScore = max(e.titleScore, s)
			if model.SameTitle(p.Title, title) {
				e.exact, e.titleScore, compatible, hasCompatible = true, 1, 1, true
				e.literal = e.literal || alias == p.Normalized
				if pSingleChar && utf8.RuneCountInString(release.NFC(strings.TrimSpace(title))) == 1 {
					exactChar = true
				}
			}
			if extractNumbers(alias) == numbers {
				hasCompatible = true
				compatible = max(compatible, s)
				e.partial = e.partial || partialTitle(p.Normalized, alias)
			}
		}
		e.second = p.SecondTitle != "" && hasAlias(p.SecondTitle, c.Titles)
		if !e.exact && exactCompoundAlias(p.Title, c.Titles) {
			e.exact, e.titleScore, compatible, hasCompatible = true, 1, 1, true
		}
		agrees, idConflict, unverified := ids.compare(c)
		e.id = agrees
		// A broadcast day alone does not date a series that is not established as one.
		if p.Year != nil && !(p.Date != "" && p.Type == "") {
			e.year = slices.Contains(c.Years, *p.Year)
			e.reissue = reissueYear(c, p.Year)
			if c.Type == "tv" {
				for _, season := range p.Seasons {
					if c.SeasonYears[season] == *p.Year {
						e.year = true
					}
				}
				if !p.Pack && len(p.Seasons) == 1 && len(p.Episodes) == 1 {
					key := model.EpisodeKey(p.Seasons[0], p.Episodes[0])
					if c.EpisodeYears[key] == *p.Year {
						e.year = true
					}
				}
				if p.Pack && !e.year {
					for key, year := range c.EpisodeYears {
						season, _, valid := strings.Cut(key, ":")
						n, err := strconv.Atoi(season)
						if valid && err == nil && year == *p.Year && slices.Contains(p.Seasons, n) {
							e.year = true
							break
						}
					}
				}
			}
		}
		wrongType := (p.Type != "" && p.Type != c.Type) || (p.Date != "" && c.Type != "tv" && !e.id) || ((observed.Season != nil || observed.Episode != nil) && c.Type != "tv")
		wrongYear := p.Year != nil && !e.year && p.Date == ""
		numberConflict := !hasCompatible || (!e.exact && e.titleScore >= .92 && compatible < .92)
		identified := e.id && (e.year || e.seasons == seasonsAired)
		e.eligible = (pNormRunes >= 2 || (exactChar && e.year && e.id)) && !sc && !ec && !wrongType && !wrongYear && !numberConflict && !idConflict && !unverified &&
			((e.exact && (e.year || e.id || (p.Type != "" && (!short || e.seasons == seasonsAired || airedEpisodes(p, c.EpisodeYears))))) ||
				(identified && (e.partial || (pNormRunes >= 10 && compatible >= minimum))))
		switch {
		case sc:
			e.reason = "source season conflict"
		case ec:
			e.reason = "source episode conflict"
		case wrongType:
			e.reason = "media type conflict"
		case wrongYear:
			e.reason = "year conflict"
		case numberConflict:
			e.reason = "numbered title conflict"
		case idConflict:
			e.reason = "source ID conflict"
		case unverified:
			e.reason = "source ID unverified"
		case e.eligible && e.exact:
			e.reason = "exact alias with compatible evidence"
		case e.eligible:
			e.reason = "close alias corroborated by year and source ID"
		default:
			e.reason = "insufficient evidence"
		}
		e.score = e.titleScore
		if e.year {
			e.score += .2
		}
		if e.id {
			e.score += .15
		}
		es = append(es, e)
	}
	sort.SliceStable(es, func(i, j int) bool { return es[i].score > es[j].score })
	excludeHomonyms(es, func(e evidence) bool { return e.second }, func(e evidence) bool { return !e.second })
	excludeHomonyms(es, func(e evidence) bool { return e.literal }, func(e evidence) bool { return !e.literal })
	excludeHomonyms(es, func(e evidence) bool { return e.seasons == seasonsAired }, func(e evidence) bool { return e.seasons == seasonsImpossible })
	excludeHomonyms(es, func(e evidence) bool { return e.year && !e.reissue }, func(e evidence) bool { return e.reissue })
	works, exactWorks, identifiedWorks := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var winner, identified *evidence
	for i := range es {
		e := &es[i]
		if e.eligible {
			works[e.c.WorkID] = true
			if winner == nil {
				winner = e
			}
			if e.exact && e.id && (p.Year == nil || e.year) {
				identifiedWorks[e.c.WorkID] = true
				if identified == nil {
					identified = e
				}
			}
		}
		if e.exact && (e.eligible || e.reason == "insufficient evidence" || e.reason == "source ID conflict" || e.reason == "source ID unverified") {
			exactWorks[e.c.WorkID] = true
		}
	}
	if len(identifiedWorks) == 1 {
		winner = identified
	} else {
		identified = nil
	}
	homonyms := len(works) > 1 || len(exactWorks) > 1
	closeCompetitor := false
	if winner != nil {
		for _, e := range es {
			if e.c.WorkID != winner.c.WorkID && (e.reason == "insufficient evidence" || e.reason == "source ID unverified" || (e.reason == "source ID conflict" && !e.exact && identified == nil)) && e.titleScore >= winner.titleScore-margin && e.year {
				closeCompetitor = true
			}
		}
	}
	if overflow || (homonyms && identified == nil) || closeCompetitor {
		return Decision{Status: "ambiguous", Reason: "multiple plausible works"}
	}
	if winner == nil {
		reason := "no supported correspondence"
		// Explain the best supported rejection without changing eligibility or
		// choosing a work. Unrelated weak candidates are not useful diagnostics.
		if len(es) > 0 && es[0].titleScore >= .5 {
			reason = es[0].reason
		}
		return Decision{Status: "unmatched", Reason: reason}
	}
	reason := winner.reason
	if homonyms {
		reason = "exact alias disambiguated by compatible source ID"
	}
	return Decision{Status: "matched", Reason: reason, Winner: &winner.c, partial: !winner.exact}
}
func WorkCandidate(w model.AIOWork) Candidate {
	source, id := "tmdb", w.TMDB
	if w.Type == "game" {
		source, id = "igdb", w.IGDB
	}
	if w.Type == "software" {
		source, id = "software", w.SoftwareKey
	}
	if w.Type == "book" {
		source, id = "openlibrary", w.OpenLibrary
	}
	if w.Type == "music" {
		source, id = "musicbrainz", w.MusicBrainz
	}
	return Candidate{EntryID: strconv.FormatInt(w.ID, 10), WorkID: strconv.FormatInt(w.ID, 10), Source: source, SourceID: id, Type: w.Type, Titles: w.Titles, Years: w.Years, SeasonYears: w.SeasonYears, EpisodeYears: w.EpisodeYears, IDs: map[string]string{"imdb": w.IMDb, "tvdb": w.TVDB}}
}
