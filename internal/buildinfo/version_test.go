package buildinfo

import "testing"

func TestBuildDisplayIdentifiesTheProductAndPublishedRelease(t *testing.T) {
	for _, tc := range []struct{ input, expected string }{
		{"27802ea1a585d6f3132676b78f4a829e07ae7e82", Release + ".27802ea1a585"},
		{"27802ea1a585", Release + ".27802ea1a585"},
		{"2.3.0", "2.3.0"},
		{"2.3.0-custom", "2.3.0-custom"},
		{"", Release + ".dev"},
		{"dev", Release + ".dev"},
		{"not-a-revision", "not-a-revision"},
	} {
		if got := Display(tc.input); got != tc.expected {
			t.Errorf("display %q = %q, want %q", tc.input, got, tc.expected)
		}
	}
}
