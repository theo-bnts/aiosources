package matching

import (
	"slices"
	"testing"

	"github.com/theo-bnts/aiosources/internal/games"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

func TestGameIdentificationKeepsPlatformsSequelsAndOtherMediaSeparate(t *testing.T) {
	game := model.AIOWork{ID: 1, IGDB: "101", Type: "game", Titles: []string{"Synthetic Odyssey"}, Years: []int{2024}, Game: model.GameInformation{Platforms: []model.GamePlatform{{ID: 6, Name: "PC (Microsoft Windows)", Slug: "win"}}}}
	for _, tc := range []struct {
		title  string
		native string
		kind   string
		want   string
	}{
		{"Synthetic.Odyssey.PC.v1.2.3", "", "game", "matched"},
		{"Synthetic.Odyssey.PC.ISO", "", "game", "matched"},
		{"Synthetic.Odyssey.PS5", "", "game", "unmatched"},
		{"Synthetic.Odyssey.2.PC", "", "game", "unmatched"},
		{"Synthetic.Odyssey.PC", "102", "game", "unmatched"},
		{"Synthetic.Odyssey.PC", "101", "game", "matched"},
		{"Synthetic.Odyssey.Collection.PC", "", "game", "ambiguous"},
		{"Synthetic.Odyssey.DLC.PC", "", "game", "unmatched"},
		{"Synthetic.Odyssey.(2020).PC", "", "game", "unmatched"},
		{"Synthetic.Odyssey.PC", "", "movie", "unmatched"},
	} {
		t.Run(tc.title+tc.native+tc.kind, func(t *testing.T) {
			r := model.AIORecord{Title: tc.title, IGDB: tc.native, GameHints: model.GameHints{Kind: "game", IGDB: tc.native}}
			if tc.kind == "movie" {
				r.VideoType = "movie"
			}
			p := games.ParseRelease(r)
			result, err := decideGame(r, p, func(filter model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
				if filter.Type != "game" || !filter.ExactOnly {
					t.Fatal("game discovery changed video safety")
				}
				return []model.AIOWork{game}, false, nil
			})
			if err != nil || result.Status != tc.want {
				t.Fatalf("status %s, expected %s (%s): %v", result.Status, tc.want, p.Normalized, err)
			}
		})
	}
	if p := games.ParseRelease(model.AIORecord{Title: "Synthetic Odyssey S01E02 1080p", GameHints: model.GameHints{Categories: []int{5000}}}); p.Game {
		t.Fatal("ordinary series became a game")
	}
	for _, title := range []string{"Amber.Switch.2024.1080p", "Example.Switch.2.2026.1080p", "Synthetic.Portable.2024.720p", "An.Ancient.Console.2024", "Synthetic.Windows.2024"} {
		if p := games.ParseRelease(model.AIORecord{Title: title}); p.Game {
			t.Fatal("an ordinary title word became game evidence", title)
		}
	}
	if p := games.ParseRelease(model.AIORecord{Title: "Synthetic.Odyssey-GOG", VideoType: "movie"}); p.Game {
		t.Fatal("inferred game evidence displaced an explicit video type")
	}
	if p := games.ParseRelease(model.AIORecord{Title: "Synthetic.Odyssey-GOG"}); !p.Game || p.Normalized != "synthetic odyssey" {
		t.Fatal("a game storefront label was not recognized")
	}
	if p := games.ParseRelease(model.AIORecord{Title: "Synthetic.Odyssey.PC", GameHints: model.GameHints{Categories: []int{4000, 4050}}}); !p.Game || p.Conflict {
		t.Fatal("the parent PC category contradicted its Games subcategory")
	}
	if p := games.ParseRelease(model.AIORecord{Title: "Synthetic 2024 PC", GameHints: model.GameHints{Kind: "game"}}); !slices.Contains([]string{p.Normalized}, "synthetic 2024") {
		t.Fatal("a numbered game title lost its year")
	}
	for _, title := range []string{"Synthetic.Odyssey.Switch.NSP", "Synthetic.Odyssey.NDS.ROM", "Synthetic.Odyssey.PSP.ISO"} {
		p := games.ParseRelease(model.AIORecord{Title: title, GameHints: model.GameHints{Kind: "game"}})
		if p.Normalized != "synthetic odyssey" || len(p.Platforms) != 1 {
			t.Fatal("game package format displaced the title or platform", title, p)
		}
	}
}

func TestGameArchivesUseFileSelectionWithoutBecomingVideos(t *testing.T) {
	r, err := release.ParseID("igdb:101", "game")
	if err != nil {
		t.Fatal(err)
	}
	files := []model.AIOFile{{Path: "Synthetic.Game.iso", Size: 100}, {Path: "readme.txt", Size: 2}}
	file, ok := release.SelectFile(files, r)
	if !ok || file.Path != "Synthetic.Game.iso" {
		t.Fatal("game archive was rejected")
	}
	files = append(files, model.AIOFile{Path: "Synthetic.Game.part2.rar", Size: 50})
	if _, ok = release.SelectFile(files, r); ok {
		t.Fatal("multiple archives silently selected")
	}
	if _, ok = release.SelectFile(files, release.Resource{Type: "movie"}); ok {
		t.Fatal("archives became a video")
	}
	if _, err = release.ParseID("igdb:101:1", "game"); err == nil {
		t.Fatal("game accepted video numbering")
	}
}

func TestGameReleaseTechnicalLabelsPreserveExactIdentity(t *testing.T) {
	work := model.AIOWork{Type: "game", IGDB: "101", Titles: []string{"Example Odyssey"}, Game: model.GameInformation{Platforms: []model.GamePlatform{{Name: "PC (Microsoft Windows)"}}}}
	for _, suffix := range []string{
		".v.1.2.3.Portable.FRENCH.MULTI10.x86_64-NoTag",
		" (V12345678) [WIN X64 MULTI PORTABLE] [MULTI]",
		".Windows.x64.Multi.Portable-GOG",
		".v1.2.3-[NoTag-Portable]",
		".[GOG.Portable]",
		".MULTI14.PORTABLE-NoTag",
		"-NoTag",
		"-UnknownGroup",
	} {
		r := model.AIORecord{Title: "Example.Odyssey" + suffix, GameHints: model.GameHints{Kind: "game"}}
		parsed := games.ParseRelease(r)
		result, err := decideGame(r, parsed, func(model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
			return []model.AIOWork{work}, false, nil
		})
		if err != nil || result.Status != "matched" || parsed.Normalized != "example odyssey" {
			t.Fatalf("technical suffix %q changed the identity: %+v, %s, %v", suffix, parsed, result.Status, err)
		}
	}
	for _, suffix := range []string{".2.WIN.X64", ".Deluxe.Edition.WIN.X64", ".Update.v1.2.3-GOG", ".DLC.v1.2.3-GOG", "-Reborn", ".Linux.x64"} {
		r := model.AIORecord{Title: "Example.Odyssey" + suffix, GameHints: model.GameHints{Kind: "game"}}
		result, err := decideGame(r, games.ParseRelease(r), func(model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
			return []model.AIOWork{work}, false, nil
		})
		if err != nil || result.Status == "matched" {
			t.Fatalf("distinct or incompatible release %q became the base game: %s, %v", suffix, result.Status, err)
		}
	}
	for _, title := range []string{"Example.Odyssey-Notag", "Example.Win.x64", "Example.Odyssey-ExampleTeam"} {
		if parsed := games.ParseRelease(model.AIORecord{Title: title}); parsed.Game {
			t.Fatal("a weak label became independent game evidence", title)
		}
	}
}

func TestGameImageTitlesNeedTheRightPlatformAndCompleteAlias(t *testing.T) {
	for _, tc := range []struct {
		raw, title, platform string
		match                bool
	}{
		{"Celestial.Harbor.CELEST.PS2.CHD", "Celestial Harbor", "PS2", true},
		{"Celestial.Harbor.Portable.CELEST.PSP.CSO", "Celestial Harbor Portable", "PSP", true},
		{"Celestial.Harbor.2.Wii.RVZ", "Celestial Harbor 2", "Wii", true},
		{"Celestial Harbor [WIN MULTI PORTABLE]", "Celestial Harbor", "Windows", true},
		{"Celestial Harbor [WIN MULTI]", "Celestial Harbor", "Linux", false},
		{"Celestial.Harbor.CELEST.PS2.CHD", "Celestial Harbor", "PSP", false},
		{"Celestial.Harbor.DELUXE.PS2.CHD", "Celestial Harbor", "PS2", false},
		{"Celestial.Harbor.2.PS2.CHD", "Celestial Harbor", "PS2", false},
		{"Celestial.Harbor.PSP.CHD", "Celestial Harbor", "PSP", false},
		{"Celestial.Harbor.Wii.DLC.RVZ", "Celestial Harbor", "Wii", false},
	} {
		r := model.AIORecord{Title: tc.raw, GameHints: model.GameHints{Kind: "game"}}
		res, err := Decide(r, func(f model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
			if !f.ExactOnly || f.Type != "game" {
				t.Fatal(f)
			}
			return []model.AIOWork{{ID: 1, Type: "game", Titles: []string{tc.title}, Game: model.GameInformation{Platforms: []model.GamePlatform{{Name: tc.platform}}}}}, false, nil
		})
		if err != nil || (res.Work != nil) != tc.match {
			t.Errorf("%s on %s: %s (%v)", tc.raw, tc.platform, res.Status, err)
		}
	}
}

func TestGameReadingsAreDecidedByTheCatalog(t *testing.T) {
	game := func(id int64, year int, platform string, titles ...string) model.AIOWork {
		return model.AIOWork{ID: id, Type: "game", IGDB: "10", DisplayTitle: titles[0], Titles: titles, Years: []int{year}, Game: model.GameInformation{Platforms: []model.GamePlatform{{Name: platform}}}}
	}
	quest := game(1, 2020, "PC (Microsoft Windows)", "Amber Quest")
	for _, tc := range []struct {
		name, title string
		works       []model.AIOWork
		status      string
		id          int64
	}{
		{"version and storefront", "Amber.Quest.v1.2.3-GOG", []model.AIOWork{quest}, "matched", 1},
		{"build", "Amber Quest Build 1234567 [Example Build]", []model.AIOWork{quest}, "matched", 1},
		{"included content", "Amber Quest (v1.2 + 3 DLCs, MULTi12) [Example Build]", []model.AIOWork{quest}, "matched", 1},
		{"lost typography", "Keepers.Quest.v1.2.3-GOG", []model.AIOWork{game(1, 2020, "PC (Microsoft Windows)", "Keeper's Quest")}, "matched", 1},
		{"Roman sequel", "Amber.Quest.II.v1.2.3-GOG", []model.AIOWork{quest, game(2, 2022, "PC (Microsoft Windows)", "Amber Quest 2")}, "matched", 2},
		{"missing sequel", "Amber.Quest.3.v1.2.3-GOG", []model.AIOWork{quest, game(2, 2022, "PC (Microsoft Windows)", "Amber Quest 2")}, "unmatched", 0},
		{"label inside the title", "Amber Party Wii [PAL]", []model.AIOWork{game(1, 2010, "Wii", "Amber Party Wii"), game(2, 2003, "Wii", "Amber Party")}, "matched", 1},
		{"other platform", "Amber Quest [PS5]", []model.AIOWork{quest}, "unmatched", 0},
		{"year", "Amber Quest (2020) [GOG]", []model.AIOWork{quest, game(2, 1998, "PC (Microsoft Windows)", "Amber Quest")}, "matched", 1},
		{"homonyms", "Amber.Quest.v1.2.3-GOG", []model.AIOWork{quest, game(2, 1998, "PC (Microsoft Windows)", "Amber Quest")}, "ambiguous", 0},
		{"two games in one title", "Amber Quest + Glass Quest Remix (v1.2) [GOG]", []model.AIOWork{quest, game(2, 2017, "PC (Microsoft Windows)", "Amber Quest + Glass Quest Remix")}, "matched", 2},
		{"game and expansion", "Amber Quest + Second Chapter (v1.2) [GOG]", []model.AIOWork{quest, game(2, 2021, "PC (Microsoft Windows)", "Amber Quest: Second Chapter")}, "matched", 1},
		{"title around the version", "Amber.Quest.v1.2.3.Second.Chapter-GOG", []model.AIOWork{quest, game(2, 2021, "PC (Microsoft Windows)", "Amber Quest: Second Chapter")}, "matched", 2},
		{"version after a letter", "Amber Quest V 1.2.3 [GOG]", []model.AIOWork{quest}, "matched", 1},
		{"fifth game", "Amber Quest V 1.2.3 [GOG]", []model.AIOWork{quest, game(2, 2023, "PC (Microsoft Windows)", "Amber Quest V")}, "matched", 2},
		{"patch only", "Amber.Quest.Update.v1.2.3-GOG", []model.AIOWork{quest}, "unmatched", 0},
		{"additional content only", "Amber Quest (Update only) [PS4]", []model.AIOWork{game(1, 2020, "PlayStation 4", "Amber Quest")}, "unmatched", 0},
		{"collection", "Amber Quest Collection-GOG", []model.AIOWork{quest}, "ambiguous", 0},
		{"listed collection", "Amber Quest Collection-GOG", []model.AIOWork{quest, game(2, 2023, "PC (Microsoft Windows)", "Amber Quest Collection")}, "matched", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := model.AIORecord{Title: tc.title, GameHints: model.GameHints{Kind: "game"}}
			result, err := Decide(record, catalogOf(tc.works...))
			if err != nil || result.Status != tc.status || result.Work != nil && result.Work.ID != tc.id {
				t.Fatal(result.Status, result.Reason, result.Work, err)
			}
		})
	}
}

func TestGameLookupIncludesTheYearOfTheRelease(t *testing.T) {
	record := model.AIORecord{Title: "Amber Quest (2020) [GOG]", GameHints: model.GameHints{Kind: "game"}}
	_, err := Decide(record, func(filter model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
		if filter.Year == nil || *filter.Year != 2020 || !filter.ExactOnly || !slices.Contains(filter.Titles, "amber quest") {
			t.Fatal("the lookup lost its evidence", filter)
		}
		return nil, false, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
