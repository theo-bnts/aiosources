// Package matching identifies releases from local metadata candidates.
package matching

import (
	"strings"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/games"
	"github.com/theo-bnts/aiosources/internal/model"
)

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

func Decide(r model.AIORecord, find model.CandidateSearch) (model.AIOMatchResult, error) {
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

func matchRelease(r model.AIORecord, repaired bool, find model.CandidateSearch) (model.AIOMatchResult, error) {
	if book := ParseBookRelease(r); book.Kind != "" {
		return decideBook(r, book, find)
	}
	if game := games.ParseRelease(r); game.Game {
		return decideGame(r, game, find)
	}
	if app := ParseSoftwareRelease(r); app.Kind != "" {
		return decideSoftware(r, app, find)
	}
	if track := ParseMusicRelease(r); track.Kind != "" {
		return decideMusic(r, track, find)
	}
	return decideVideo(r, repaired, find)
}

// trueFirst orders two candidates by one piece of evidence.
func trueFirst(a, b bool) int {
	if a == b {
		return 0
	} else if a {
		return -1
	}
	return 1
}
