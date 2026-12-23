package matching

import (
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func windowsProduct(id int64, key, title string, titles ...string) model.AIOWork {
	return model.AIOWork{ID: id, Type: "software", SoftwareKey: key, DisplayTitle: title, Titles: append([]string{title}, titles...),
		Software: model.SoftwareInformation{Vendor: "Samplesoft", Platforms: []string{"windows"}}}
}

func albumOf(id int64, title string) model.AIOWork {
	return model.AIOWork{ID: id, Type: "music", DisplayTitle: title, Titles: []string{title}, Years: []int{2019},
		Music: model.MusicInformation{ArtistCredit: "Jane Example", Artists: []string{"Jane Example"}, PrimaryType: "album", TrackCounts: []int{12}}}
}

// The words of other media are part of many names. What the source declares
// decides which catalog a name is looked up in.
func TestDeclaredCategoryDecidesHowANameIsRead(t *testing.T) {
	software, lossless, lossy, games, ebooks := []int{4000, 4010}, []int{3000, 3040}, []int{3000, 3010}, []int{4000, 4050}, []int{7000, 7020}
	for _, tc := range []struct {
		title      string
		categories []int
		work       model.AIOWork
		linked     bool
	}{
		// "v2." and "v0." are versions, not MP3 profiles.
		{"Example Editor v2.5.1 (x64)", software, windowsProduct(1, "winget:samplesoft.editor", "Example Editor"), true},
		{"Example Editor v0.9.2 (x64)", software, windowsProduct(1, "winget:samplesoft.editor", "Example Editor"), true},
		{"Example Editor V2 x64", software, windowsProduct(1, "winget:samplesoft.editor", "Example Editor"), true},
		{"Example.Editor.v2.5.1.Win64-GRP", software, windowsProduct(1, "winget:samplesoft.editor", "Example Editor"), true},
		{"Example Editor v2.5.1 (x64)", nil, windowsProduct(1, "winget:samplesoft.editor", "Example Editor"), true},

		// Before the version, a format or a console belongs to the product.
		{"Example PDF Editor v9.1.2 x64", software, windowsProduct(1, "winget:samplesoft.pdf", "Example PDF Editor"), true},
		{"Example PDF Editor x64", software, windowsProduct(1, "winget:samplesoft.pdf", "Example PDF Editor"), true},
		{"Example MP3 Converter v3.1.0 Portable", software, windowsProduct(1, "winget:samplesoft.mp3", "Example MP3 Converter"), true},
		{"4K Example Downloader v4.21 x64", software, windowsProduct(1, "winget:samplesoft.4k", "4K Example Downloader"), true},
		{"Example PS5 Controller Tool v3.1 x64", software, windowsProduct(1, "winget:samplesoft.pad", "Example PS5 Controller Tool"), true},
		{"Example 3DS Modeller 2025.1 x64", []int{4000}, windowsProduct(1, "winget:samplesoft.3ds", "Example 3DS Modeller"), true},
		{"Example.3DS.Modeller.2025.Win64-GRP", []int{4000}, windowsProduct(1, "winget:samplesoft.3ds", "Example 3DS Modeller"), true},
		{"Example.GOG.Launcher.v3.1.x64", software, windowsProduct(1, "winget:samplesoft.gog", "Example GOG Launcher"), true},
		// After it, they describe another kind of file.
		{"Example Editor v3 Manual (2019) epub", software, windowsProduct(1, "winget:samplesoft.editor", "Example Editor"), false},
		{"Example Editor 3.1 PDF", software, windowsProduct(1, "winget:samplesoft.editor", "Example Editor"), false},
		{"Example Editor v3.1 + MP3 Sample Pack", software, windowsProduct(1, "winget:samplesoft.editor", "Example Editor"), false},
		{"Example Editor User Guide PDF", software, windowsProduct(1, "winget:samplesoft.editor", "Example Editor"), false},
		{"Example Editor v3.1 PS5", software, windowsProduct(1, "winget:samplesoft.editor", "Example Editor"), false},
		{"Example PDF Editor v9.1.2 x64", nil, windowsProduct(1, "winget:samplesoft.pdf", "Example PDF Editor"), false},

		// A constant bit rate is not a comic, and a booklet is not a book.
		{"Jane Example - Paper Lanterns (2019) [MP3 CBR 320]", lossy, albumOf(1, "Paper Lanterns"), true},
		{"Jane Example - Paper Lanterns (2019) [CBR 320 kbps]", lossy, albumOf(1, "Paper Lanterns"), true},
		{"Jane Example - Paper Lanterns (2019) [FLAC 24-96 + PDF]", lossless, albumOf(1, "Paper Lanterns"), true},
		{"Jane Example - Paper Lanterns (2019) [FLAC] + PDF Booklet", lossless, albumOf(1, "Paper Lanterns"), true},
		{"Jane Example - Paper Lanterns (2019) (Booklet PDF)", lossy, albumOf(1, "Paper Lanterns"), true},
		{"Jane Example - Paper Lanterns (2019) [MP3 CBR 320]", nil, albumOf(1, "Paper Lanterns"), true},
		{"Jane Example - Paper Lanterns (2019) [320 kbps CBR]", nil, albumOf(1, "Paper Lanterns"), true},

		// A console in an album is a word of its title.
		{"Jane Example - PS2 Memories (2019) [FLAC]", lossless, albumOf(1, "PS2 Memories"), true},
		{"Jane Example - PSP (2019) [FLAC]", lossless, albumOf(1, "PSP"), true},
		{"Jane Example - Wii Dreams (2019) [FLAC]", lossless, albumOf(1, "Wii Dreams"), true},
		{"Example Quest PS5", games, model.AIOWork{ID: 1, Type: "game", DisplayTitle: "Example Quest", Titles: []string{"Example Quest"},
			Game: model.GameInformation{Platforms: []model.GamePlatform{{Name: "PlayStation 5", Slug: "ps5", Abbreviation: "PS5"}}}}, true},

		{"Jane Example - Paper Lanterns 2019 eBook", ebooks, model.AIOWork{ID: 1, Type: "book", DisplayTitle: "Paper Lanterns", Titles: []string{"Paper Lanterns"}, Years: []int{2019},
			Book: model.BookInformation{Authors: []string{"Jane Example"}}}, true},
	} {
		if got := decideCategorized(t, tc.title, tc.categories, tc.work); (got != "") != tc.linked {
			t.Errorf("%s in %v: linked to %q", tc.title, tc.categories, got)
		}
	}
}

func TestDeclaredCategoryKeepsAudiobooksAndComicsAsBooks(t *testing.T) {
	music := []int{3000, 3010}
	for _, tc := range []struct {
		title string
		hints model.BookHints
		kind  string
	}{
		{"Jane Example - Paper Lanterns (2019) m4b", model.BookHints{Categories: music}, "audiobook"},
		{"Jane Example - Paper Lanterns Unabridged (2019) [MP3]", model.BookHints{Categories: music}, "audiobook"},
		{"Jane Example - Paper Lanterns (Livre audio) [MP3]", model.BookHints{Kind: "music"}, "audiobook"},
		{"Jane Example - Paper Lanterns [MP3 128 CBR]", model.BookHints{Kind: "book", Categories: music}, "audiobook"},
		{"Jane Example - Paper Lanterns [MP3]", model.BookHints{Categories: music, CategoryNames: []string{"Livres audio"}}, "audiobook"},
		{"Jane Example - Paper Lanterns [MP3]", model.BookHints{Categories: []int{3000, 3030}}, "audiobook"},
		{"Paper Lanterns 04 (2019) CBR", model.BookHints{}, "ebook"},
		{"Paper Lanterns 04 (2019) CBR", model.BookHints{Categories: []int{7030}}, "ebook"},
		{"Jane Example - Paper Lanterns (2019) [FLAC + PDF]", model.BookHints{Categories: music}, ""},
		{"Jane Example - Paper Lanterns (2019) [FLAC + PDF]", model.BookHints{CategoryNames: []string{"Musique"}}, ""},
		{"Jane Example - Paper Lanterns (2019) [FLAC + PDF]", model.BookHints{Kind: "album"}, ""},
	} {
		if got := ParseBookRelease(model.AIORecord{Title: tc.title, BookHints: tc.hints}); got.Kind != tc.kind {
			t.Errorf("%s with %+v: read as %q", tc.title, tc.hints, got.Kind)
		}
	}
}
