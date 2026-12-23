package model

import (
	"reflect"
	"slices"
	"testing"
)

// A site numbers its own categories freely, so only the standard fields can
// declare a Torznab range. Names are read from every category field.
func TestSourceHintsReadTorznabNumbersFromStandardFieldsOnly(t *testing.T) {
	read := map[string]func(map[string]any) ([]int, []string){
		"book": func(f map[string]any) ([]int, []string) { h := BookSourceHints(f); return h.Categories, nil },
		"game": func(f map[string]any) ([]int, []string) {
			h := GameSourceHints(f)
			return h.Categories, h.CategoryNames
		},
		"music": func(f map[string]any) ([]int, []string) {
			h := MusicSourceHints(f)
			return h.Categories, h.CategoryNames
		},
		"software": func(f map[string]any) ([]int, []string) {
			h := SoftwareSourceHints(f)
			return h.Categories, h.CategoryNames
		},
	}
	for domain, hints := range read {
		for _, native := range []any{"3010", 4050, "7030", []any{"4000"}} {
			if numbers, names := hints(map[string]any{"category": native}); len(numbers) != 0 || slices.ContainsFunc(names, func(name string) bool { return name != "" }) {
				t.Errorf("%s: native category %v read as numbers %v, names %q", domain, native, numbers, names)
			}
		}
		numbers, names := hints(map[string]any{
			"category":   "Lossless",
			"categories": []any{"3000", "3010;3040"},
			"attributes": map[string][]string{"category": {"3040"}, "categories": {"3050, 3060"}},
		})
		if want := []int{3000, 3010, 3040, 3040, 3050, 3060}; !reflect.DeepEqual(numbers, want) {
			t.Errorf("%s: numbers=%v, want %v", domain, numbers, want)
		}
		if domain != "book" && !slices.Contains(names, "Lossless") {
			t.Errorf("%s: names=%q", domain, names)
		}
	}
}
