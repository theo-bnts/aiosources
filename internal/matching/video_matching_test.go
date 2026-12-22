package matching

import (
	"slices"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

// catalogOf answers like the local catalog: exact titles, then close ones.
func catalogOf(works ...model.AIOWork) model.CandidateSearch {
	return func(filter model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
		titles := append([]string{filter.Title}, filter.Titles...)
		found := slices.DeleteFunc(slices.Clone(works), func(w model.AIOWork) bool {
			if filter.Type != "" && filter.Type != w.Type {
				return true
			}
			identified := filter.TMDB != "" && filter.TMDB == w.TMDB || filter.IMDb != "" && filter.IMDb == w.IMDb
			return !identified && !slices.ContainsFunc(w.Titles, func(alias string) bool {
				return slices.ContainsFunc(titles, func(title string) bool {
					return model.SameTitle(title, alias) || !filter.ExactOnly && model.TitleSimilarity(title, model.NormalizeTitle(alias)) >= .5
				})
			})
		})
		return found, false, nil
	}
}

func TestVideoReadingsAreDecidedByTheCatalog(t *testing.T) {
	movie := func(id int64, year int, titles ...string) model.AIOWork {
		return model.AIOWork{ID: id, Type: "movie", TMDB: "10" + string(rune('0'+id)), DisplayTitle: titles[0], Titles: titles, Years: []int{year}}
	}
	series := func(id int64, year int, seasons int, titles ...string) model.AIOWork {
		w := model.AIOWork{ID: id, Type: "tv", TMDB: "20" + string(rune('0'+id)), DisplayTitle: titles[0], Titles: titles, Years: []int{year}, SeasonYears: map[int]int{}}
		for season := 1; season <= seasons; season++ {
			w.SeasonYears[season] = year + season - 1
		}
		return w
	}
	year := 2021
	for _, tc := range []struct {
		name   string
		record model.AIORecord
		works  []model.AIOWork
		status string
		id     int64
	}{
		{"lost typography", model.AIORecord{Title: "The.Keepers.Orchard.2021.1080p.WEB"}, []model.AIOWork{movie(1, 2021, "The Keeper's Orchard")}, "matched", 1},
		{"Roman sequel", model.AIORecord{Title: "Amber.Quest.II.2021.1080p.WEB"}, []model.AIOWork{movie(1, 2019, "Amber Quest"), movie(2, 2021, "Amber Quest 2")}, "matched", 2},
		{"missing sequel", model.AIORecord{Title: "Amber.Quest.3.2021.1080p.WEB"}, []model.AIOWork{movie(1, 2021, "Amber Quest"), movie(2, 2021, "Amber Quest 2")}, "unmatched", 0},
		{"language inside the title", model.AIORecord{Title: "The.French.Orchard.2021.1080p.WEB"}, []model.AIOWork{movie(1, 2021, "The French Orchard"), movie(2, 2021, "The")}, "matched", 1},
		{"number inside the title", model.AIORecord{Title: "Amber.City.2049.2017.1080p.WEB"}, []model.AIOWork{movie(1, 2017, "Amber City 2049")}, "matched", 1},
		{"subtitle after the year", model.AIORecord{Title: "Amber.(2021).The.Glass.Garden.1080p.WEB"}, []model.AIOWork{movie(1, 2021, "Amber: The Glass Garden")}, "matched", 1},
		{"unknown subtitle after the year", model.AIORecord{Title: "Le.verger.2021.La.suite.1080p.WEB"}, []model.AIOWork{movie(1, 2021, "Le verger perdu")}, "unmatched", 0},
		{"second title", model.AIORecord{Title: "Le verger 2021 1080p (The Amber Orchard)"}, []model.AIOWork{movie(1, 2021, "The Amber Orchard")}, "matched", 1},
		{"edition", model.AIORecord{Title: "The Amber Orchard Extended Cut 2021 1080p"}, []model.AIOWork{movie(1, 2021, "The Amber Orchard")}, "matched", 1},
		{"next year in another country", model.AIORecord{Title: "The.Amber.Orchard.2022.1080p.WEB"}, []model.AIOWork{movie(1, 2021, "The Amber Orchard")}, "matched", 1},
		{"remake", model.AIORecord{Title: "The.Amber.Orchard.2021.1080p.WEB"}, []model.AIOWork{movie(1, 1984, "The Amber Orchard")}, "unmatched", 0},
		{"next year with a homonym", model.AIORecord{Title: "The.Amber.Orchard.2022.1080p.WEB"}, []model.AIOWork{movie(1, 2021, "The Amber Orchard"), movie(2, 1984, "The Amber Orchard")}, "unmatched", 0},
		{"source year", model.AIORecord{Title: "The Amber Orchard 1080p WEB", Year: &year}, []model.AIOWork{movie(1, 2021, "The Amber Orchard"), movie(2, 1984, "The Amber Orchard")}, "matched", 1},
		{"no year", model.AIORecord{Title: "The Amber Orchard 1080p WEB"}, []model.AIOWork{movie(1, 2021, "The Amber Orchard")}, "unmatched", 0},
		{"later season", model.AIORecord{Title: "Amber.Tales.S04.1080p.WEB"}, []model.AIOWork{series(1, 2015, 5, "Amber Tales"), series(2, 2020, 1, "Amber Tales")}, "matched", 1},
		{"shared season", model.AIORecord{Title: "Amber.Tales.S01.1080p.WEB"}, []model.AIOWork{series(1, 2015, 5, "Amber Tales"), series(2, 2020, 1, "Amber Tales")}, "ambiguous", 0},
		{"absolute episode", model.AIORecord{Title: "Amber Tales 113 VOSTFR"}, []model.AIOWork{series(1, 2015, 5, "Amber Tales")}, "matched", 1},
		{"number that is not an episode", model.AIORecord{Title: "Amber Tales 113 VOSTFR"}, []model.AIOWork{series(1, 2015, 5, "Amber Tales"), movie(2, 2021, "Amber Tales 113")}, "unmatched", 0},
		{"film and series", model.AIORecord{Title: "The.Amber.Orchard.2021.1080p.WEB", VideoType: "movie"}, []model.AIOWork{movie(1, 2021, "The Amber Orchard"), series(2, 2021, 1, "The Amber Orchard")}, "matched", 1},
		{"IMDb missing from the catalog", model.AIORecord{Title: "The.Amber.Orchard.2021.1080p.WEB", TMDB: "101", IMDb: "tt0000001"}, []model.AIOWork{movie(1, 2021, "The Amber Orchard")}, "matched", 1},
		{"contradictory ID", model.AIORecord{Title: "The.Amber.Orchard.2021.1080p.WEB", TMDB: "999"}, []model.AIOWork{movie(1, 2021, "The Amber Orchard")}, "unmatched", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := Decide(tc.record, catalogOf(tc.works...))
			if err != nil || result.Status != tc.status || result.Work != nil && result.Work.ID != tc.id {
				t.Fatal(result.Status, result.Reason, result.Work, err)
			}
		})
	}
}

func TestVideoWithoutATitleIsNotSearched(t *testing.T) {
	result, err := Decide(model.AIORecord{Title: "Season 06"}, func(filter model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
		if !filter.ExactOnly {
			t.Fatal("a missing title was compared with the whole catalog", filter)
		}
		return nil, false, nil
	})
	if err != nil || result.Status != "unmatched" || result.Reason != "no supported correspondence" {
		t.Fatal(result, err)
	}
}
