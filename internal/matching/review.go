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
		detail.SuggestedQuery, detail.SuggestedYear = track.Title, nil
		if len(track.Years) > 0 {
			detail.SuggestedYear = &track.Years[len(track.Years)-1]
		}
		detail.MusicEvidence = detail.Record.MusicHints
	}
	if query := []rune(detail.SuggestedQuery); len(query) > model.ReviewQueryLimit {
		detail.SuggestedQuery = string(query[:model.ReviewQueryLimit])
	}
}
