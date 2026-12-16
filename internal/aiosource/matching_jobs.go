package aiosource

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store"
	"golang.org/x/sync/errgroup"
)

func retryIdentificationTransaction(ctx context.Context, transaction func() error) error {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := transaction()
		var failure interface{ SQLState() string }
		if attempt >= 2 || !errors.As(err, &failure) {
			return err
		}
		switch failure.SQLState() {
		case "40001", "40P01":
			if err := sleepContext(ctx, 100*time.Millisecond<<attempt); err != nil {
				return err
			}
		default:
			return err
		}
	}
}

func (s *Service) drainMatching(ctx context.Context, history *operationHistory) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		policy, err := s.DB.RuntimeValues(ctx, "identification")
		if err != nil {
			return err
		}
		rows, err := s.DB.AIOMatchBatch(ctx, policy["queue_batch"])
		if err != nil || len(rows) == 0 {
			return err
		}
		group, work := errgroup.WithContext(ctx)
		workers := s.DB.AIOMatchWorkers()
		if policy["workers"] > 0 {
			workers = policy["workers"]
		}
		group.SetLimit(workers)
		// Retain parallelism for a short queue, and amortize candidate discovery
		// across more variants when enough work exists to fill every worker.
		batchSize := max(min(10, policy["transaction_batch"]), min(policy["transaction_batch"], (len(rows)+workers-1)/workers))
		outcomes := make([][]model.AIOMatchResult, (len(rows)+batchSize-1)/batchSize)
		for start := 0; start < len(rows); start += batchSize {
			chunk, index := rows[start:min(start+batchSize, len(rows))], start/batchSize
			group.Go(func() error {
				return retryIdentificationTransaction(work, func() error {
					results, err := s.DB.MatchAIOBatch(work, chunk, decideAIORecord)
					outcomes[index] = results
					return err
				})
			})
		}
		err = group.Wait()
		processed := 0
		matchedWorks := []int64{}
		for _, results := range outcomes {
			for _, result := range results {
				history.run.Processed++
				history.run.Results[result.Status]++
				processed++
				if result.Status == "matched" && result.Work != nil && result.Work.ID > 0 {
					matchedWorks = append(matchedWorks, result.Work.ID)
				}
			}
		}
		if len(matchedWorks) > 0 {
			s.wakeAlertsForWorks(ctx, matchedWorks)
		}
		history.checkpoint(ctx, "identification")
		if err != nil {
			return err
		}
		if processed == 0 {
			// An import may own every picked row. Back off instead of spinning
			// against those locks; the durable queue remains authoritative.
			timer := time.NewTimer(100 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
}

// Some source titles contain UTF-8 bytes decoded as Latin-1. Undo that
// conversion only when the entire string round-trips without replacements.
// Mixed encodings and ordinary accented names must keep their original spelling.
func releaseText(title string) string {
	if !strings.ContainsAny(title, "ÃÂâ") {
		return title
	}
	b := make([]byte, 0, len(title))
	for _, r := range title {
		if r > 255 {
			return title
		}
		b = append(b, byte(r))
	}
	if !utf8.Valid(b) || strings.ContainsRune(string(b), utf8.RuneError) {
		return title
	}
	return string(b)
}

func decideAIORecord(r model.AIORecord, find store.AIOCandidateSearch) (model.AIOMatchResult, error) {
	original := r.Title
	r.Title = releaseText(original)
	result, err := matchRelease(r, r.Title != original, find)
	result.Record.Title = original
	// A repaired title must not override an explicit source category.
	if r.Title != original && result.Work != nil && r.VideoType != "" && result.Work.Type != r.VideoType {
		result.Work = nil
		result.Status, result.Reason = "unmatched", "media type conflict"
	}
	return result, err
}

func matchRelease(r model.AIORecord, repaired bool, find store.AIOCandidateSearch) (model.AIOMatchResult, error) {
	if book := ParseBookRelease(r); book.Kind != "" {
		return decideBook(r, book, find)
	}
	if game := ParseGameRelease(r); game.Game {
		return decideGame(r, game, find)
	}
	if app := ParseSoftwareRelease(r); app.Kind != "" {
		return decideSoftware(r, app, find)
	}
	if track := ParseMusicRelease(r); track.Kind != "" {
		return decideMusic(r, track, find)
	}
	p := withSourceNumbering(ParseRelease(r.Title), SourceEpisode{r.Season, r.Episode})
	r.Normalized = p.Normalized
	if r.TMDBType != "" {
		if p.Type != "" && p.Type != r.TMDBType || r.VideoType != "" && r.VideoType != r.TMDBType {
			return model.AIOMatchResult{Record: r, Status: "unmatched", Reason: "media type conflict"}, nil
		}
		p.Type = r.TMDBType
	}
	r.IdentificationType = p.Type
	// Categories corroborate an otherwise untyped title; they do not replace
	// explicit episode evidence or turn inconsistent categories into certainty.
	if p.Type == "" && p.Year == nil && r.TMDB == "" && r.IMDb == "" && r.TVDB == "" && r.VideoType != "conflict" {
		p.Type = r.VideoType
	}
	if p.InvalidNumbering {
		return model.AIOMatchResult{Record: r, Status: "unmatched", Reason: "invalid or unsupported numbering range"}, nil
	}
	filter := model.AIOCandidateFilter{Title: p.Normalized, Titles: compoundTitleParts(p.Title), TMDB: r.TMDB, IMDb: model.CanonicalIMDb(r.IMDb), TVDB: r.TVDB, Type: p.Type, Year: p.Year, Seasons: p.Seasons}
	if filter.Type == "" && (r.Season != nil || r.Episode != nil) {
		filter.Type = "tv"
	}
	if !p.Pack && len(p.Seasons) == 1 && len(p.Episodes) == 1 {
		filter.Episode = &p.Episodes[0]
	}
	ids := SourceIDs{TMDB: r.TMDB, IMDb: r.IMDb, TVDB: r.TVDB}
	choose := func(works []model.AIOWork, overflow bool) Decision {
		candidates := make([]Candidate, len(works))
		for i, work := range works {
			candidates[i] = WorkCandidate(work)
		}
		return ChooseMatchWithPolicy(p, candidates, ids, overflow, SourceEpisode{r.Season, r.Episode}, r.MatchingPolicy)
	}
	var works []model.AIOWork
	var d Decision
	var err error
	// A verified native ID plus an exact complete alias need not compete with
	// hundreds of fuzzy neighbours. Keep all exact aliases/IDs in this first
	// query; contradictory IDs and exact homonyms still reach the same chooser.
	if r.TMDB != "" || r.IMDb != "" || r.TVDB != "" {
		exact := filter
		exact.ExactOnly = true
		var overflow bool
		works, overflow, err = find(exact)
		if err != nil {
			return model.AIOMatchResult{}, err
		}
		d = choose(works, overflow)
		if d.Winner == nil || !hasExactReleaseAlias(p, d.Winner.Titles) {
			d = Decision{}
		}
	}
	if d.Winner == nil {
		var overflow bool
		works, overflow, err = find(filter)
		if err == nil {
			d = choose(works, overflow)
		}
	}
	if err != nil {
		return model.AIOMatchResult{}, err
	}
	// After an encoding repair, require a complete alias and verify every
	// advertised season. Missing seasons go through normal metadata discovery.
	if repaired && d.Winner != nil {
		if !hasExactReleaseAlias(p, d.Winner.Titles) {
			d = Decision{Status: "unmatched", Reason: "insufficient evidence"}
		} else {
			for _, season := range p.Seasons {
				if d.Winner.SeasonYears[season] == 0 {
					d = Decision{Status: "unmatched", Reason: "unverified season"}
					break
				}
			}
		}
	}
	result := model.AIOMatchResult{Record: r, Status: d.Status, Reason: d.Reason}
	if d.Winner != nil {
		for i := range works {
			if itoa64(works[i].ID) == d.Winner.EntryID {
				result.Work = &works[i]
				break
			}
		}
	}
	if d.Status != "matched" && p.Normalized != "" && len(p.Seasons) > 0 {
		// Unknown episode years are not evidence for accepting a candidate,
		// but the year filter must not prevent requesting that missing data.
		filter.Type, filter.Year, filter.Episode, filter.ExactOnly = "tv", nil, nil, true
		possible, _, err := find(filter)
		if err != nil {
			return model.AIOMatchResult{}, err
		}
		for _, work := range possible {
			exact := exactCompoundAlias(p.Title, work.Titles)
			for _, title := range work.Titles {
				exact = exact || Normalize(title) == p.Normalized
			}
			if !exact {
				continue
			}
			for _, season := range p.Seasons {
				missing := work.SeasonYears[season] == 0
				// A season can air across two calendar years. If its first air
				// date does not corroborate a pack's year, request its episodes
				// once; the durable season request prevents a retry loop.
				missing = missing || (p.Pack && p.Year != nil && !contains(work.Years, *p.Year) && work.SeasonYears[season] != *p.Year)
				for _, episode := range p.Episodes {
					missing = missing || work.EpisodeYears[strconvPair(season, episode)] == 0
				}
				if missing && season >= 0 && season <= 999 {
					result.Seasons = append(result.Seasons, model.AIOSeasonRequest{TMDB: work.TMDB, Season: season})
				}
			}
		}
	}
	return result, nil
}
