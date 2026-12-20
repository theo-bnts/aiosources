package matching

import (
	"fmt"
	"slices"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

func matchingNumber(n int) *int { return &n }

func TestSourceNumberingCorroboratesSeasonAndEpisodeYears(t *testing.T) {
	candidate := Candidate{EntryID: "1", WorkID: "1", Source: "tmdb", SourceID: "101", Type: "tv", Titles: []string{"Example Serial"}, Years: []int{2018}, SeasonYears: map[int]int{2: 2020}, EpisodeYears: map[string]int{"2:3": 2021}, IDs: map[string]string{"imdb": "tt1234567"}}
	for _, tc := range []struct {
		name, title     string
		season, episode *int
		matched         bool
	}{
		{"episode metadata", "Example.Serial.2021.1080p", matchingNumber(2), matchingNumber(3), true},
		{"season metadata", "Example.Serial.2020.1080p", matchingNumber(2), nil, true},
		{"season spans calendar years", "Example.Serial.S02.2021.1080p", nil, nil, true},
		{"source pack spans calendar years", "Example.Serial.2021.1080p", matchingNumber(2), nil, true},
		{"parsed season", "Example.Serial.S02.2020.1080p", nil, nil, true},
		{"unsupported year", "Example.Serial.2024.1080p", matchingNumber(2), matchingNumber(3), false},
		{"unknown season", "Example.Serial.2020.1080p", matchingNumber(3), nil, false},
		{"contradictory season", "Example.Serial.S01E03.2018.1080p", matchingNumber(2), matchingNumber(3), false},
		{"contradictory episode", "Example.Serial.S02E02.2020.1080p", matchingNumber(2), matchingNumber(3), false},
		{"invalid numbering", "Example.Serial.2018.1080p", matchingNumber(-1), nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := release.Parse(tc.title)
			d := ChooseMatch(p, []Candidate{candidate}, SourceIDs{}, false, release.SourceEpisode{Season: tc.season, Episode: tc.episode})
			if (d.Status == "matched") != tc.matched {
				t.Fatalf("unsafe or lost correspondence: %+v, parsed %+v", d, p)
			}
		})
	}
}

func TestVerifiedIdentifierDisambiguatesYearlessSeasonPacks(t *testing.T) {
	first := Candidate{EntryID: "1", WorkID: "1", Source: "tmdb", SourceID: "101", Type: "tv", Titles: []string{"Example Serial"}, Years: []int{2018}, IDs: map[string]string{"imdb": "tt1234567", "tvdb": "201"}}
	second := Candidate{EntryID: "2", WorkID: "2", Source: "tmdb", SourceID: "102", Type: "tv", Titles: []string{"Example Serial"}, Years: []int{2024}, IDs: map[string]string{"imdb": "tt2345678", "tvdb": "202"}}
	for _, tc := range []struct {
		name    string
		ids     SourceIDs
		matched bool
	}{
		{"IMDb", SourceIDs{IMDb: "tt1234567"}, true},
		{"TMDB", SourceIDs{TMDB: "101"}, true},
		{"TVDB", SourceIDs{TVDB: "201"}, true},
		{"agreeing identifiers", SourceIDs{TMDB: "101", IMDb: "tt1234567", TVDB: "201"}, true},
		{"no identifier", SourceIDs{}, false},
		{"conflicting identifiers", SourceIDs{TMDB: "101", IMDb: "tt2345678"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := ChooseMatch(release.Parse("Example.Serial.S01-S03.COMPLETE.1080p"), []Candidate{first, second}, tc.ids, false, release.SourceEpisode{})
			if (d.Status == "matched") != tc.matched || (d.Winner != nil && d.Winner.WorkID != "1") {
				t.Fatalf("wrong homonym decision: %+v", d)
			}
		})
	}
	if d := ChooseMatch(release.Parse("Example.Serial.S01.2024"), []Candidate{first, second}, SourceIDs{IMDb: "tt1234567"}, false, release.SourceEpisode{}); d.Status == "matched" {
		t.Fatal("an identifier overrode an explicit conflicting year")
	}
}

func TestEpisodeMarkersDoNotConsumeDigitsInsideTitles(t *testing.T) {
	for _, title := range []string{"Zone51", "Village2", "TheRidge17"} {
		t.Run(title, func(t *testing.T) {
			p := release.Parse(title + ".2021.1080p")
			if p.Type != "" || len(p.Episodes) != 0 || p.Normalized != release.Normalize(title) {
				t.Fatalf("movie title became episode numbering: %+v", p)
			}
			c := Candidate{EntryID: "1", WorkID: "1", Type: "movie", Titles: []string{title}, Years: []int{2021}}
			if d := ChooseMatch(p, []Candidate{c}, SourceIDs{}, false, release.SourceEpisode{}); d.Status != "matched" {
				t.Fatalf("lost complete title and year: %+v", d)
			}
		})
	}
	for _, title := range []string{"Example.S01E02", "Example.S01E02E03", "Example.S01E02-E03", "Example.S01.E02"} {
		p := release.Parse(title)
		if !slices.Contains(p.Seasons, 1) || !slices.Contains(p.Episodes, 2) {
			t.Fatalf("lost structured numbering for %s: %+v", title, p)
		}
		if title == "Example.S01E02E03" && !slices.Contains(p.Episodes, 3) {
			t.Fatal("lost concatenated episodes")
		}
	}
	for _, title := range []string{"Example.S01.Episode03", "Example.Season01.Episode03", "Example.S01.Episode 03", "Example.S01.Ep03", "Example.S01Episode03", "Example.S01Ep03", "Example.S01.Episode02-Episode03", "Example.S01E02-Episode03", "Example.S01E02-Ep03"} {
		p := release.Parse(title)
		if !slices.Contains(p.Seasons, 1) || !slices.Contains(p.Episodes, 3) || p.Pack {
			t.Fatalf("lost explicit word-based numbering for %s: %+v", title, p)
		}
		if _, ok := release.SelectFile([]model.AIOFile{{Path: title + ".mkv", Size: 10}}, release.Resource{Type: "series", Season: matchingNumber(1), Episode: matchingNumber(3)}); !ok {
			t.Fatal("lost explicitly numbered episode file", title)
		}
	}
}

func TestMultiSeasonPacksRetainCoveredSeasonsAndVetoContradictions(t *testing.T) {
	for _, season := range []int{1, 2, 3, 4} {
		r := release.Resource{Type: "series", Season: matchingNumber(season), Episode: matchingNumber(4)}
		record := model.AIORecord{Title: "Example.Serial.S01-S03.COMPLETE", Season: matchingNumber(1)}
		if got := release.MatchesEpisode(record, release.Parse(record.Title), r); got != (season <= 3) {
			t.Fatalf("season %d in explicit pack: %t", season, got)
		}
	}
	for _, record := range []model.AIORecord{
		{Title: "Example.Serial.S01E02", Season: matchingNumber(2), Episode: matchingNumber(2)},
		{Title: "Example.Serial.S01E03", Season: matchingNumber(1), Episode: matchingNumber(2)},
		{Title: "Example.Serial.S01-S03.COMPLETE", Season: matchingNumber(4)},
	} {
		r := release.Resource{Type: "series", Season: record.Season, Episode: matchingNumber(2)}
		if release.MatchesEpisode(record, release.Parse(record.Title), r) {
			t.Fatalf("contradictory listing evidence accepted: %+v", record)
		}
	}
}

func TestSpacedSeasonPacksKeepTheirExplicitPackMarker(t *testing.T) {
	for _, title := range []string{"Example Serial Season 1 - 3 COMPLETE", "Example Serial S01 - 03 Pack", "Example Serial Saison 1 - 3 Intégrale"} {
		p := release.Parse(title)
		if !p.Pack || p.InvalidNumbering || len(p.Seasons) != 3 || len(p.Episodes) != 0 {
			t.Fatalf("spaced season range became an episode: %s: %+v", title, p)
		}
		for _, season := range []int{1, 2, 3, 4} {
			r := release.Resource{Type: "series", Season: matchingNumber(season), Episode: matchingNumber(4)}
			if got := release.MatchesEpisode(model.AIORecord{Title: title}, p, r); got != (season <= 3) {
				t.Fatalf("wrong season %d in explicit pack %s", season, title)
			}
		}
	}
}

func TestSeasonFolderQualifiesNumericEpisodeFiles(t *testing.T) {
	r := release.Resource{Type: "series", Season: matchingNumber(2), Episode: matchingNumber(3)}
	for _, name := range []string{"Example Serial/Season 02/03.mkv", "Example.Serial.S02/03 - Example title.mp4", `Example Serial\Season 02\03.mkv`} {
		t.Run(name, func(t *testing.T) {
			files := []model.AIOFile{{Path: name, Size: 10}, {Path: "Example Serial/Season 01/03.mkv", Size: 999}}
			if f, ok := release.SelectFile(files, r); !ok || f.Path != name {
				t.Fatalf("lost proven episode: %+v %t", f, ok)
			}
			if _, ok := release.SelectFile(append(files, model.AIOFile{Path: "Example.Serial.S02E03.mp4", Size: 20}), r); ok {
				t.Fatal("ambiguous episode accepted")
			}
		})
	}
	for _, name := range []string{"03.mkv", "Example Serial/03.mkv", "Example.Serial.S02/2021.mkv", "Example.Serial.S02/Extras/03.mkv", "Example.Serial.S02/04.mkv", "Example.Serial.S02-S03/03.mkv", "Example.Serial.S02-S03/E03.mkv", "Example.Serial.S02.S03-S01/03.mkv", "Example.Serial.S02/Season03-01/E03.mkv"} {
		if _, ok := release.SelectFile([]model.AIOFile{{Path: name, Size: 10}}, r); ok {
			t.Fatal(fmt.Sprintf("guessed missing, ambiguous or contradictory numbering in %s", name))
		}
	}
}

func TestMalformedRangesNeverBecomeUnscopedPacks(t *testing.T) {
	r := release.Resource{Type: "series", Season: matchingNumber(1), Episode: matchingNumber(3)}
	c := Candidate{WorkID: "1", EntryID: "1", Type: "tv", Titles: []string{"Example Serial"}, Years: []int{2021}}
	for _, title := range []string{"Example.Serial.S03-S01.2021", "Example.Serial.S01-S200.2021", "Example.Serial.S01E05-E03.2021", "Example.Serial.S01E001-E500.2021", "Example.Serial.S01E05-Episode03.2021", "Example.Serial.S01E001-Ep500.2021", "Example Serial - 05-03", "Example Serial - 001-500"} {
		p := release.Parse(title)
		if d := ChooseMatch(p, []Candidate{c}, SourceIDs{}, false, release.SourceEpisode{}); d.Status == "matched" {
			t.Fatal("invalid range was identified", title)
		}
		if release.MatchesEpisode(model.AIORecord{Title: title}, p, r) {
			t.Fatal("invalid range became an unscoped stream", title)
		}
		if _, ok := release.SelectFile([]model.AIOFile{{Path: title + ".mkv", Size: 100}}, r); ok {
			t.Fatal("invalid file range was selected", title)
		}
	}
}

func TestReleaseTextRequiresLosslessDecoding(t *testing.T) {
	for raw, want := range map[string]string{
		"RÃ©cit.dâ\u0080\u0099hiver": "Récit.d’hiver",
		"Âme d'été":                  "Âme d'été",
		"Un été Ã Paris":             "Un été Ã Paris",
		"Été Ã©":                     "Été Ã©",
		"東京 Ã©":                      "東京 Ã©",
		"RÃ©cit ï¿½":                 "RÃ©cit ï¿½",
	} {
		if got := releaseText(raw); got != want {
			t.Errorf("%q became %q, want %q", raw, got, want)
		}
	}
	r := model.AIORecord{Title: "RÃ©cit.d.hiver.2024.FRENCH"}
	find := func(f model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
		if f.Title != "recit d hiver" {
			t.Fatalf("bad query %q", f.Title)
		}
		return []model.AIOWork{{ID: 1, Type: "movie", Titles: []string{"Récit d'hiver"}, Years: []int{2024}}}, false, nil
	}
	res, err := Decide(r, find)
	if err != nil || res.Work == nil || res.Record.Title != r.Title {
		t.Fatalf("source text lost or alias not recognized: %+v %v", res, err)
	}
	r.VideoType = "tv"
	res, err = Decide(r, find)
	if err != nil || res.Work != nil || res.Status != "unmatched" || res.Record.Title != r.Title {
		t.Fatalf("repaired title overrode the source type: %+v %v", res, err)
	}
	r.Title = "RÃ©cit.d.hiver.S04E01"
	tv := model.AIOWork{ID: 2, TMDB: "234", Type: "tv", Titles: []string{"Récit d'hiver"}, SeasonYears: map[int]int{1: 2020}}
	find = func(model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
		return []model.AIOWork{tv}, false, nil
	}
	res, err = Decide(r, find)
	if err != nil || res.Work != nil || res.Status != "unmatched" || len(res.Seasons) != 1 || res.Seasons[0].Season != 4 {
		t.Fatalf("unverified season: %+v %v", res, err)
	}
	tv.SeasonYears[4] = 2024
	res, err = Decide(r, find)
	if err != nil || res.Work == nil || res.Work.ID != tv.ID {
		t.Fatalf("verified season: %+v %v", res, err)
	}
}
