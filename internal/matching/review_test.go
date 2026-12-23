package matching

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestSuggestedReviewSearchStaysWithinTheAcceptedLength(t *testing.T) {
	detail := model.AIOReviewDetail{Record: model.AIORecord{Title: strings.Repeat("дом ", 120) + "2020 1080p"}}
	SuggestReview(&detail)
	if count := utf8.RuneCountInString(detail.SuggestedQuery); count != model.ReviewQueryLimit || !utf8.ValidString(detail.SuggestedQuery) {
		t.Fatalf("suggested search has %d characters: %q", count, detail.SuggestedQuery)
	}
}
