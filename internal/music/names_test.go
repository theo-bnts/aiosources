package music

import (
	"slices"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func musicRecord(title string) model.AIORecord {
	return model.AIORecord{Title: title, MusicHints: model.MusicHints{Kind: "music"}}
}

func TestMusicReadingsSeparateTheAlbumFromItsRelease(t *testing.T) {
	for _, tc := range []struct{ raw, artist, title string }{
		{"Synthetic Duo - Neon Horizon (2024) [FLAC]", "Synthetic Duo", "Neon Horizon"},
		{"Synthetic Duo - Neon Horizon (Deluxe Edition) 2024 FLAC", "Synthetic Duo", "Neon Horizon"},
		{"Synthetic Duo - Neon Horizon (2024 Remaster) [MP3 320]", "Synthetic Duo", "Neon Horizon"},
		{"Synthetic Duo - 2024 - Neon Horizon [FLAC]", "Synthetic Duo", "Neon Horizon"},
		{"Synthetic Duo - 2024 Neon Horizon [FLAC]", "Synthetic Duo", "Neon Horizon"},
		{"Synthetic Duo (UK) - Neon Horizon [FLAC]", "Synthetic Duo", "Neon Horizon"},
		{"Neon Horizon - Synthetic Duo (2024) [FLAC]", "Synthetic Duo", "Neon Horizon"},
		{"Jazz - Synthetic Duo - Neon Horizon [FLAC]", "Synthetic Duo", "Neon Horizon"},
		{"Synthetic Duo - Neon Horizon (2024, 16-44 FLAC)", "Synthetic Duo", "Neon Horizon"},
		{"[Orbit] Synthetic Duo - Neon Horizon [FLAC]", "Synthetic Duo", "Neon Horizon"},
		{"VA - Neon Horizon (2024) [MP3 320]", VariousArtists, "Neon Horizon"},
		{"Synthetic Duo - 1999 [FLAC]", "Synthetic Duo", "1999"},
	} {
		if p := ParseRecord(musicRecord(tc.raw)); !slices.Contains(p.Readings, Reading{tc.artist, tc.title}) {
			t.Errorf("%s: %q by %q is missing from %q", tc.raw, tc.title, tc.artist, p.Readings)
		}
	}
}

// Another recording is another album, so its note never disappears.
func TestMusicReadingsKeepTheRecording(t *testing.T) {
	for _, raw := range []string{
		"Synthetic Duo - Neon Horizon (Live 2024) [FLAC]",
		"Synthetic Duo - Neon Horizon (Remixes) [FLAC]",
		"Synthetic Duo - Neon Horizon, Vol. 2 [FLAC]",
		"Synthetic Duo - Neon Horizon (Pt. 2) [FLAC]",
		"Synthetic Duo - Neon Horizon (Demos, 2024) [FLAC]",
	} {
		if p := ParseRecord(musicRecord(raw)); slices.Contains(p.Readings, Reading{"Synthetic Duo", "Neon Horizon"}) {
			t.Errorf("%s was read as the original album: %q", raw, p.Readings)
		}
	}
}

func TestMusicSizeExcludesAnotherKindOfRelease(t *testing.T) {
	const megabyte = 1_000_000
	album := model.MusicInformation{PrimaryType: "album", TrackCounts: []int{12}}
	single := model.MusicInformation{PrimaryType: "single", TrackCounts: []int{1, 2}}
	for _, tc := range []struct {
		title string
		size  int64
		info  model.MusicInformation
		want  bool
	}{
		{"Synthetic Duo - Neon Horizon [FLAC]", 350 * megabyte, album, true},
		{"Synthetic Duo - Neon Horizon [FLAC]", 350 * megabyte, single, false},
		{"Synthetic Duo - Neon Horizon [FLAC]", 20 * megabyte, single, true},
		{"Synthetic Duo - Neon Horizon [MP3 320]", 3 * megabyte, album, false},
		{"Synthetic Duo - Neon Horizon [FLAC]", 9000 * megabyte, album, true},
		{"Synthetic Duo - Neon Horizon [FLAC]", 0, single, true},
		{"Synthetic Duo - Neon Horizon [FLAC]", 350 * megabyte, model.MusicInformation{PrimaryType: "single"}, true},
	} {
		if got := ParseRecord(musicRecord(tc.title)).CanHaveSize(tc.size, tc.info); got != tc.want {
			t.Errorf("%s with %d bytes and %+v: %v", tc.title, tc.size, tc.info, got)
		}
	}
}

func TestSameAlbumOnlyMergesCatalogDuplicates(t *testing.T) {
	album := func(change func(*model.AIOWork)) model.AIOWork {
		w := model.AIOWork{DisplayTitle: "Neon Horizon", Years: []int{2024}, Music: model.MusicInformation{ArtistCredit: "Synthetic Duo", PrimaryType: "album", TrackCounts: []int{10, 12}}}
		change(&w)
		return w
	}
	original := album(func(*model.AIOWork) {})
	if !SameAlbum(original, album(func(w *model.AIOWork) { w.DisplayTitle, w.Music.TrackCounts = "Neon horizon", []int{12} })) {
		t.Error("a duplicate was treated as another album")
	}
	for name, change := range map[string]func(*model.AIOWork){
		"artist":  func(w *model.AIOWork) { w.Music.ArtistCredit = "Another Duo" },
		"title":   func(w *model.AIOWork) { w.DisplayTitle = "Neon Horizon II" },
		"year":    func(w *model.AIOWork) { w.Years = []int{2020} },
		"type":    func(w *model.AIOWork) { w.Music.PrimaryType = "single" },
		"live":    func(w *model.AIOWork) { w.Music.SecondaryTypes = []string{"live"} },
		"content": func(w *model.AIOWork) { w.Music.TrackCounts = []int{4} },
		"unknown": func(w *model.AIOWork) { w.Music.TrackCounts = nil },
	} {
		if SameAlbum(original, album(change)) {
			t.Error("two albums were merged despite another", name)
		}
	}
}
