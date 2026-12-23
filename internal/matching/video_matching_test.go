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
	identified := func(w model.AIOWork, imdb string) model.AIOWork {
		w.IMDb = imdb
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
		{"edition after the name", model.AIORecord{Title: "Unknown Garden 1080p BluRay x265 (Uncut)", VideoType: "movie"}, []model.AIOWork{movie(1, 2021, "Uncut")}, "unmatched", 0},
		{"edition after the year", model.AIORecord{Title: "Unknown Garden 2021 1080p (Uncut)"}, []model.AIOWork{movie(1, 2021, "Uncut")}, "unmatched", 0},
		{"second title that ends like an edition", model.AIORecord{Title: "Le verger 2021 1080p (The Orchard Uncut)"}, []model.AIOWork{movie(1, 2021, "The Orchard Uncut")}, "matched", 1},
		{"note after an episode", model.AIORecord{Title: "[Group] Unknown Garden - 05 1080p (Uncensored)"}, []model.AIOWork{series(1, 2021, 1, "Uncensored")}, "unmatched", 0},
		{"note after a season", model.AIORecord{Title: "Unknown Garden S02 1080p WEB (Silence)"}, []model.AIOWork{series(1, 2021, 2, "Silence")}, "unmatched", 0},
		{"unknown remake of a series", model.AIORecord{Title: "Amber.Galaxy.2004.S02E05.1080p.WEB"}, []model.AIOWork{series(1, 1978, 3, "Amber Galaxy")}, "unmatched", 0},
		{"year of a later season", model.AIORecord{Title: "Amber.Galaxy.2014.S05E01.1080p.WEB"}, []model.AIOWork{series(1, 2010, 6, "Amber Galaxy")}, "matched", 1},
		{"declared film that ends with a number", model.AIORecord{Title: "Amber District 47 1080p BluRay", VideoType: "movie"}, []model.AIOWork{series(1, 2015, 5, "Amber District")}, "unmatched", 0},
		{"identified film from the next year", model.AIORecord{Title: "The.Amber.Orchard.2022.1080p.WEB", IMDb: "tt0000002"}, []model.AIOWork{identified(movie(1, 1984, "The Amber Orchard"), "tt0000001"), identified(movie(2, 2021, "The Amber Orchard"), "tt0000002")}, "matched", 2},
		{"homonym without season dates", model.AIORecord{Title: "Amber.Tales.S02.1080p.WEB"}, []model.AIOWork{series(1, 2015, 5, "Amber Tales"), series(2, 2020, 0, "Amber Tales")}, "ambiguous", 0},
		{"dated name without any numbering", model.AIORecord{Title: "Amber.Orchard.2021.1080p.BluRay"}, []model.AIOWork{series(1, 2020, 1, "Amber Orchard")}, "unmatched", 0},
		{"dated name of a series", model.AIORecord{Title: "Amber.Orchard.2021.1080p.BluRay"}, []model.AIOWork{series(1, 2021, 1, "Amber Orchard")}, "matched", 1},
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
