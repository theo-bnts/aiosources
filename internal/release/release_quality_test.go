package release

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

// These independently labelled synthetic examples cover the fields used by
// matching. They are not an estimate of accuracy on arbitrary release names.
func TestReleaseQualityExamples(t *testing.T) {
	body, err := os.ReadFile("testdata/parser-quality.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Title, Normalized string
		Year              *int
		Seasons, Episodes []int
		Pack              bool
	}
	if err := json.Unmarshal(body, &cases); err != nil {
		t.Fatal(err)
	}
	for _, test := range cases {
		t.Run(test.Title, func(t *testing.T) {
			got := Parse(test.Title)
			yearOK := got.Year == nil && test.Year == nil || got.Year != nil && test.Year != nil && *got.Year == *test.Year
			if got.Normalized != test.Normalized || !yearOK || !slices.Equal(got.Seasons, test.Seasons) || !slices.Equal(got.Episodes, test.Episodes) || got.Pack != test.Pack || got.InvalidNumbering {
				t.Fatalf("got %+v, expected %+v", got, test)
			}
		})
	}
}

func TestRelativeEpisodesDoNotPublishAbsoluteAnnotations(t *testing.T) {
	for _, title := range []string{"Example.Serial.S02E03.EP1158", "Example.Serial.S02E03 - Episode1158", "Example.Serial.S02 - 03"} {
		record := model.AIORecord{Title: title}
		for _, episode := range []int{3, 4, 1158} {
			resource := Resource{Type: "series", Season: new(2), Episode: &episode}
			if got := MatchesEpisode(record, Parse(title), resource); got != (episode == 3) {
				t.Fatalf("wrong relative episode %d for %s", episode, title)
			}
		}
	}
}

func TestEpisodeTitleThatStartsWithANumber(t *testing.T) {
	pack := func(third string) []model.AIOFile {
		files := make([]model.AIOFile, 12)
		for i := range files {
			files[i] = model.AIOFile{ID: int64(i + 1), Path: fmt.Sprintf("Example Show S01/Example Show - S01E%02d - Example.mkv", i+1), Size: 1}
		}
		files[2].Path = "Example Show S01/" + third
		return files
	}
	for _, third := range []string{"Example Show - S01E03 - 24 Hours Later.mkv", "Example Show - S01E03 - 1080p.mkv"} {
		files := pack(third)
		for episode := 1; episode <= 12; episode++ {
			got, ok := SelectFile(files, Resource{Type: "series", Season: new(1), Episode: &episode})
			if !ok || got.ID != int64(episode) {
				t.Errorf("episode %d with %q: %v %v", episode, third, got, ok)
			}
		}
	}
	record := model.AIORecord{Title: "Example Show - S01E03 - 24 Hours Later 1080p WEB"}
	if MatchesEpisode(record, Parse(record.Title), Resource{Type: "series", Season: new(1), Episode: new(10)}) {
		t.Error("the number of a title was offered as another episode")
	}
}

func TestTorznabEpisodeRequests(t *testing.T) {
	day := model.TorznabQuery{Season: new(2024), AirDate: "2024-05-12"}
	year := model.TorznabQuery{Season: new(2024)}
	numbered := model.TorznabQuery{Season: new(2024), Episode: new(5)}
	for title, want := range map[string][3]bool{
		"Example.Evening.2024.05.12.1080p":  {true, true, false},
		"Example Evening 2024-05-12 1080p":  {true, true, false},
		"Example Evening 12-05-2024 1080p":  {true, true, false},
		"Example.Evening.2024.05.13.1080p":  {false, true, false},
		"Example.Evening.2023.05.12.1080p":  {false, false, false},
		"Example.Evening.S2024E05.1080p":    {false, true, true},
		"Example.Evening.S2024.1080p":       {false, true, true},
		"Example.Evening.2024.1080p":        {false, false, false},
		"Example.Evening.S12E05.1080p":      {false, false, false},
		"Example.S12E05.2024.05.12.Evening": {true, true, false},
	} {
		record := model.AIORecord{Title: title}
		got := [3]bool{MatchesTorznabEpisode(record, day), MatchesTorznabEpisode(record, year), MatchesTorznabEpisode(record, numbered)}
		if got != want {
			t.Errorf("%s: %v", title, got)
		}
	}
}
