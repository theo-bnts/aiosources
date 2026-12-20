package matching

import (
	"github.com/theo-bnts/aiosources/internal/games"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

// SuggestReview prepares the search terms and evidence shown during manual review.
func SuggestReview(detail *model.AIOReviewDetail) {
	parsed := release.Parse(detail.Record.Title)
	detail.SuggestedQuery, detail.SuggestedYear = parsed.Title, parsed.Year
	if title, year, book := BookSuggestion(detail.Record); book {
		detail.SuggestedQuery, detail.SuggestedYear = title, year
		detail.BookEvidence = detail.Record.BookHints
	} else if game := games.ParseRelease(detail.Record); game.Game {
		detail.SuggestedQuery, detail.SuggestedYear = game.Title, game.Year
	} else if app := ParseSoftwareRelease(detail.Record); app.Kind != "" {
		detail.SuggestedQuery = app.Title
		detail.SuggestedYear = nil
		detail.SoftwareEvidence = detail.Record.SoftwareHints
	} else if track := ParseMusicRelease(detail.Record); track.Kind != "" {
		detail.SuggestedQuery = track.Title
		if track.Year > 0 {
			y := track.Year
			detail.SuggestedYear = &y
		} else {
			detail.SuggestedYear = nil
		}
		detail.MusicEvidence = detail.Record.MusicHints
	}
}
