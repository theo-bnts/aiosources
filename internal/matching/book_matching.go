package matching

import (
	"cmp"
	"slices"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

func ParseBookRelease(r model.AIORecord) books.Release {
	return books.ParseRecord(r)
}

func decideBook(r model.AIORecord, p books.Release, find model.CandidateSearch) (model.AIOMatchResult, error) {
	r.Normalized = release.Normalize(p.Title)
	r.IdentificationType = "book"
	result := model.AIOMatchResult{Record: r, Status: "unmatched", Reason: "insufficient bibliographic evidence"}
	if r.BookInformationPending {
		result.Reason = "book information not ready"
		return result, nil
	}
	if len([]rune(r.Normalized)) < 2 && p.ISBN == "" && p.OpenLibrary == "" {
		return result, nil
	}
	if p.InvalidReference {
		result.Reason = "invalid Open Library identifier"
		return result, nil
	}
	if p.InvalidISBN {
		result.Reason = "conflicting or invalid ISBN evidence"
		return result, nil
	}
	if p.Collection {
		result.Reason = "book collection requires review"
		return result, nil
	}
	filter := model.AIOCandidateFilter{Type: "book", Title: r.Normalized, ISBN: p.ISBN, OpenLibrary: p.OpenLibrary, BookReadings: p.Readings(), ExactOnly: true}
	if p.Year > 0 {
		filter.Year = &p.Year
	}
	works, overflow, err := find(filter)
	if err != nil {
		return result, err
	}
	eligible := []bookCandidate{}
	for _, w := range works {
		if c, ok := newBookCandidate(p, w, filter.BookReadings); ok {
			eligible = append(eligible, c)
		}
	}
	if len(eligible) == 0 && !overflow {
		return result, nil
	}
	slices.SortFunc(eligible, bookCandidate.compare)
	if overflow || slices.ContainsFunc(eligible[1:], func(c bookCandidate) bool {
		return !eligible[0].outranks(c) && !books.SameBook(eligible[0].work, c.work)
	}) {
		result.Status, result.Reason = "ambiguous", "multiple or incomplete book candidates"
		return result, nil
	}
	result.Status, result.Reason, result.Work = "matched", "book title corroborated by bibliographic evidence", &eligible[0].work
	if p.ISBN != "" {
		result.Reason = "verified ISBN"
	} else if p.OpenLibrary != "" {
		result.Reason = "verified Open Library identifier"
	}
	return result, nil
}

type bookCandidate struct {
	work model.AIOWork
	// credited, length and original describe the best reading of the release
	// name: with its author, the most complete title, the title of the work
	// rather than of an edition.
	credited, original bool
	length             int
}

func newBookCandidate(p books.Release, w model.AIOWork, readings []model.BookReading) (bookCandidate, bool) {
	c := bookCandidate{work: w}
	if w.Type != "book" {
		return c, false
	}
	authors := slices.Concat(w.Book.Authors, w.Book.AuthorAliases)
	if p.ISBN != "" || p.OpenLibrary != "" {
		return c, !p.HasSourceAuthor() || books.IsCreditedTo(authors, p.Author)
	}
	if !p.CanBeVolume(w.DisplayTitle) {
		return c, false
	}
	found := false
	for _, reading := range readings {
		next := bookCandidate{work: w, credited: len(reading.Authors) > 0, original: books.SameTitle(w.DisplayTitle, reading.Title), length: len([]rune(reading.Title))}
		if found && next.compare(c) >= 0 || !books.IsCreditedTo(authors, reading.Authors...) {
			continue
		}
		if next.original || slices.ContainsFunc(w.Titles, func(title string) bool { return books.SameTitle(title, reading.Title) }) {
			c, found = next, true
		}
	}
	return c, found
}

// compare sorts the best candidate first.
func (c bookCandidate) compare(other bookCandidate) int {
	return cmp.Or(
		trueFirst(c.credited, other.credited),
		cmp.Compare(other.length, c.length),
		trueFirst(c.original, other.original),
		trueFirst(c.work.Book.YearVerified, other.work.Book.YearVerified),
		trueFirst(c.work.Book.Cover > 0, other.work.Book.Cover > 0),
		cmp.Compare(c.work.ID, other.work.ID),
	)
}

func (c bookCandidate) outranks(other bookCandidate) bool {
	return c.credited != other.credited || c.length != other.length || c.original != other.original || c.work.Book.YearVerified != other.work.Book.YearVerified
}

func BookSuggestion(r model.AIORecord) (string, *int, bool) {
	p := ParseBookRelease(r)
	if p.Kind == "" {
		return "", nil, false
	}
	var year *int
	if p.Year > 0 {
		year = &p.Year
	}
	return p.Title, year, true
}
