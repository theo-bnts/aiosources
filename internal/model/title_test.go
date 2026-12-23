package model

import (
	"regexp"
	"slices"
	"testing"
)

func TestSameTitleOnlyIgnoresTypography(t *testing.T) {
	for _, pair := range [][2]string{
		{"The Keeper's Orchard", "The Keepers Orchard"},
		{"Glass-Garden", "Glass Garden"},
		{"Amber & Glass", "Amber and Glass"},
		{"Amber et Glass", "Amber & Glass"},
		{"Amber Quest II", "Amber Quest 2"},
		{"Amber Quest V", "Amber Quest 5"},
		{"Amber Desert: Part Two", "Amber Desert Part 2"},
		{"Le désert, chapitre III", "Le desert chapitre three"},
		{"Le Cœur d'ambre", "Le coeur d ambre"},
		{"Élan d'été", "elan dete"},
		{"Biały Żółw", "Bialy Zolw"},
		{"Det Grønne Træskib", "Det Gronne Traeskib"},
		{"Kırmızı Balık", "Kirmizi Balik"},
		{"Das Mädchen im Mühlenhaus", "Das.Maedchen.im.Muehlenhaus"},
		{"Das Mädchen", "Das Madchen"},
		{"Йолка дома", "Иолка дома"},
		{"ガラスの庭", "ガラスの庭"},
		{"أحمد", "احمد"},
		{"Øde", "Ode"},
	} {
		if !SameTitle(pair[0], pair[1]) {
			t.Error("two spellings of one title differ", pair)
		}
	}
	for _, pair := range [][2]string{
		{"Amber Quest", "Amber Quest 2"},
		{"Amber Quest 2", "Amber Quest 3"},
		{"Amber Quest 1 12", "Amber Quest 11 2"},
		{"Amber x Glass", "Amber 10 Glass"},
		{"The Amber Orchard", "Amber Orchard"},
		{"A B C", "AB C"},
		{"Glass Garden", "Glass Gardens"},
		{"Two Gardens", "2 Gardens"},
		{"ガラス", "カラス"},
		{"दिल", "दाल"},
		{"มือ", "มอ"},
	} {
		if SameTitle(pair[0], pair[1]) {
			t.Error("two titles were merged", pair)
		}
	}
}

func TestTitleNumbersReadRomanSequels(t *testing.T) {
	for title, want := range map[string][]string{
		"Amber Quest":        {},
		"Amber Quest III":    {"3"},
		"Amber Quest 3":      {"3"},
		"Amber x Glass":      {},
		"X Marks the Garden": {},
		"Room 12 Part IV":    {"12", "4"},
	} {
		if got := TitleNumbers(title); !slices.Equal(got, want) {
			t.Errorf("%s: %v", title, got)
		}
	}
}

func TestWithoutPackageLabel(t *testing.T) {
	keep := regexp.MustCompile(`(?i)^dlc$`)
	for title, want := range map[string]string{
		"Example Quest-GRP": "Example Quest", "Example Quest-ExampleTeam": "Example Quest", "Example Quest (2019)-4GRP": "Example Quest (2019)",
		"Glass-Garden-GRP": "Glass-Garden", "Example Quest-GRP-SUB": "Example Quest-GRP",
	} {
		if got, ok := WithoutPackageLabel(title, keep); !ok || got != want {
			t.Errorf("%s: %q", title, got)
		}
	}
	for _, title := range []string{
		"Example Quest", "Example Quest-Reborn", "Example Quest-reborn", "Example Quest-III", "Example Quest-X2", "Example Quest-2099",
		"Example Quest-DLC", "Example Quest - GRP", "Example Quest -GRP", "EXAMPLE QUEST-GRP", "Example Quest-GRPGRPGRPGRPGRPGRPGRP", "-GRP",
	} {
		if got, ok := WithoutPackageLabel(title, keep); ok || got != title {
			t.Errorf("%s: %q", title, got)
		}
	}
}

func TestTitleSpellingsFindTheCatalogTypography(t *testing.T) {
	for _, tc := range []struct{ title, catalog string }{
		{"The Keepers Orchard", "The Keeper's Orchard"},
		{"Amber and Glass", "Amber & Glass"},
		{"Amber Quest 2", "Amber Quest II"},
		{"Amber Quest II", "Amber Quest 2"},
		{"Le coeur d ambre", "Le Cœur d'ambre"},
		{"Glass Garden", "GlassGarden"},
	} {
		if spellings := TitleSpellings(tc.title); spellings[0] != NormalizeTitle(tc.title) || !slices.Contains(spellings, NormalizeTitle(tc.catalog)) || !SameTitle(tc.title, tc.catalog) {
			t.Error("the catalog spelling is not looked up", tc, spellings)
		}
	}
}

func TestPlainTitlesAreTheOnesReleaseNamesWrite(t *testing.T) {
	got := PlainTitles([]string{"Biały Żółw", "BIAŁY ŻÓŁW", "Ørn", "Orn", "Élan", "Þing"})
	if !slices.Equal(got, []string{"Bialy Żólw", "Thing"}) {
		t.Fatal(got)
	}
}
