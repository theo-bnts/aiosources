package books

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestISBNValidation(t *testing.T) {
	for _, raw := range []string{"9780000000422", "978-0-000-00042-2", "0000000426"} {
		if got := ISBN(raw); got != "9780000000422" {
			t.Fatalf("ISBN normalization: %q => %q", raw, got)
		}
	}
	for _, raw := range []string{"9780000000423", "1234567890123", "0000000427", "000000042X", "https://example.invalid/9780000000422", "0000000000000"} {
		if ISBN(raw) != "" {
			t.Errorf("invalid ISBN accepted: %q", raw)
		}
	}
}

func TestISBNBeforeTheFileFormatIsNotMistakenForABookCollection(t *testing.T) {
	for _, title := range []string{"Opaque ISBN 9781000000412 EPUB", "Opaque 978-1-00000-041-2 EPUB", "Opaque 1000000419 EPUB"} {
		release := Parse(title, Hints{})
		if release.ISBN != "9781000000412" || release.Collection {
			t.Fatal("one checksum-verified book was treated as a collection", title, release)
		}
	}
	if release := Parse("2 Books ISBN 9781000000412 EPUB", Hints{}); !release.Collection {
		t.Fatal("an explicit collection lost its review requirement", release)
	}
}

func TestBookReleaseEvidence(t *testing.T) {
	for _, tc := range []struct {
		raw                 string
		hints               Hints
		kind, title, author string
	}{
		{"Morgan Vale - The Amber Orchard.epub", Hints{}, "ebook", "The Amber Orchard", "Morgan Vale"},
		{"Morgan.Vale.-.The.Amber.Orchard.2024.EPUB", Hints{}, "ebook", "The Amber Orchard", "Morgan Vale"},
		{"Morgan.Vale.-.The.Amber.Orchard.2024.FRENCH.EPUB", Hints{}, "ebook", "The Amber Orchard", "Morgan Vale"},
		{"The Amber Orchard - Morgan Vale EPUB", Hints{Author: "Morgan Vale"}, "ebook", "The Amber Orchard", "Morgan Vale"},
		{"The Amber Orchard - Morgan Vale [Audiobook] [MP3]", Hints{}, "audiobook", "Morgan Vale", "The Amber Orchard"},
		{"Morgan Vale - The Amber Orchard [mp3.128]", Hints{Categories: []int{7020}}, "audiobook", "The Amber Orchard", "Morgan Vale"},
		{"Morgan Vale - The Amber Orchard [MP3 128 CBR]", Hints{Kind: "book"}, "audiobook", "The Amber Orchard", "Morgan Vale"},
		{"Morgan Vale - The Amber Orchard EPUB", Hints{Kind: "book"}, "ebook", "The Amber Orchard", "Morgan Vale"},
		{"Morgan Vale - The Amber Orchard EPUB", Hints{Categories: []int{3030}}, "ebook", "The Amber Orchard", "Morgan Vale"},
		{"Morgan Vale - The Amber Orchard", Hints{Kind: "book", Format: "mp3"}, "audiobook", "The Amber Orchard", "Morgan Vale"},
		{"Morgan.Vale.The.Amber.Orchard.2024.retail.eBOOK", Hints{}, "ebook", "Morgan Vale The Amber Orchard", ""},
		{"Morgan.Vale.The.Amber.Orchard.2024.FRENCH.Epub-noTag.epub", Hints{}, "ebook", "Morgan Vale The Amber Orchard", ""},
		{"Morgan Vale - 1963 EPUB", Hints{}, "ebook", "1963", "Morgan Vale"},
		{"The Amber Orchard", Hints{Categories: []int{7020}, Author: "Morgan Vale"}, "ebook", "The Amber Orchard", "Morgan Vale"},
		{"Morgan Vale - The Amber Orchard.m4b", Hints{}, "audiobook", "The Amber Orchard", "Morgan Vale"},
		{"Morgan Vale - The Amber Orchard (2015) 320p.epub", Hints{Categories: []int{7020}}, "ebook", "The Amber Orchard", "Morgan Vale"},
		{"Example Movie (2015) 480p epub", Hints{}, "", "", ""},
		{"Example.Movie.2024.1080p.WEB.H264.mkv", Hints{}, "", "", ""},
		{"Example.Series.S01E02.1080p.WEB.mkv", Hints{Categories: []int{7000}}, "", "", ""},
		{"Example Album 2024 MP3", Hints{}, "", "", ""},
		{"Example Movie", Hints{}, "", "", ""},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			p := Parse(tc.raw, tc.hints)
			if p.Kind != tc.kind || p.Title != tc.title || p.Author != tc.author {
				t.Fatalf("unexpected parse: %+v", p)
			}
		})
	}
}

func TestBookCollectionAndNumbers(t *testing.T) {
	if p := Parse("Morgan Vale - Amber Tales Tomes 1-4 EPUB", Hints{}); !p.Collection {
		t.Fatal("collection was treated as one book")
	}
	if p := Parse("Morgan Vale - The Amber Orchard Volume 2 EPUB", Hints{}); p.Title != "The Amber Orchard Volume 2" {
		t.Fatalf("volume evidence lost: %+v", p)
	}
	if p := Parse("Amber Tales - T12 & T13 - CBR", Hints{}); !p.Collection {
		t.Fatal("joined volume numbers were treated as one book", p)
	}
}

func BenchmarkBookRelease(b *testing.B) {
	for b.Loop() {
		Parse("Morgan.Vale.-.The.Amber.Orchard.2024.FRENCH.EPUB", Hints{})
	}
}

func TestBookTitleWordsAndSoftwareAreNotDiscarded(t *testing.T) {
	for _, raw := range []string{"Morgan Vale - Complete Guide to English EPUB", "Morgan Vale - Learning French EPUB", "Morgan Vale - Understanding PDF EPUB", "Morgan Vale - Annual Review 2024 FR EPUB"} {
		p := Parse(raw, Hints{})
		if p.Kind != "ebook" || p.Collection || p.Title == "" {
			t.Fatalf("book title lost: %+v", p)
		}
	}
	if p := Parse("Morgan Vale - Understanding PDF EPUB", Hints{}); p.Title != "Understanding PDF" {
		t.Fatal("a format word inside the title was removed", p)
	}
	if p := Parse("Morgan Vale - Understanding MP3 101 EPUB", Hints{}); p.Kind != "ebook" {
		t.Fatal("an audio format word inside a book title changed its media type", p)
	}
	for _, raw := range []string{"Example PDF Editor 2024 Windows x64", "Example.Movie.2024.1080p.WEB.mkv", "Example.Game.v1.2.34567890"} {
		if p := Parse(raw, Hints{}); p.Kind != "" {
			t.Fatalf("non-book classified as a book: %+v", p)
		}
	}
	if p := Parse("Example Software v1.234.567.890 PDF", Hints{}); p.ISBN != "" {
		t.Fatal("version number became an ISBN")
	}
}

func TestBookLanguageNamesRequireASeparateReleaseAnnotation(t *testing.T) {
	for _, title := range []string{"Learning French", "Complete Guide to English", "French", "The English"} {
		p := Parse("Morgan Vale - "+title+" EPUB", Hints{})
		if p.Title != title || !reads(p, title, "Morgan Vale") {
			t.Fatal("a language word inside a real title was removed", p)
		}
	}
	p := Parse("Morgan Vale - The Amber Orchard 2024 FRENCH EPUB", Hints{})
	if p.Title != "The Amber Orchard" || p.Year != 2024 || !reads(p, "The Amber Orchard 2024 FRENCH", "Morgan Vale") || !reads(p, "The Amber Orchard", "Morgan Vale") {
		t.Fatal("technical annotation lost its year or original-title evidence", p)
	}
}

func TestBookParsingDoesNotMutateSharedEvidence(t *testing.T) {
	backing := []string{"9780000000422", "unchanged"}
	Parse("The Amber Orchard EPUB", Hints{ISBNs: backing[:1], ISBN: "9780000000422"})
	if backing[1] != "unchanged" {
		t.Fatal("parser mutated the source evidence backing array")
	}
}

func TestBookTechnicalAnnotationsKeepCountsAndYearsSeparate(t *testing.T) {
	for _, raw := range []string{"Morgan.Vale.The.Orchard.2024.EPUB", "Morgan Vale - The Orchard 2024.epub", "Morgan Vale - The Orchard 2024 eBook", "Morgan Vale - The Orchard 2024 e-book"} {
		p := Parse(raw, Hints{})
		if p.Collection || p.Year != 2024 || !reads(p, "The Orchard", "Morgan Vale") {
			t.Error(raw, p)
		}
	}
	for _, raw := range []string{"Pack 2024 EPUB", "2024 EPUBs", "3 EPUB", "The Orchard Tomes 1-3 2024.epub"} {
		if !Parse(raw, Hints{Kind: "ebook"}).Collection {
			t.Error("count or pack lost", raw)
		}
	}
	for _, raw := range []string{"[Livre Audio] Morgan Vale - The Orchard [MP3.64.kbps]", "Morgan Vale - The Orchard [mp3-128 Kb/s]"} {
		p := Parse(raw, Hints{Categories: []int{3030}})
		if p.Title != "The Orchard" || p.Author != "Morgan Vale" || p.Kind != "audiobook" {
			t.Error(raw, p)
		}
	}
}

func reads(p Release, title string, authors ...string) bool {
	return slices.ContainsFunc(p.Readings(), func(reading model.BookReading) bool {
		return reading.Title == title && slices.Equal(reading.Authors, authors)
	})
}

func TestBookReadingsCoverTheOrderOfNamesSeriesAndVolumes(t *testing.T) {
	for _, tc := range []struct{ raw, title, author string }{
		{"Morgan Vale - The Amber Orchard.epub", "The Amber Orchard", "Morgan Vale"},
		{"The Amber Orchard - Morgan Vale.epub", "The Amber Orchard", "Morgan Vale"},
		{"The.Amber.Orchard.Morgan.Vale.2024.FRENCH.EPUB", "The Amber Orchard", "Morgan Vale"},
		{"Morgan.Vale.The.Amber.Orchard.2024.FRENCH.EPUB", "The Amber Orchard", "Morgan Vale"},
		{"Morgan Vale - 2019 The Amber Orchard.epub", "2019 The Amber Orchard", "Morgan Vale"},
		{"Morgan Vale - 1963.epub", "1963", "Morgan Vale"},
		{"Morgan Vale - Amber Tales T02 - The Glass Garden.epub", "The Glass Garden", "Morgan Vale"},
		{"Morgan Vale - Amber Tales - Tome 2 - The Glass Garden.epub", "The Glass Garden", "Morgan Vale"},
		{"Amber Tales 2 - The Glass Garden - Morgan Vale.epub", "The Glass Garden", "Morgan Vale"},
		{"Morgan Vale Amber Tales T2 The Glass Garden.epub", "The Glass Garden", "Morgan Vale"},
		{"The Glass Garden (Amber Tales) - Morgan Vale.epub", "The Glass Garden", "Morgan Vale"},
	} {
		if p := Parse(tc.raw, Hints{}); p.Collection || !reads(p, tc.title, tc.author) {
			t.Errorf("%s: %q by %q is missing from %+v", tc.raw, tc.title, tc.author, p.Readings())
		}
	}
}

func TestBookReadingsWithoutAnAuthorNeedACompleteTitle(t *testing.T) {
	titleOnly := func(p Release) bool {
		return slices.ContainsFunc(p.Readings(), func(reading model.BookReading) bool { return len(reading.Authors) == 0 })
	}
	if p := Parse("The Amber Orchard.epub", Hints{}); !reads(p, "The Amber Orchard") {
		t.Error("a complete title was not looked up", p.Readings())
	}
	for _, raw := range []string{"Orchard.epub", "Orchard 2024 FRENCH.epub", "An Oak.epub"} {
		if p := Parse(raw, Hints{}); titleOnly(p) {
			t.Error("a title too common to identify a book was looked up alone", raw, p.Readings())
		}
	}
	if p := Parse("The Glass Garden (Amber Tales).epub", Hints{}); reads(p, "Amber Tales") {
		t.Error("a series was read as the title", p.Readings())
	}
}

func TestBookAuthorDeclaredByTheSourceIsTheOnlyAuthor(t *testing.T) {
	p := Parse("The Amber Orchard - Morgan Vale EPUB", Hints{Author: "Vale, Morgan"})
	if !p.HasSourceAuthor() || !reads(p, "The Amber Orchard", "Vale, Morgan") {
		t.Fatal("the author of the source was lost", p.Readings())
	}
	for _, reading := range p.Readings() {
		if !slices.Equal(reading.Authors, []string{"Vale, Morgan"}) {
			t.Fatal("a guess replaced the author of the source", reading)
		}
	}
	if p = ParseRecord(model.AIORecord{Title: "Opaque release", BookHints: model.BookHints{Title: "The Glass Garden", Author: "Morgan Vale"}}); !reads(p, "The Glass Garden", "Morgan Vale") {
		t.Fatal("structured title and author were not used", p.Readings())
	}
}

func TestBookCreditsCompareCompleteNames(t *testing.T) {
	authors := []string{"Morgan Vale", "Robin Ashe"}
	for _, name := range []string{"Morgan Vale", "Vale Morgan", "Vale, Morgan", "MORGAN VALE", "Morgan Vale & Robin Ashe", "Morgan Vale Robin Ashe", "Robin Ashe et Morgan Vale", "par Morgan Vale"} {
		if !IsCreditedTo(authors, name) {
			t.Error("credited author rejected", name)
		}
	}
	for _, name := range []string{"Morgan", "Vale", "Morgan Valentine", "Morgan Vale Stories", "Someone Else"} {
		if IsCreditedTo(authors, name) {
			t.Error("another name accepted", name)
		}
	}
	if IsCreditedTo([]string{"A"}, "A") {
		t.Error("an initial identified an author")
	}
	if IsCreditedTo(authors, "Morgan Vale", "Someone Else") {
		t.Error("one of two names was ignored")
	}
}

func TestBookTitlesCompareTheirVolume(t *testing.T) {
	for _, pair := range [][2]string{{"Amber Tales T02", "Amber Tales, Tome 2"}, {"Amber Tales Vol. 2", "Amber Tales #2"}, {"Amber Tales Livre 2", "Amber Tales, Volume 2"}} {
		if !SameTitle(pair[0], pair[1]) {
			t.Error("two spellings of one volume differ", pair)
		}
	}
	for _, pair := range [][2]string{{"Amber Tales T02", "Amber Tales T03"}, {"Amber Tales T02", "Amber Tales"}, {"Amber Tales T02", "Glass Tales T02"}, {"Room 12", "Room 13"}} {
		if SameTitle(pair[0], pair[1]) {
			t.Error("two books have the same title", pair)
		}
	}
	if spellings := TitleSpellings("Amber Tales T02"); !slices.Contains(spellings, "amber tales tome 2") || !slices.Contains(spellings, "amber tales 2") {
		t.Error("volume spellings are missing", spellings)
	}
	p := Parse("Morgan Vale - Amber Tales T02.epub", Hints{})
	if !p.CanBeVolume("Amber Tales, Tome 2") || !p.CanBeVolume("Amber Tales") || p.CanBeVolume("Amber Tales, Tome 3") {
		t.Error("the volume of the release was ignored")
	}
}

func TestBookVolumeIsNotACollection(t *testing.T) {
	for _, raw := range []string{"Morgan Vale - Amber Tales Tome 3 - 2017.epub", "Morgan Vale - Block 46.epub", "Morgan Vale - Amber Tales T03 - CBZ",
		"Amber Tales T03 - 13 Nights (2015).epub", "Amber Tales, Book 2 - 100 Nights.epub", "Samplepress.Example.Guide.Mar.2019.eBook"} {
		if p := Parse(raw, Hints{}); p.Kind == "" || p.Collection {
			t.Error("one volume was treated as a collection", raw, p)
		}
	}
	for _, raw := range []string{"Amber Tales T01 à T15 CBR", "Morgan Vale - 12 tomes EPUB", "Amber Tales - T01 T02 T03 - CBZ",
		"Amber Tales T03-13 epub", "Amber Tales T03 - T13 epub", "Amber Tales Tomes 1 - 3 epub", "Amber Tales Tome 1-3 epub", "Morgan Vale - Amber Tales 24 ebooks"} {
		if p := Parse(raw, Hints{}); !p.Collection {
			t.Error("several volumes were treated as one book", raw, p)
		}
	}
}

// Anyone who names a release decides how many parts it has.
func TestBookReadingsOfALongNameStayBounded(t *testing.T) {
	volumes := strings.Builder{}
	for i := range 250 {
		fmt.Fprintf(&volumes, " T%03d", i+1)
	}
	for _, raw := range []string{"Morgan Vale - Amber Tales" + volumes.String() + " CBZ", strings.Repeat("1 - ", 400) + "a.epub"} {
		if n := len(Parse(raw, Hints{}).Readings()); n > 100 {
			t.Errorf("%d readings of %d characters", n, len(raw))
		}
	}
	p := Parse("Amber Tales"+volumes.String()+" CBZ", Hints{Author: "Morgan Vale"})
	if readings := p.Readings(); len(readings) == 0 || !slices.Equal(readings[0].Authors, []string{"Morgan Vale"}) {
		t.Errorf("the complete name was not read: %+v", readings)
	}
}
