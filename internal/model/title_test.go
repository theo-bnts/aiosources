package model

import (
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
		{"Le Cœur d'ambre", "Le coeur d ambre"},
		{"Élan d'été", "elan dete"},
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
