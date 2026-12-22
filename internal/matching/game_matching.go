package matching

import (
	"slices"
	"strings"

	"github.com/theo-bnts/aiosources/internal/games"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

func decideGame(r model.AIORecord, p games.Release, find model.CandidateSearch) (model.AIOMatchResult, error) {
	r.Normalized = p.Normalized
	r.IdentificationType = "game"
	result := model.AIOMatchResult{Record: r, Status: "unmatched", Reason: "insufficient game evidence"}
	if p.Conflict {
		result.Reason = "media type conflict"
		return result, nil
	}
	if len([]rune(p.Normalized)) < 2 {
		return result, nil
	}
	titles := []string{}
	for _, reading := range p.Readings() {
		titles = append(titles, model.TitleSpellings(reading.Title)...)
	}
	works, overflow, err := find(model.AIOCandidateFilter{Type: "game", Title: p.Normalized, Titles: titles, IGDB: r.IGDB, Year: p.Year, ExactOnly: true})
	if err != nil {
		return result, err
	}
	if overflow {
		result.Status = "ambiguous"
		result.Reason = "multiple plausible games"
		return result, nil
	}
	works = slices.DeleteFunc(works, func(w model.AIOWork) bool {
		return w.Type != "game" || r.IGDB != "" && r.IGDB != w.IGDB
	})
	collection := games.IsCollection(r.Title)
	for _, reading := range p.Readings() {
		// Several games are only one work when the catalog lists them together.
		if collection && !games.IsCollection(reading.Title) {
			continue
		}
		titled := gamesTitled(reading, works, r.IGDB != "")
		winners := slices.DeleteFunc(slices.Clone(titled), func(w model.AIOWork) bool {
			return !gamePlatformCompatible(p.Platforms, w.Game.Platforms)
		})
		if len(titled) > 0 && len(winners) == 0 {
			// The complete title is known on other platforms only. A shorter
			// reading would be another game of the series.
			break
		}
		if len(winners) > 1 {
			result.Status = "ambiguous"
			result.Reason = "multiple plausible games"
			return result, nil
		}
		if len(winners) == 1 {
			result.Status = "matched"
			result.Reason = "exact game alias with compatible evidence"
			result.Work = &winners[0]
			return result, nil
		}
	}
	if collection {
		result.Status = "ambiguous"
		result.Reason = "game collection requires review"
	}
	return result, nil
}

func gamePlatformCompatible(hints []string, platforms []model.GamePlatform) bool {
	return len(hints) == 0 || slices.ContainsFunc(platforms, func(platform model.GamePlatform) bool {
		return slices.ContainsFunc(hints, func(hint string) bool {
			return hint == games.Platform(platform.Name) || hint == games.Platform(platform.Abbreviation) || hint == platform.Slug
		})
	})
}

// gamesTitled returns the games with this complete title. No fuzzy title or
// unverified numeral may select a sequel, remake, DLC or homonym.
func gamesTitled(reading games.Reading, works []model.AIOWork, identified bool) []model.AIOWork {
	normalized := release.Normalize(reading.Title)
	// A short title needs more than a game-specific declaration.
	if len([]rune(normalized)) < 5 && !identified && reading.Year == nil {
		return nil
	}
	// "Example + Second Chapter" also contains the game before the sign, unlike
	// the expansion "Example: Second Chapter".
	joined := strings.Contains(reading.Title, "+")
	titled := func(same func(string) bool) []model.AIOWork {
		return slices.DeleteFunc(slices.Clone(works), func(w model.AIOWork) bool {
			return reading.Year != nil && !slices.Contains(w.Years, *reading.Year) || !slices.ContainsFunc(w.Titles, func(title string) bool {
				return same(title) && (!joined || strings.Contains(title, "+"))
			})
		})
	}
	if literal := titled(func(title string) bool { return release.Normalize(title) == normalized }); len(literal) > 0 {
		return literal
	}
	return titled(func(title string) bool { return model.SameTitle(title, reading.Title) })
}
