package books

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
)

const (
	bookLanguages = `(?:true)?french|fran[cç]ais|english|german|spanish|italian|portuguese|dutch|russian|japanese|chinese|korean|arabic|polish|swedish|danish|norwegian|finnish`
	bookTags      = `fr|en|eng|fre|fra|multi|vf|vff|vfq|retail|ocr|scan|hybrid|digital|web|hd|ebook|\d{2,3} ?kbps|\d{2,4} ?p(?:ages?)?`
	bookYear      = `(?:18|19|20|21)\d{2}`
)

var (
	bookSplitRE = regexp.MustCompile(`\s+[-–—|•]+\s*|\s*[-–—|•]+\s+|\s*\)+\s*`)
	// "Tome 4", "T04", "04"
	bookVolumeRE = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(?:(?:tomes?|t|vol(?:ume)?|livre|book|n°|#)[ .]*0*(\d{1,3})|0(\d))(?:[^\p{L}\p{N}]|$)`)
	// "Author - 4 Title"
	bookIndexRE = regexp.MustCompile(`^\d{1,2}[ .]+\p{L}`)
	// Words after a title that describe the file. They can also belong to the
	// title ("Learning French"), so the complete title is looked up first.
	bookLabelRE = regexp.MustCompile(`(?i)(?:^|[ ,;]+)(?:` + bookYear + `|` + bookTags + `|epub|pdf|mp3|` + bookLanguages + `)$`)
	bookTagsRE  = regexp.MustCompile(`(?i)^(?:(?:` + bookTags + `)[ ,;]*)+$`)
	// A language name is only certain to be a label after a year.
	bookTailRE     = regexp.MustCompile(`(?i)(?:[ ,;]+` + bookYear + `(?:[ ,;]+(?:` + bookTags + `|` + bookLanguages + `))*|(?:[ ,;]+(?:` + bookTags + `))+)$`)
	bookLeadYearRE = regexp.MustCompile(`^` + bookYear + `[ ,;]+`)
	bookCreditRE   = regexp.MustCompile(`(?i)\s*[&,;/+]\s*|\s+(?:et|and|avec|with)\s+`)
	bookByRE       = regexp.MustCompile(`(?i)^(?:alias|aka|par|by)\s+`)
)

// bookPart is a piece of a release name. A volume tells the series before it
// from the title of one book after it.
type bookPart struct {
	text         string
	volume, note bool
}

// splitName also reports whether nothing separates the author from the title.
func splitName(name string) (parts []bookPart, joined bool) {
	add := func(text string, volume, note bool) {
		if text = trimName(text); text != "" {
			parts = append(parts, bookPart{text, volume, note})
		}
	}
	pieces := []string{}
	for _, text := range bookSplitRE.Split(strings.ReplaceAll(name, "(", " - ("), -1) {
		if trimName(text) != "" {
			pieces = append(pieces, text)
		}
	}
	// "Author - Title - 2019 - FR", but "Author - 1963" and "Author - French"
	for i := len(pieces) - 1; i >= 0 && len(pieces) > 1; i-- {
		if text := trimName(pieces[i]); withoutLabels(text) == "" && (len(pieces) > 2 || bookTagsRE.MatchString(text)) {
			pieces = slices.Delete(pieces, i, i+1)
		}
	}
	for _, text := range pieces {
		note := strings.HasPrefix(text, "(")
		text = trimName(text)
		if at := bookIndexRE.FindStringIndex(text); at != nil && len(parts) > 0 {
			number, _, _ := strings.Cut(text, " ")
			add(number, true, note)
			text = text[len(number):]
		}
		for {
			at := bookVolumeRE.FindStringIndex(text)
			if at == nil {
				break
			}
			add(text[:at[0]], false, note)
			add(text[at[0]:at[1]], true, note)
			text = text[at[1]:]
		}
		add(text, false, note)
	}
	return parts, len(pieces) == 1
}

// readName finds the most likely title and author.
func (r *Release) readName(name string) {
	r.parts, r.joined = splitName(name)
	if r.Author != "" {
		// The source names the author, so the other parts are the title.
		if titles := slices.DeleteFunc(slices.Clone(r.parts), func(part bookPart) bool { return IsCreditedTo([]string{r.Author}, part.text) }); len(titles) > 0 {
			r.parts = titles
		}
		r.Title = likelyTitle(r.parts)
	} else if len(r.parts) > 1 {
		r.Author, r.Title = r.parts[0].text, likelyTitle(r.parts[1:])
	} else {
		r.Title = likelyTitle(r.parts)
	}
}

func endsWithNumber(name string) bool {
	last := name[len(name)-1]
	return '0' <= last && last <= '9'
}

func joinParts(parts []bookPart) string { return strings.Join(partTexts(parts), " ") }

func partTexts(parts []bookPart) []string {
	texts := make([]string, len(parts))
	for i, part := range parts {
		texts[i] = part.text
	}
	return texts
}

func partAuthors(parts ...bookPart) []string {
	authors := partTexts(parts)
	for i, author := range authors {
		authors[i] = withoutLabels(author)
	}
	return authors
}

// Readings lists every title that the release name can hold. Only the catalog
// knows which words are an author, a series or a title.
func (r Release) Readings() []model.BookReading {
	return append(slices.Clone(r.labelled), r.nameReadings()...)
}

func (r Release) nameReadings() readingList {
	readings := r.separatedReadings()
	last := len(r.parts)
	if r.sourceAuthor {
		if last == 1 {
			readings.split(r.parts[0].text, func(author string) bool { return IsCreditedTo([]string{r.Author}, author) })
		}
		return readings
	}
	anyone := func(string) bool { return true }
	if r.joined {
		readings.split(joinParts(r.parts), anyone)
	}
	if last > 1 && r.parts[last-2].volume {
		readings.split(r.parts[last-1].text, anyone)
	}
	// One word cannot identify a book without its author.
	name := joinParts(r.parts)
	if title := withoutLabels(name); strings.Contains(title, " ") && len([]rune(title)) >= 10 {
		readings.add(name)
	}
	return readings
}

// A longer name lists many volumes. Its splits multiply without naming a book.
const maxSeparatedParts = 12

// separatedReadings trusts the separators of the name.
func (r Release) separatedReadings() readingList {
	readings := readingList{}
	last := len(r.parts)
	if last > maxSeparatedParts {
		if r.sourceAuthor {
			readings.add(joinParts(r.parts), r.Author)
		}
		return readings
	}
	if r.sourceAuthor {
		for from := range r.parts {
			readings.add(joinParts(r.parts[from:]), r.Author)
		}
		return readings
	}
	for from, first := range r.parts {
		if from > 0 && first.note && !r.parts[from-1].note {
			// "Title (Series)"
			continue
		}
		// "Series 2 - Title". Without a number, the title can be on either side.
		numbered := from > 0 && (r.parts[from-1].volume || endsWithNumber(r.parts[from-1].text))
		// Text after a title is another title, unless it names the authors.
		for to := from + 1; to < last && (from == 0 || numbered); to++ {
			text, after := joinParts(r.parts[from:to]), r.parts[to:]
			readings.add(text, partAuthors(after...)...)
			if after[0].note && len(after) > 1 {
				// "Title (Series) - Author"
				readings.add(text, partAuthors(after[1:]...)...)
			}
		}
		title := joinParts(r.parts[from:])
		for i, part := range r.parts[:from] {
			if i < from-1 && !numbered {
				continue
			}
			if !part.volume {
				readings.add(title, partAuthors(part)...)
			}
			if i > 0 {
				readings.add(title, partAuthors(r.parts[:i+1]...)...)
			}
		}
		if from > 1 && r.parts[from-1].volume {
			// "Author Series T2 Title"
			words := strings.Fields(r.parts[from-2].text)
			for n := 1; n < min(len(words), 5); n++ {
				readings.add(title, strings.Join(words[:n], " "))
				readings.add(title, strings.Join(words[len(words)-n:], " "))
			}
		}
	}
	return readings
}

type readingList []model.BookReading

// add records a title with and without the labels and years that end it.
func (l *readingList) add(title string, authors ...string) {
	if slices.Contains(authors, "") {
		return
	}
	for title = trimName(title); len([]rune(title)) > 1; {
		if !slices.ContainsFunc(*l, func(known model.BookReading) bool {
			return known.Title == title && slices.Equal(known.Authors, authors)
		}) {
			*l = append(*l, model.BookReading{Title: title, Authors: authors})
		}
		shorter := shortenName(title)
		if shorter == title {
			return
		}
		title = shorter
	}
}

// split records "Title Author" and "Author Title" at every word.
func (l *readingList) split(name string, isAuthor func(string) bool) {
	// "Title-First Last"
	words := strings.Fields(strings.ReplaceAll(name, "-", " "))
	for i := 1; i < len(words) && len(words) <= 30; i++ {
		left, right := strings.Join(words[:i], " "), strings.Join(words[i:], " ")
		if author := withoutLabels(right); isAuthor(author) {
			l.add(left, author)
		}
		if author := withoutLabels(left); isAuthor(author) {
			l.add(right, author)
			l.add(bookLeadYearRE.ReplaceAllString(right, ""), author)
		}
	}
}

func likelyTitle(parts []bookPart) string {
	name := joinParts(parts)
	return trimName(bookTailRE.ReplaceAllString(name, ""))
}

// shortenName removes the last label of a name.
func shortenName(name string) string {
	if at := bookLabelRE.FindStringIndex(name); at != nil {
		return trimName(name[:at[0]])
	}
	return name
}

func withoutLabels(name string) string {
	for shorter := shortenName(name); shorter != name; shorter = shortenName(name) {
		name = shorter
	}
	return name
}

func trimName(s string) string {
	return strings.Trim(strings.Join(strings.Fields(s), " "), " -–—_.|/,;:[]()")
}

func authorSignature(name string) string {
	words := strings.Fields(Normalize(name))
	slices.Sort(words)
	return strings.Join(words, " ")
}

// IsCreditedTo reports whether every name is an author of a book, in any order
// of first and last names.
func IsCreditedTo(authors []string, names ...string) bool {
	return !slices.ContainsFunc(names, func(name string) bool {
		name = bookByRE.ReplaceAllString(name, "")
		for _, piece := range append([]string{name}, bookCreditRE.Split(name, -1)...) {
			signature := authorSignature(piece)
			if len([]rune(signature)) > 2 && slices.ContainsFunc(authors, func(author string) bool { return authorSignature(author) == signature }) {
				return false
			}
		}
		// "First Author Second Author"
		rest := " " + Normalize(name) + " "
		for _, author := range authors {
			if normalized := Normalize(author); len([]rune(normalized)) > 2 {
				rest = strings.Replace(rest, " "+normalized+" ", " ", 1)
			}
		}
		return strings.TrimSpace(rest) != ""
	})
}

// TitleSpellings lists the normalized titles to look up exactly for one title.
// Catalogs write a volume number in many ways.
func TitleSpellings(title string) []string {
	spellings := model.TitleSpellings(title)
	at := bookVolumeRE.FindStringIndex(title)
	if at == nil || at[1] != len(title) {
		return spellings
	}
	for _, label := range []string{"%d", "tome %d", "t%d", "t%02d", "t %d", "vol %d", "volume %d", "book %d"} {
		if spelling := strings.TrimSpace(Normalize(title[:at[0]]) + " " + fmt.Sprintf(label, volumeNumber(title))); !slices.Contains(spellings, spelling) {
			spellings = append(spellings, spelling)
		}
	}
	return spellings
}

// volumeNumber returns the volume that a title names, or 0.
func volumeNumber(title string) int {
	match := bookVolumeRE.FindStringSubmatch(title)
	if match == nil {
		return 0
	}
	number, _ := strconv.Atoi(match[1] + match[2])
	return number
}

// CanBeVolume reports whether a release can hold a work: a work that names its
// volume needs a release that names the same one.
func (r Release) CanBeVolume(title string) bool {
	number := volumeNumber(title)
	return number == 0 || slices.ContainsFunc(r.parts, func(part bookPart) bool { return volumeNumber(part.text) == number })
}

// SameTitle reports whether two titles name the same volume of the same book.
func SameTitle(a, b string) bool {
	if model.SameTitle(a, b) {
		return true
	}
	number := volumeNumber(a)
	return number > 0 && number == volumeNumber(b) && model.SameTitle(bookVolumeRE.ReplaceAllString(a, " $1$2 "), bookVolumeRE.ReplaceAllString(b, " $1$2 "))
}

// SameBook reports whether two works are one book. Open Library often holds a
// book, and even its author, once per translation or import.
func SameBook(a, b model.AIOWork) bool {
	return SameTitle(a.DisplayTitle, b.DisplayTitle) && slices.ContainsFunc(a.Book.Authors, func(author string) bool { return IsCreditedTo(b.Book.Authors, author) })
}
