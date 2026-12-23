package games

import (
	"slices"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func gameTitles(p Release) []string {
	titles := []string{}
	for _, reading := range p.Readings() {
		titles = append(titles, reading.Title)
	}
	return titles
}

// The readings are tried in order, so the most complete title comes first.
func TestParseReleaseReadings(t *testing.T) {
	for _, tc := range []struct {
		title     string
		readings  []string
		platforms []string
		year      int
	}{
		{title: "Example.Quest", readings: []string{"Example Quest"}},
		{title: "Example_Quest_v1.2.3", readings: []string{"Example Quest", "Example Quest"}},
		{title: "Example Quest 1.2.3", readings: []string{"Example Quest", "Example Quest"}},
		{title: "Example Quest Build 1234567 [Example Build]", readings: []string{"Example Quest", "Example Quest"}},
		{title: "Example Quest (2021) [Example Build]", readings: []string{"Example Quest"}, year: 2021},
		{title: "Example Quest 1850", readings: []string{"Example Quest 1850"}},
		{title: "Example Quest 2024", readings: []string{"Example Quest 2024", "Example Quest"}},
		{title: "[Example Site] Example Quest", readings: []string{"Example Quest"}},
		{title: "PC Example Simulator", readings: []string{"PC Example Simulator", "Example Simulator"}, platforms: []string{"windows"}},
		{title: "Example.Quest.MULTi12.PC", readings: []string{"Example Quest MULTi12 PC", "Example Quest MULTi12", "Example Quest"}, platforms: []string{"windows"}},
		{title: "Example Party Wii", readings: []string{"Example Party Wii", "Example Party"}, platforms: []string{"wii"}},
		{title: "Example.Quest.PS5-GOG", readings: []string{"Example Quest PS5", "Example Quest"}, platforms: []string{"ps5"}},
		{title: "Example Quest-NoTag", readings: []string{"Example Quest"}},

		// A "+" joins two titles, or a title and what comes with it.
		{title: "Example Quest + Example Garden", readings: []string{"Example Quest + Example Garden", "Example Quest"}},
		{title: "Example Quest + 3 DLCs", readings: []string{"Example Quest + 3 DLCs", "Example Quest"}},
		{title: "Example Quest v1.2 Second Chapter", readings: []string{"Example Quest Second Chapter", "Example Quest"}},
		{title: "Example V 1.0.3", readings: []string{"Example V", "Example", "Example"}},

		// A file that only completes a game keeps its label.
		{title: "Example Quest v1.2 Update", readings: []string{"Example Quest Update", "Example Quest Update"}},
		{title: "Example Quest (Update)", readings: []string{"Example Quest Update"}},
		{title: "Example Quest (Update only)", readings: []string{"Example Quest Update"}},
		{title: "Example Quest (Update 1.2)", readings: []string{"Example Quest"}},
		{title: "Example Quest (Day 1 Patch)", readings: []string{"Example Quest"}},
		{title: "Example Quest (DLC)", readings: []string{"Example Quest DLC"}},
		{title: "Example Quest (All DLCs)", readings: []string{"Example Quest"}},

		// Short console names are words, unless a tag holds them.
		{title: "Example Quest [GBA]", readings: []string{"Example Quest"}, platforms: []string{"gba"}},
		{title: "Example Quest (N64)", readings: []string{"Example Quest"}, platforms: []string{"n64"}},
		{title: "Example Garden [Quest 3]", readings: []string{"Example Garden"}, platforms: []string{"quest"}},
		{title: "Example GB Story", readings: []string{"Example GB Story"}},

		// Disc images repeat a title word as an uppercase code.
		{title: "Example.Quest.EXAMPL.PS2.CHD", readings: []string{"Example Quest"}, platforms: []string{"ps2"}},
		{title: "Example.Quest.DELUXE.PSP.CSO", readings: []string{"Example Quest DELUXE"}, platforms: []string{"psp"}},
		{title: "Example.Quest.2.Wii.RVZ", readings: []string{"Example Quest 2"}, platforms: []string{"wii"}},
	} {
		p := ParseRelease(model.AIORecord{Title: tc.title, GameHints: model.GameHints{Categories: []int{4000, 4050}}})
		year := 0
		if p.Year != nil {
			year = *p.Year
		}
		if !p.Game || p.Conflict || !slices.Equal(gameTitles(p), tc.readings) || !slices.Equal(p.Platforms, tc.platforms) || year != tc.year {
			t.Errorf("%s: %q on %q in %d (game %t, conflict %t)", tc.title, gameTitles(p), p.Platforms, year, p.Game, p.Conflict)
		}
	}
}

func TestTrailingYearIsAlsoReadAsTheYearOfTheGame(t *testing.T) {
	readings := ParseRelease(model.AIORecord{Title: "Example Quest 2024", GameHints: model.GameHints{Kind: "game"}}).Readings()
	if len(readings) != 2 || readings[0].Year != nil || readings[1].Year == nil || *readings[1].Year != 2024 {
		t.Fatalf("%+v", readings)
	}
}

func TestParseReleaseEvidenceAndConflicts(t *testing.T) {
	for name, tc := range map[string]struct {
		record         model.AIORecord
		game, conflict bool
	}{
		"nothing":            {record: model.AIORecord{Title: "Example Quest"}},
		"suffix alone":       {record: model.AIORecord{Title: "Example.Quest-GRP"}},
		"computer platform":  {record: model.AIORecord{Title: "Example Quest Windows"}},
		"ordinary switch":    {record: model.AIORecord{Title: "Example Switch"}},
		"console":            {record: model.AIORecord{Title: "Example Quest PS4"}, game: true},
		"store":              {record: model.AIORecord{Title: "Example Quest-GOG"}, game: true},
		"video with console": {record: model.AIORecord{Title: "Example Quest PS4", IMDb: "tt0000001"}},
		"declared kind":      {record: model.AIORecord{GameHints: model.GameHints{Kind: "Video Game"}}, game: true},
		"identifier":         {record: model.AIORecord{GameHints: model.GameHints{IGDB: "101"}}, game: true},
		"console category":   {record: model.AIORecord{GameHints: model.GameHints{Categories: []int{1000, 1080}}}, game: true},
		"game category":      {record: model.AIORecord{GameHints: model.GameHints{Categories: []int{4000, 4050}}}, game: true},
		"software category":  {record: model.AIORecord{GameHints: model.GameHints{Categories: []int{4000, 4010}}}},
		"category name":      {record: model.AIORecord{GameHints: model.GameHints{CategoryNames: []string{"Jeux vidéo"}}}, game: true},
		"other name":         {record: model.AIORecord{GameHints: model.GameHints{CategoryNames: []string{"Books"}}}},

		"game and audio":    {record: model.AIORecord{GameHints: model.GameHints{Categories: []int{4050, 3010}}}, game: true, conflict: true},
		"game and software": {record: model.AIORecord{GameHints: model.GameHints{Categories: []int{4050, 4010}}}, game: true, conflict: true},
		"game and video":    {record: model.AIORecord{VideoType: "movie", GameHints: model.GameHints{Kind: "game"}}, game: true, conflict: true},
		"game and book":     {record: model.AIORecord{BookHints: model.BookHints{Kind: "ebook"}, GameHints: model.GameHints{Kind: "game"}}, game: true, conflict: true},
		"other kind":        {record: model.AIORecord{GameHints: model.GameHints{Kind: "software", Categories: []int{4050}}}, game: true, conflict: true},
	} {
		if tc.record.Title == "" {
			tc.record.Title = "Example Quest"
		}
		if p := ParseRelease(tc.record); p.Game != tc.game || p.Conflict != tc.conflict {
			t.Errorf("%s: game %t, conflict %t", name, p.Game, p.Conflict)
		}
	}
}

func TestDeclaredPlatformsComeFirstWithoutDuplicates(t *testing.T) {
	p := ParseRelease(model.AIORecord{Title: "Example Quest PS5 Linux", GameHints: model.GameHints{Kind: "game", Platforms: []string{"PC", "PlayStation 5", "Windows", ""}}})
	if !slices.Equal(p.Platforms, []string{"windows", "ps5", "linux"}) {
		t.Fatalf("got %q", p.Platforms)
	}
}

func TestPlatformNames(t *testing.T) {
	for platform, names := range map[string][]string{
		"windows": {"PC", "Win64", "Win x64", "Win.x86_64", "PC (Microsoft Windows)"},
		"linux":   {"Linux", "SteamOS"}, "mac": {"Mac", "macOS", "OSX", "Mac OS X"},
		"ps": {"PS1", "PlayStation", "PlayStation 1"}, "ps2": {"PS2", "PlayStation 2"}, "ps3": {"PS3", "PlayStation 3"},
		"ps4": {"PS4", "PlayStation 4"}, "ps5": {"PS5", "PlayStation 5"},
		"psp": {"PSP", "PlayStation Portable"}, "vita": {"PS Vita", "PSVita", "PlayStation Vita"},
		"nds": {"DS", "NDS", "Nintendo DS"}, "3ds": {"3DS", "N3DS", "Nintendo 3DS"}, "ngc": {"GameCube", "Nintendo GameCube", "NGC"},
		"n64": {"N64", "Nintendo 64"}, "dc": {"Dreamcast"}, "wii": {"Wii"}, "wiiu": {"WiiU", "Wii U"},
		"switch": {"Switch", "NSW", "Nintendo Switch"}, "switch-2": {"Switch 2", "Switch2", "Nintendo Switch 2"},
		"xbox360": {"Xbox 360", "XBOX360"}, "xboxone": {"Xbox One", "XboxOne"}, "series-x-s": {"Xbox Series X", "Xbox Series S", "Xbox Series X|S"},
		"quest": {"Quest", "Quest 2", "Meta Quest 3", "Oculus Quest"}, "example-console": {"Example Console"},
	} {
		for _, name := range names {
			if got := Platform(name); got != platform {
				t.Errorf("%s: got %q, want %q", name, got, platform)
			}
		}
	}
	if got := PlatformsInTitle("Example Quest PS4 PS5 Example"); !slices.Equal(got, []string{"PS4", "PS5"}) {
		t.Errorf("got %q", got)
	}
}
