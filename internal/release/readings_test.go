package release

import (
	"slices"
	"testing"
)

func TestReadingsKeepEveryPossibleTitle(t *testing.T) {
	titles := func(list []Parsed) []string {
		out := []string{}
		for _, p := range list {
			out = append(out, p.Title)
		}
		return out
	}
	for _, tc := range []struct {
		raw, literal   string
		longer, others []string
	}{
		{"The.Amber.Orchard.2021.1080p.WEB.x264", "The Amber Orchard", nil, []string{"The Amber Orchard 2021"}},
		{"The.French.Orchard.2021.1080p.WEB.x264", "The", []string{"The French Orchard"}, nil},
		{"Arden.English.S01.1080p.WEB.x264", "Arden", []string{"Arden English"}, nil},
		{"Amber.City.2049.2017.1080p.BluRay", "Amber City", nil, []string{"Amber City 2049"}},
		{"Amber.Police.1900.S01.1080p.WEB", "Amber Police", nil, []string{"Amber Police 1900"}},
		{"Amber.(2017).Welcome.To.The.Garden.1080p.BluRay", "Amber", nil, []string{"Amber (2017) Welcome To The Garden", "Amber () Welcome To The Garden"}},
		{"1954 - The Amber Orchard 1080p BluRay", "1954 - The Amber Orchard", nil, []string{"The Amber Orchard"}},
		{"Le verger d'ambre 2024 1080p (The Amber Orchard)", "Le verger d'ambre", nil, []string{"The Amber Orchard"}},
		{"The Amber Orchard Extended Cut 1080p BluRay", "The Amber Orchard Extended Cut", nil, []string{"The Amber Orchard"}},
	} {
		r := Read(tc.raw)
		if r.Literal.Title != tc.literal || !slices.Equal(titles(r.Longer), append([]string{}, tc.longer...)) {
			t.Errorf("%s: %q %q", tc.raw, r.Literal.Title, titles(r.Longer))
		}
		for _, title := range tc.others {
			if !slices.Contains(titles(r.Others), title) {
				t.Errorf("%s: %q is missing from %q", tc.raw, title, titles(r.Others))
			}
		}
	}
}

func TestReadingsKeepTheirYearAndEpisode(t *testing.T) {
	r := Read("Amber.City.2049.2017.1080p.BluRay")
	if r.Literal.Year == nil || *r.Literal.Year != 2049 || r.Others[0].Year == nil || *r.Others[0].Year != 2017 {
		t.Fatal("the number of the title and the release year were confused", r)
	}
	if r = Read("Amber Tales 113 VOSTFR"); r.Absolute == nil || r.Absolute.Title != "Amber Tales" || !slices.Equal(r.Absolute.Episodes, []int{113}) {
		t.Fatal("an absolute episode was not read", r.Absolute)
	}
	for _, raw := range []string{"Amber.Tales.S01E03.1080p.WEB", "Amber Tales 9 1080p", "Amber.Tales.2024.1080p"} {
		if r = Read(raw); r.Absolute != nil {
			t.Error("another number became an absolute episode", raw, r.Absolute)
		}
	}
}

func TestBroadcastDayIsNotNumberingOrAReleaseYear(t *testing.T) {
	for _, raw := range []string{"Amber Evening 17-09-2024 1080p WEB", "Amber.Evening.2024.09.17.1080p.WEB"} {
		p := Parse(raw)
		if p.Title != "Amber Evening" || p.Date != "2024-09-17" || p.Year == nil || *p.Year != 2024 || len(p.Seasons)+len(p.Episodes) > 0 || p.InvalidNumbering {
			t.Errorf("%s: %+v", raw, p)
		}
	}
	if p := Parse("Amber Evening Season 2025 1080p WEB"); len(p.Seasons) != 0 || p.InvalidNumbering {
		t.Errorf("a year became a season: %+v", p)
	}
}
