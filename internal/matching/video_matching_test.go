package matching

import (
	"slices"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

// catalogOf answers like the query of the local catalog: exact normalized titles,
// then close ones, in the requested year and up to 100 works.
func catalogOf(works ...model.AIOWork) model.CandidateSearch {
	for i := range works {
		works[i].Titles = append(works[i].Titles, model.PlainTitles(works[i].Titles)...)
	}
	return func(filter model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
		titles := append([]string{filter.Title}, filter.Titles...)
		found := slices.DeleteFunc(slices.Clone(works), func(w model.AIOWork) bool {
			if filter.Type != "" && filter.Type != w.Type {
				return true
			}
			if filter.Year != nil && !slices.Contains(w.Years, *filter.Year) && !slices.ContainsFunc(filter.Seasons, func(season int) bool { return w.SeasonYears[season] == *filter.Year }) {
				return true
			}
			identified := filter.TMDB != "" && filter.TMDB == w.TMDB || filter.IMDb != "" && filter.IMDb == w.IMDb
			return !identified && !slices.ContainsFunc(w.Titles, func(alias string) bool {
				normalized := model.NormalizeTitle(alias)
				return slices.Contains(titles, normalized) || !filter.ExactOnly && model.TitleSimilarity(filter.Title, normalized) >= .5
			})
		})
		return found, len(found) > 100, nil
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
	episodes := func(w model.AIOWork, known ...string) model.AIOWork {
		w.EpisodeYears = map[string]int{}
		for _, key := range known {
			w.EpisodeYears[key] = w.Years[0]
		}
		return w
	}
	neighbours := func(works ...model.AIOWork) []model.AIOWork {
		for i := range 120 {
			w := series(1, 2010, 2, "Amber House "+string(rune('a'+i%26))+string(rune('a'+i/26)))
			w.ID = int64(1000 + i)
			works = append(works, w)
		}
		return works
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
		{"lost typography around a language word", model.AIORecord{Title: "The.French.Keepers.Orchard.2021.1080p.WEB"}, []model.AIOWork{movie(1, 2021, "The French Keeper's Orchard")}, "matched", 1},
		{"lost typography around a number", model.AIORecord{Title: "Ambers.City.2049.2017.1080p.WEB"}, []model.AIOWork{movie(1, 2017, "Amber's City 2049")}, "matched", 1},
		{"Roman sequel before an edition", model.AIORecord{Title: "Amber.Quest.2.Extended.Cut.2021.1080p.WEB"}, []model.AIOWork{movie(1, 2021, "Amber Quest II")}, "matched", 1},
		{"lost typography and next year", model.AIORecord{Title: "The.Keepers.Orchard.2022.1080p.WEB"}, []model.AIOWork{movie(1, 2021, "The Keeper's Orchard")}, "matched", 1},
		{"number of a film with another typography", model.AIORecord{Title: "Keepers 113 VOSTFR"}, []model.AIOWork{series(1, 2015, 5, "Keepers"), movie(2, 2021, "Keeper's 113")}, "unmatched", 0},
		{"exact title among many close ones", model.AIORecord{Title: "Amber.House.S02E02.1080p.WEB"}, neighbours(series(1, 2015, 3, "Amber House")), "matched", 1},
		{"two exact titles among many close ones", model.AIORecord{Title: "Amber.House.S02E02.1080p.WEB"}, neighbours(series(1, 2015, 3, "Amber House"), series(2, 2018, 3, "Amber House")), "ambiguous", 0},
		{"short title and known episode", model.AIORecord{Title: "Vorn.S01E05.1080p.WEB"}, []model.AIOWork{episodes(series(1, 2015, 1, "Vorn"), "1:5")}, "matched", 1},
		{"short title and unknown episode", model.AIORecord{Title: "Vorn.S01E15.1080p.WEB"}, []model.AIOWork{episodes(series(1, 2015, 1, "Vorn"), "1:5")}, "unmatched", 0},
		{"short title of two series", model.AIORecord{Title: "Vorn.S01E05.1080p.WEB"}, []model.AIOWork{episodes(series(1, 2015, 1, "Vorn"), "1:5"), episodes(series(2, 2018, 1, "Vorn"), "1:5")}, "ambiguous", 0},
		{"complete title of two kanji", model.AIORecord{Title: "[Group] 琥珀 - 05 [1080p]", VideoType: "tv"}, []model.AIOWork{series(1, 2015, 1, "琥珀")}, "matched", 1},
		{"Polish letters", model.AIORecord{Title: "Bialy.Zolw.2021.1080p.WEB"}, []model.AIOWork{movie(1, 2021, "Biały Żółw")}, "matched", 1},
		{"Danish letters", model.AIORecord{Title: "Det.Gronne.Traeskib.2021.1080p.WEB"}, []model.AIOWork{movie(1, 2021, "Det Grønne Træskib")}, "matched", 1},
		{"German letters", model.AIORecord{Title: "Das.Maedchen.im.Muehlenhaus.2021.German.1080p"}, []model.AIOWork{movie(1, 2021, "Das Mädchen im Mühlenhaus")}, "matched", 1},
		{"part in letters", model.AIORecord{Title: "Amber.Desert.Part.2.2021.1080p.WEB"}, []model.AIOWork{movie(1, 2021, "Amber Desert: Part Two")}, "matched", 1},
		{"other kana", model.AIORecord{Title: "カラス 2021 1080p"}, []model.AIOWork{movie(1, 2021, "ガラス")}, "unmatched", 0},
		{"language without a year", model.AIORecord{Title: "Amber.Orchard.German.DL.1080p.BluRay", VideoType: "movie"}, []model.AIOWork{movie(1, 2021, "Amber Orchard")}, "matched", 1},
		{"title with a language and no year", model.AIORecord{Title: "The.French.Orchard.1080p.WEB", VideoType: "movie"}, []model.AIOWork{movie(1, 2021, "The French Orchard")}, "matched", 1},
		{"title that ends with a language", model.AIORecord{Title: "Goodbye.German.1080p.WEB", VideoType: "movie"}, []model.AIOWork{movie(1, 2021, "Goodbye German")}, "matched", 1},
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
