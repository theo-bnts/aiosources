package matching

import (
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

func TestMatchingReliabilityPolicyCanTightenWithoutWeakeningConflicts(t *testing.T) {
	p := release.Parse("Example.Documentary.Adventure.2021.1080p")
	c := Candidate{EntryID: "1", WorkID: "1", Source: "tmdb", SourceID: "101", Type: "movie", Titles: []string{"Example Documentary Adventures"}, Years: []int{2021}, IDs: map[string]string{"imdb": "tt1234567"}}
	if score := similarity(p.Normalized, release.Normalize(c.Titles[0])); score < .92 || score >= 1 {
		t.Fatal("fixture is not a close alias", score)
	}
	ids := SourceIDs{IMDb: "tt1234567"}
	if got := ChooseMatch(p, []Candidate{c}, ids, false, release.SourceEpisode{}); got.Status != "matched" {
		t.Fatal("recommended policy lost supported match", got)
	}
	strict := model.MatchingPolicy{MinimumSimilarity: 100, AmbiguityMargin: 8}
	if got := ChooseMatchWithPolicy(p, []Candidate{c}, ids, false, release.SourceEpisode{}, strict); got.Status == "matched" {
		t.Fatal("saved title threshold was ignored")
	}
	for _, policy := range []model.MatchingPolicy{model.DefaultMatchingPolicy(), strict} {
		if got := ChooseMatchWithPolicy(p, []Candidate{c}, SourceIDs{IMDb: "tt2345678"}, false, release.SourceEpisode{}, policy); got.Status == "matched" {
			t.Fatal("policy weakened contradictory ID rejection")
		}
	}
	c.Titles = []string{"Example Documentary Adventure"}
	other := c
	other.WorkID, other.EntryID, other.SourceID, other.IDs, other.Titles = "2", "2", "102", map[string]string{}, []string{"Example Documentary Adventure Special"}
	if got := ChooseMatch(p, []Candidate{c, other}, ids, false, release.SourceEpisode{}); got.Status != "matched" {
		t.Fatal("recommended ambiguity policy changed", got)
	}
	if got := ChooseMatchWithPolicy(p, []Candidate{c, other}, ids, false, release.SourceEpisode{}, model.MatchingPolicy{MinimumSimilarity: 92, AmbiguityMargin: 25}); got.Status != "ambiguous" {
		t.Fatal("wider ambiguity margin was ignored", got)
	}
}
