package matching

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

// videoSearch decides one release against the local catalog. Every reading of
// its name shares the same source evidence and the same chooser.
type videoSearch struct {
	record model.AIORecord
	ids    SourceIDs
	source release.SourceEpisode
	find   model.CandidateSearch
}

// withSourceEvidence completes a reading with the structured source fields.
func (s videoSearch) withSourceEvidence(p release.Parsed) release.Parsed {
	p = release.WithSourceYear(release.WithSourceNumbering(p, s.source), s.record.Year)
	if s.record.TMDBType != "" {
		p.Type = s.record.TMDBType
	}
	// Categories corroborate an otherwise untyped title; they do not replace
	// explicit episode evidence or turn inconsistent categories into certainty.
	if p.Type == "" && p.Year == nil && s.ids == (SourceIDs{}) && s.record.VideoType != "conflict" {
		p.Type = s.record.VideoType
	}
	return p
}

func (s videoSearch) filter(p release.Parsed) model.AIOCandidateFilter {
	parts := compoundTitleParts(p.Title)
	for i, part := range parts {
		parts[i] = release.Normalize(part)
	}
	filter := model.AIOCandidateFilter{Title: p.Normalized, Titles: append(parts, model.TitleSpellings(p.Title)...), TMDB: s.ids.TMDB, IMDb: model.CanonicalIMDb(s.ids.IMDb), TVDB: s.ids.TVDB, Type: p.Type, Seasons: p.Seasons}
	if p.Date == "" {
		filter.Year = p.Year
	}
	if filter.Type == "" && (s.source.Season != nil || s.source.Episode != nil) {
		filter.Type = "tv"
	}
	if !p.Pack && len(p.Seasons) == 1 && len(p.Episodes) == 1 {
		filter.Episode = &p.Episodes[0]
	}
	return filter
}

// titled finds the works that have the complete title, whatever else they are.
func titled(p release.Parsed) model.AIOCandidateFilter {
	return model.AIOCandidateFilter{Title: p.Normalized, Titles: model.TitleSpellings(p.Title), ExactOnly: true}
}

func (s videoSearch) choose(p release.Parsed, works []model.AIOWork, overflow bool) (Decision, *model.AIOWork) {
	candidates := make([]Candidate, len(works))
	for i, work := range works {
		candidates[i] = WorkCandidate(work)
	}
	d := Decision{}
	// A film and a series often share a title and a year. The source category
	// separates them, but it must not hide the only compatible work.
	if p.Type == "" && (s.record.VideoType == "movie" || s.record.VideoType == "tv") {
		typed := p
		typed.Type = s.record.VideoType
		d = ChooseMatchWithPolicy(typed, candidates, s.ids, overflow, s.source, s.record.MatchingPolicy)
	}
	if d.Winner == nil {
		d = ChooseMatchWithPolicy(p, candidates, s.ids, overflow, s.source, s.record.MatchingPolicy)
	}
	if d.Winner != nil {
		for i := range works {
			if strconv.FormatInt(works[i].ID, 10) == d.Winner.EntryID {
				return d, &works[i]
			}
		}
	}
	return d, nil
}

// complete accepts a reading only as the complete title of one known work.
func (s videoSearch) complete(p release.Parsed) (Decision, *model.AIOWork, error) {
	filter := s.filter(p)
	filter.ExactOnly = true
	works, overflow, err := s.find(filter)
	if err != nil {
		return Decision{}, nil, err
	}
	d, work := s.choose(p, works, overflow)
	if work == nil || !hasExactReleaseAlias(p, work.Titles) {
		return Decision{}, nil, nil
	}
	return d, work, nil
}

// literal searches the most obvious title, including its close spellings.
func (s videoSearch) literal(p release.Parsed) (Decision, *model.AIOWork, error) {
	// A verified native ID plus an exact complete alias need not compete with
	// hundreds of fuzzy neighbours. Keep all exact aliases/IDs in this first
	// query; contradictory IDs and exact homonyms still reach the same chooser.
	if s.ids != (SourceIDs{}) {
		if d, work, err := s.complete(p); err != nil || work != nil {
			return d, work, err
		}
	}
	// "Season 06" names no work, but would be compared with the whole catalog.
	if p.Normalized == "" {
		return Decision{Status: "unmatched", Reason: "no supported correspondence"}, nil, nil
	}
	works, overflow, err := s.find(s.filter(p))
	if err != nil {
		return Decision{}, nil, err
	}
	// Close titles can fill the whole answer when only one work has this one.
	if overflow {
		if d, work, err := s.complete(p); err != nil || work != nil {
			return d, work, err
		}
	}
	d, work := s.choose(p, works, overflow)
	return d, work, nil
}

// onlyTitle tolerates a year that disagrees with the catalog when no other film
// or series has this title. Festivals, countries and sources often differ by a
// year, and a later season may air long after the series started. A larger gap
// usually announces a remake that is not known yet. Among several films, a
// verified identifier tells which one it is.
func (s videoSearch) onlyTitle(p release.Parsed) (Decision, *model.AIOWork, error) {
	if p.Year == nil {
		return Decision{}, nil, nil
	}
	works, overflow, err := s.find(titled(p))
	if i := slices.IndexFunc(works, func(w model.AIOWork) bool {
		agrees, conflicts, _ := s.ids.compare(WorkCandidate(w))
		return w.Type == "movie" && agrees && !conflicts
	}); i >= 0 {
		works = works[i : i+1]
	}
	if err != nil || overflow || len(works) != 1 {
		return Decision{}, nil, err
	}
	work := &works[0]
	agrees := func(year int) bool { return max(year-*p.Year, *p.Year-year) <= 1 }
	near := slices.ContainsFunc(work.Years, agrees) || releasedSeasons(p.Seasons, work.SeasonYears) == seasonsAired &&
		slices.ContainsFunc(p.Seasons, func(season int) bool { return agrees(work.SeasonYears[season]) })
	if !near || s.record.VideoType != "" && s.record.VideoType != work.Type {
		return Decision{}, nil, nil
	}
	if work.Type == "tv" && p.Type == "" && s.record.VideoType == "" {
		// Nothing but its title tells that the release is a series.
		return Decision{}, nil, nil
	}
	p.Year, p.Type = nil, cmp.Or(p.Type, work.Type)
	d, winner := s.choose(p, works, false)
	return d, winner, nil
}

// absolute accepts a trailing number as an episode when no work has it in its
// title: "Example 9" is not an episode of "Example".
func (s videoSearch) absolute(literal release.Parsed, p *release.Parsed) (Decision, *model.AIOWork, error) {
	if p == nil || s.record.VideoType == "movie" {
		return Decision{}, nil, nil
	}
	works, overflow, err := s.find(titled(literal))
	if err != nil || overflow || len(works) > 0 {
		return Decision{}, nil, err
	}
	return s.complete(s.withSourceEvidence(*p))
}

// decide tries the readings of a name from the most to the least specific.
func (s videoSearch) decide(readings release.Readings) (Decision, *model.AIOWork, error) {
	for _, p := range readings.Longer {
		if d, work, err := s.complete(s.withSourceEvidence(p)); err != nil || work != nil {
			return d, work, err
		}
	}
	p := s.withSourceEvidence(readings.Literal)
	literal, work, err := s.literal(p)
	if err != nil || literal.Status != "unmatched" {
		return literal, work, err
	}
	var d Decision
	for _, p := range readings.Others {
		other, candidate, err := s.complete(s.withSourceEvidence(p))
		if err != nil {
			return Decision{}, nil, err
		}
		if candidate == nil {
			continue
		}
		if work != nil && candidate.ID != work.ID {
			return Decision{Status: "ambiguous", Reason: "multiple plausible works"}, nil, nil
		}
		d, work = other, candidate
	}
	if work == nil {
		if d, work, err = s.onlyTitle(p); err != nil {
			return Decision{}, nil, err
		}
	}
	if work == nil {
		if d, work, err = s.absolute(p, readings.Absolute); err != nil {
			return Decision{}, nil, err
		}
	}
	if work == nil {
		return literal, nil, nil
	}
	return d, work, nil
}

func decideVideo(r model.AIORecord, repaired bool, find model.CandidateSearch) (model.AIOMatchResult, error) {
	readings := release.Read(r.Title)
	r.Normalized = readings.Literal.Normalized
	s := videoSearch{record: r, ids: SourceIDs{TMDB: r.TMDB, IMDb: r.IMDb, TVDB: r.TVDB}, source: release.SourceEpisode{Season: r.Season, Episode: r.Episode}, find: find}
	numbered := release.WithSourceNumbering(readings.Literal, s.source)
	if r.TMDBType != "" && (numbered.Type != "" && numbered.Type != r.TMDBType || r.VideoType != "" && r.VideoType != r.TMDBType) {
		return model.AIOMatchResult{Record: r, Status: "unmatched", Reason: "media type conflict"}, nil
	}
	r.IdentificationType = cmp.Or(r.TMDBType, numbered.Type)
	if numbered.InvalidNumbering {
		return model.AIOMatchResult{Record: r, Status: "unmatched", Reason: "invalid or unsupported numbering range"}, nil
	}
	p := s.withSourceEvidence(readings.Literal)
	d, work, err := s.decide(readings)
	if err != nil {
		return model.AIOMatchResult{}, err
	}
	// After an encoding repair, require a complete alias and verify every
	// advertised season. Missing seasons go through normal metadata discovery.
	if repaired && work != nil {
		if d.partial {
			d, work = Decision{Status: "unmatched", Reason: "insufficient evidence"}, nil
		} else if slices.ContainsFunc(p.Seasons, func(season int) bool { return work.SeasonYears[season] == 0 }) {
			d, work = Decision{Status: "unmatched", Reason: "unverified season"}, nil
		}
	}
	result := model.AIOMatchResult{Record: r, Status: d.Status, Reason: d.Reason, Work: work}
	if d.Status != "matched" && p.Normalized != "" && len(p.Seasons) > 0 {
		// Unknown episode years are not evidence for accepting a candidate,
		// but the year filter must not prevent requesting that missing data.
		filter := s.filter(p)
		filter.Type, filter.Year, filter.Episode, filter.ExactOnly = "tv", nil, nil, true
		possible, _, err := find(filter)
		if err != nil {
			return model.AIOMatchResult{}, err
		}
		for _, work := range possible {
			if !hasExactReleaseAlias(p, work.Titles) {
				continue
			}
			for _, season := range p.Seasons {
				missing := work.SeasonYears[season] == 0
				// A season can air across two calendar years. If its first air
				// date does not corroborate a pack's year, request its episodes
				// once; the durable season request prevents a retry loop.
				missing = missing || (p.Pack && p.Year != nil && !slices.Contains(work.Years, *p.Year) && work.SeasonYears[season] != *p.Year)
				for _, episode := range p.Episodes {
					missing = missing || work.EpisodeYears[model.EpisodeKey(season, episode)] == 0
				}
				if missing && season >= 0 && season <= 999 {
					result.Seasons = append(result.Seasons, model.AIOSeasonRequest{TMDB: work.TMDB, Season: season})
				}
			}
		}
	}
	return result, nil
}
