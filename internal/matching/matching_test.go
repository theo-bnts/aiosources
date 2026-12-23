package matching

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

// ChooseMatch decides with the settings of a new installation.
func ChooseMatch(p release.Parsed, candidates []Candidate, ids SourceIDs, overflow bool, observed release.SourceEpisode) Decision {
	return ChooseMatchWithPolicy(p, candidates, ids, overflow, observed, model.DefaultMatchingPolicy())
}

// sourceNumbering reads a recorded observation as the catalog does: a number
// that is not whole is kept as an impossible one.
func sourceNumbering(t *testing.T, recorded []byte) release.SourceEpisode {
	t.Helper()
	var values struct{ Season, Episode *float64 }
	if err := json.Unmarshal(recorded, &values); err != nil {
		t.Fatal(err)
	}
	whole := func(value *float64) *int {
		if value == nil {
			return nil
		}
		if *value != math.Trunc(*value) {
			return new(-1)
		}
		return new(int(*value))
	}
	return release.SourceEpisode{Season: whole(values.Season), Episode: whole(values.Episode)}
}

func TestUnmatchedExplanationPreservesConservativeDecision(t *testing.T) {
	candidate := Candidate{EntryID: "1", WorkID: "1", Source: "tmdb", SourceID: "1", Type: "movie", Titles: []string{"Example Film"}, Years: []int{2020}, IDs: map[string]string{"imdb": "tt1234567"}}
	for _, test := range []struct {
		title  string
		ids    SourceIDs
		reason string
	}{
		{"Example.Film.2021.1080p", SourceIDs{}, "year conflict"},
		{"Example.Film.2020.1080p", SourceIDs{IMDb: "tt9999999"}, "source ID conflict"},
		{"Unrelated.Release.2020.1080p", SourceIDs{}, "no supported correspondence"},
	} {
		d := ChooseMatch(release.Parse(test.title), []Candidate{candidate}, test.ids, false, release.SourceEpisode{})
		if d.Status != "unmatched" || d.Winner != nil || d.Reason != test.reason {
			t.Fatalf("unsafe or unhelpful decision: %+v for %+v", d, test)
		}
	}
}

func TestV1CorrespondenceConformance(t *testing.T) {
	b, err := os.ReadFile("testdata/v1-matching.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Matching []struct {
			Args   []json.RawMessage
			Status string
			Entry  *string
		}
		Parsing []struct {
			Title  string
			Result struct {
				Title             string
				Normalized        string
				Year              *int
				Type              *string `json:"mediaType"`
				Seasons, Episodes []int
				Pack              bool `json:"isSeasonPack"`
			}
		}
	}
	if err = json.Unmarshal(b, &golden); err != nil {
		t.Fatal(err)
	}
	for i, g := range golden.Matching {
		t.Run(fmt.Sprintf("decision_%03d", i), func(t *testing.T) {
			// Keep the original v1 export intact. These conservative misses are
			// intentionally corrected: a verified ID resolves a yearless homonym
			// or excludes a contradictory competitor; explicit source season
			// numbering corroborates the unique, complete series title; verified
			// episode dates corroborate a season spanning two calendar years; a
			// verified TMDB ID does not need the IMDb ID missing from the catalog.
			expectedStatus, expectedEntry := g.Status, g.Entry
			if slices.Contains([]int{5, 22, 30, 38, 46, 63, 70, 83, 111}, i) {
				entry := "1"
				expectedStatus, expectedEntry = "matched", &entry
			}
			var p struct {
				Title             string
				Normalized        string
				Year              *int
				Type              *string `json:"mediaType"`
				Seasons, Episodes []int
				Pack              bool `json:"isSeasonPack"`
			}
			var c []Candidate
			var ids SourceIDs
			var overflow bool
			var observed release.SourceEpisode
			dest := []any{&p, &c, &ids, &overflow}
			if len(g.Args) > len(dest) {
				observed = sourceNumbering(t, g.Args[len(dest)])
				g.Args = g.Args[:len(dest)]
			}
			for i, b := range g.Args {
				if err := json.Unmarshal(b, dest[i]); err != nil {
					t.Fatal(err)
				}
			}
			r := release.Parsed{Title: p.Title, Normalized: p.Normalized, Year: p.Year, Seasons: p.Seasons, Episodes: p.Episodes, Pack: p.Pack}
			if p.Type != nil {
				r.Type = *p.Type
			}
			d := ChooseMatch(r, c, ids, overflow, observed)
			var winner *string
			if d.Winner != nil {
				winner = &d.Winner.EntryID
			}
			if d.Status != expectedStatus || !reflect.DeepEqual(winner, expectedEntry) {
				t.Fatalf("got %s %v, want %s %v for %+v", d.Status, winner, expectedStatus, expectedEntry, r)
			}
		})
	}
	for _, g := range golden.Parsing {
		t.Run("parse_"+g.Title, func(t *testing.T) {
			p := release.Parse(g.Title)
			r := g.Result
			if p.Title != r.Title || p.Normalized != r.Normalized || !reflect.DeepEqual(p.Year, r.Year) || !reflect.DeepEqual(p.Seasons, r.Seasons) || !reflect.DeepEqual(p.Episodes, r.Episodes) || p.Pack != r.Pack {
				t.Fatalf("got %+v, expected %+v", p, r)
			}
		})
	}
}
