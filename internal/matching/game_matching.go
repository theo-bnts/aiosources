package matching

import (
	"slices"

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
	if games.IsCollection(p.Title) {
		result.Status = "ambiguous"
		result.Reason = "game collection requires review"
		return result, nil
	}
	if len([]rune(p.Normalized)) < 2 {
		return result, nil
	}
	works, overflow, err := find(model.AIOCandidateFilter{Type: "game", Title: p.Normalized, IGDB: r.IGDB, Year: p.Year, ExactOnly: true})
	if err != nil {
		return result, err
	}
	winners := []model.AIOWork{}
	for _, w := range works {
		if w.Type != "game" || r.IGDB != "" && r.IGDB != w.IGDB || p.Year != nil && !slices.Contains(w.Years, *p.Year) {
			continue
		}
		exact := false
		for _, t := range w.Titles {
			exact = exact || release.Normalize(t) == p.Normalized
		}
		if !exact {
			continue
		}
		platformCompatible := len(p.Platforms) == 0
		for _, hint := range p.Platforms {
			for _, platform := range w.Game.Platforms {
				platformCompatible = platformCompatible || hint == games.Platform(platform.Name) || hint == games.Platform(platform.Abbreviation) || hint == platform.Slug
			}
		}
		if !platformCompatible {
			continue
		}
		// Exact aliases still need a game-specific declaration. No fuzzy title
		// or unverified numeral may select a sequel, remake, DLC or homonym.
		if len([]rune(p.Normalized)) < 5 && r.IGDB == "" && p.Year == nil {
			continue
		}
		winners = append(winners, w)
	}
	if overflow || len(winners) > 1 {
		result.Status = "ambiguous"
		result.Reason = "multiple plausible games"
		return result, nil
	}
	if len(winners) == 1 {
		result.Status = "matched"
		result.Reason = "exact game alias with compatible evidence"
		result.Work = &winners[0]
	}
	return result, nil
}
