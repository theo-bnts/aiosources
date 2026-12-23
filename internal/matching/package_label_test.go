package matching

import (
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

var windowsGame = model.GameInformation{Platforms: []model.GamePlatform{{Name: "PC (Microsoft Windows)", Slug: "win", Abbreviation: "PC"}}}

func decideCategorized(t *testing.T, title string, categories []int, works ...model.AIOWork) string {
	t.Helper()
	r := model.AIORecord{Title: title, Size: 700 << 20}
	r.BookHints.Categories, r.GameHints.Categories, r.SoftwareHints.Categories, r.MusicHints.Categories = categories, categories, categories, categories
	result, err := Decide(r, func(model.AIOCandidateFilter) ([]model.AIOWork, bool, error) { return works, false, nil })
	if err != nil {
		t.Fatal(err)
	}
	if result.Work == nil {
		return ""
	}
	return result.Work.DisplayTitle
}

// One rule reads the label of a package in every catalog.
func TestPackageLabelsAreReadTheSameInEveryCatalog(t *testing.T) {
	for _, tc := range []struct {
		categories       []int
		work             model.AIOWork
		linked, unlinked []string
	}{
		{
			categories: []int{4000, 4050},
			work:       model.AIOWork{ID: 1, Type: "game", DisplayTitle: "Example Quest", Titles: []string{"Example Quest"}, Game: windowsGame},
			linked: []string{
				"Example.Quest", "Example.Quest-GRP", "Example.Quest-ExampleTeam", "Example.Quest.MULTi12-GRP", "Example.Quest.PC-GRP", "Example.Quest.v1.2-GRP",
			},
			unlinked: []string{
				"Example.Quest-Reborn", "Example.Quest-Reborn-GRP", "Example.Quest-III", "Example.Quest-DLC", "Example.Quest-OST", "Example.Quest-X2", "Example.Quest-2099",
				"EXAMPLE.QUEST-REBORN", "Example.Quest.Update.3-GRP", "Example.Quest.Deluxe.Edition-GRP",
			},
		},
		{
			categories: []int{4000, 4010},
			work: model.AIOWork{ID: 2, Type: "software", SoftwareKey: "winget:samplesoft.editor", DisplayTitle: "Example Editor", Titles: []string{"Example Editor"},
				Software: model.SoftwareInformation{Vendor: "Samplesoft", Platforms: []string{"windows"}}},
			linked: []string{
				"Example.Editor", "Example.Editor-GRP", "Example.Editor.2024-GRP", "Example.Editor.Multilingual-GRP", "Example.Editor.x64-GRP", "Example Editor-GRP",
				"Example Editor + Extras", "Example.Editor.+.Extras-GRP", "Example Editor + Extras 3.5.1", "Example Editor 2024 + Extras", "Example Editor +Patch",
			},
			unlinked: []string{"Example.Editor-Reborn", "Example.Editor-III", "Example.Other-GRP", "Example Editor ++ Extras"},
		},
		{
			categories: []int{3000, 3040},
			work: model.AIOWork{ID: 3, Type: "music", MusicBrainz: "11111111-1111-4111-8111-111111111111", DisplayTitle: "Paper Lanterns", Titles: []string{"Paper Lanterns"}, Years: []int{2019},
				Music: model.MusicInformation{ArtistCredit: "Jane Example", Artists: []string{"Jane Example"}, PrimaryType: "album", TrackCounts: []int{12}}},
			linked: []string{
				"Jane Example - Paper Lanterns", "Jane Example - Paper Lanterns-GRP", "Jane_Example-Paper_Lanterns-2019", "Jane_Example-Paper_Lanterns-2019-GRP",
				"Jane_Example-Paper_Lanterns-WEB-2019-GRP", "Jane_Example-Paper_Lanterns-WEB-2019-Grp", "Jane_Example-Paper_Lanterns-CDM-2019-Grp",
				"Jane_Example-Paper_Lanterns-(EX123)-WEB-2019-GRP", "Jane Example - Paper Lanterns [320]", "Jane Example - Paper Lanterns (2019) [320] [WEB]",
				"Jane Example - Paper Lanterns (2019) [V0]", "Jane Example - Paper Lanterns (2019) {EX-123} [FLAC]", "Jane_Example-Paper_Lanterns-WEB-FLAC-2019-GRP", "Jane.Example-Paper.Lanterns.2019.FLAC-GRP",
			},
			unlinked: []string{"Jane Example - Paper Lanterns-LIVE", "Jane_Example-Paper_Lanterns-2019-Remixes", "Jane Example - Paper Lanterns {Live 2019} [FLAC]", "Jane Example - Paper Lanterns-Reborn", "Jane Example-PAPER"},
		},
		{
			categories: []int{7000, 7020},
			work:       model.AIOWork{ID: 4, Type: "book", OpenLibrary: "OL1W", DisplayTitle: "Glass Orchard", Titles: []string{"Glass Orchard"}, Years: []int{2019}, Book: model.BookInformation{Authors: []string{"Jane Example"}}},
			linked: []string{
				"Jane Example - Glass Orchard", "Jane Example - Glass Orchard-GRP", "Jane.Example-Glass.Orchard.2019.EPUB", "Jane.Example.-.Glass.Orchard.2019.EPUB-GRP",
				"Jane Example - Glass Orchard (2019) EPUB-GRP", "Jane Example - Glass Orchard (2019)-GRP", "Glass Orchard - Jane EXAMPLE-MARTIN",
			},
			unlinked: []string{"Jane Example - Glass Orchard-Reborn"},
		},
		{
			// A film without a year is never linked, with or without a label.
			categories: []int{2000},
			work:       model.AIOWork{ID: 5, Type: "movie", TMDB: "900001", DisplayTitle: "Example Voyage", Titles: []string{"Example Voyage"}, Years: []int{2019}},
			linked:     []string{"Example.Voyage.2019", "Example.Voyage.2019-GRP", "Example.Voyage.2019.1080p.WEB.x264-GRP"},
			unlinked:   []string{"Example.Voyage", "Example.Voyage-GRP", "Example.Voyage.1080p-GRP"},
		},
		{
			categories: []int{5000},
			work:       model.AIOWork{ID: 6, Type: "tv", TMDB: "900002", DisplayTitle: "Example Harbor", Titles: []string{"Example Harbor"}, Years: []int{2019}},
			linked:     []string{"Example.Harbor.S01E02", "Example.Harbor.S01E02-GRP", "Example.Harbor.S01-GRP"},
		},
	} {
		for _, title := range tc.linked {
			if decideCategorized(t, title, tc.categories, tc.work) == "" {
				t.Errorf("%s was not linked to the %s", title, tc.work.Type)
			}
		}
		for _, title := range tc.unlinked {
			if decideCategorized(t, title, tc.categories, tc.work) != "" {
				t.Errorf("%s was linked to the %s", title, tc.work.Type)
			}
		}
	}
	if got := decideCategorized(t, "Example.Quest-GRP", nil, model.AIOWork{ID: 1, Type: "game", DisplayTitle: "Example Quest", Titles: []string{"Example Quest"}, Game: windowsGame}); got != "" {
		t.Errorf("a label became independent evidence of a game: %s", got)
	}
}

func TestCompleteTitleWinsOverAPackageLabel(t *testing.T) {
	game := func(id int64, title string) model.AIOWork {
		return model.AIOWork{ID: id, Type: "game", DisplayTitle: title, Titles: []string{title}, Game: windowsGame}
	}
	product := func(id int64, title string) model.AIOWork {
		return model.AIOWork{ID: id, Type: "software", SoftwareKey: "winget:samplesoft." + title, DisplayTitle: title, Titles: []string{title}, Software: model.SoftwareInformation{Vendor: "Samplesoft", Platforms: []string{"windows"}}}
	}
	album := func(id int64, title string) model.AIOWork {
		return model.AIOWork{ID: id, Type: "music", DisplayTitle: title, Titles: []string{title}, Music: model.MusicInformation{ArtistCredit: "Jane Example", PrimaryType: "album"}}
	}
	book := func(id int64, title string) model.AIOWork {
		return model.AIOWork{ID: id, Type: "book", DisplayTitle: title, Titles: []string{title}, Book: model.BookInformation{Authors: []string{"Jane Example"}}}
	}
	for _, tc := range []struct {
		title, want string
		categories  []int
		works       []model.AIOWork
	}{
		{"Example.Quest-ARENA", "Example Quest: Arena", []int{4000, 4050}, []model.AIOWork{game(1, "Example Quest"), game(2, "Example Quest: Arena")}},
		{"Example Quest + Example Garden-GRP", "Example Quest + Example Garden", []int{4000, 4050}, []model.AIOWork{game(1, "Example Quest"), game(2, "Example Quest + Example Garden")}},
		{"Example.Editor-SDK", "Example Editor SDK", []int{4000, 4010}, []model.AIOWork{product(1, "Example Editor"), product(2, "Example Editor SDK")}},
		{"Example Editor + Cleaner", "Example Editor + Cleaner", []int{4000, 4010}, []model.AIOWork{product(1, "Example Editor"), product(2, "Example Editor + Cleaner")}},
		{"Jane Example - Paper Lanterns-ECHO", "Paper Lanterns Echo", []int{3000, 3040}, []model.AIOWork{album(1, "Paper Lanterns"), album(2, "Paper Lanterns Echo")}},
		{"Jane Example - Glass Orchard-ECHO", "Glass Orchard Echo", []int{7000, 7020}, []model.AIOWork{book(1, "Glass Orchard"), book(2, "Glass Orchard Echo")}},
	} {
		if got := decideCategorized(t, tc.title, tc.categories, tc.works...); got != tc.want {
			t.Errorf("%s: linked to %q", tc.title, got)
		}
	}
}
