package matching

import (
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestBookDecisionsRequireConsistentBibliographicEvidence(t *testing.T) {
	base := model.AIOWork{ID: 1, Type: "book", OpenLibrary: "OL100W", DisplayTitle: "The Amber Orchard", Titles: []string{"The Amber Orchard"}, Book: model.BookInformation{Authors: []string{"Morgan Vale"}}}
	for _, tc := range []struct {
		name   string
		work   model.AIOWork
		status string
	}{
		{"Morgan Vale - The Amber Orchard EPUB", base, "matched"},
		{"The Amber Orchard - Morgan Vale EPUB", base, "matched"},
		{"Morgan.Vale.The.Amber.Orchard.FR.EPUB", base, "matched"},
		{"Other Author - The Amber Orchard EPUB", base, "unmatched"},
		{"Morgan Vale - The Amber Orchard English EPUB", base, "matched"},
		{"Morgan Vale - The Amber Orchard Volume 2 EPUB", base, "unmatched"},
		{"Morgan Vale - The Amber Orchard 2024 EPUB", base, "matched"},
		{"Morgan Vale - The Amber Orchad EPUB", base, "unmatched"},
		{"The Amber Orchard EPUB", base, "matched"},
		{"The Amber Orchard Someone Else EPUB", base, "unmatched"},
		{"Morgan EPUB", model.AIOWork{ID: 4, Type: "book", DisplayTitle: "Morgan", Titles: []string{"Morgan"}, Book: base.Book}, "unmatched"},
		{"Morgan Vale - Amber Tales T02 - The Amber Orchard EPUB", base, "matched"},
		{"Morgan Vale - Amber Tales T02 EPUB", model.AIOWork{ID: 5, Type: "book", DisplayTitle: "Amber Tales, Tome 2", Titles: []string{"Amber Tales, Tome 2"}, Book: base.Book}, "matched"},
		{"Morgan Vale - Amber Tales T02 EPUB", model.AIOWork{ID: 6, Type: "book", DisplayTitle: "Amber Tales, Tome 3", Titles: []string{"Amber Tales, Tome 3", "Amber Tales"}, Book: base.Book}, "unmatched"},
		{"Morgan Vale - The Amber Orchard Tomes 1-4 EPUB", base, "unmatched"},
		{"Morgan Vale - Learning French EPUB", model.AIOWork{ID: 2, Type: "book", Titles: []string{"Learning French"}, Book: base.Book}, "matched"},
		{"Morgan Vale - Annual Review 2024 FR EPUB", model.AIOWork{ID: 3, Type: "book", Titles: []string{"Annual Review 2024"}, Book: base.Book}, "matched"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := model.AIORecord{Title: tc.name}
			p := ParseBookRelease(record)
			result, err := decideBook(record, p, func(model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
				return []model.AIOWork{tc.work}, false, nil
			})
			if err != nil || result.Status != tc.status {
				t.Fatalf("unexpected book decision: %+v %v", result, err)
			}
		})
	}
	record := model.AIORecord{Title: "Morgan Vale - The Amber Orchard EPUB"}
	p := ParseBookRelease(record)
	record.BookInformationPending = true
	result, err := decideBook(record, p, func(model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
		t.Fatal("partial initial catalog used")
		return nil, false, nil
	})
	if err != nil || result.Status == "matched" {
		t.Fatal("partial book catalog published a match")
	}
}

func TestBookHomonymsAreOnlyToldApartByEvidence(t *testing.T) {
	book := func(id int64, title string, info model.BookInformation, titles ...string) model.AIOWork {
		return model.AIOWork{ID: id, Type: "book", DisplayTitle: title, Titles: append([]string{title}, titles...), Book: info}
	}
	morgan, robin := []string{"Morgan Vale"}, []string{"Robin Ashe"}
	for _, tc := range []struct {
		name, title string
		works       []model.AIOWork
		status      string
		id          int64
	}{
		{"one author", "Morgan Vale - The Amber Orchard EPUB", []model.AIOWork{book(1, "The Amber Orchard", model.BookInformation{Authors: robin}), book(2, "The Amber Orchard", model.BookInformation{Authors: morgan})}, "matched", 2},
		{"no author", "The Amber Orchard EPUB", []model.AIOWork{book(1, "The Amber Orchard", model.BookInformation{Authors: robin}), book(2, "The Amber Orchard", model.BookInformation{Authors: morgan})}, "ambiguous", 0},
		{"catalog duplicate", "Morgan Vale - The Amber Orchard EPUB", []model.AIOWork{book(1, "The Amber Orchard", model.BookInformation{Authors: morgan}), book(2, "The amber orchard", model.BookInformation{Authors: []string{"Vale, Morgan"}, Cover: 7})}, "matched", 2},
		{"translated title", "Morgan Vale - Le verger EPUB", []model.AIOWork{book(1, "The Amber Orchard", model.BookInformation{Authors: morgan}, "Le verger"), book(2, "The Glass Garden", model.BookInformation{Authors: morgan}, "Le verger")}, "ambiguous", 0},
		{"original title", "Morgan Vale - Le verger EPUB", []model.AIOWork{book(1, "The Amber Orchard", model.BookInformation{Authors: morgan}, "Le verger"), book(2, "Le verger", model.BookInformation{Authors: morgan})}, "matched", 2},
		{"publication year", "The Amber Orchard 2019 EPUB", []model.AIOWork{book(1, "The Amber Orchard", model.BookInformation{Authors: robin}), book(2, "The Amber Orchard", model.BookInformation{Authors: morgan, YearVerified: true})}, "matched", 2},
		{"complete title", "Morgan Vale - The Amber Orchard 2019 EPUB", []model.AIOWork{book(1, "The Amber Orchard", model.BookInformation{Authors: morgan}), book(2, "The Amber Orchard 2019", model.BookInformation{Authors: morgan})}, "matched", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := model.AIORecord{Title: tc.title}
			result, err := decideBook(record, ParseBookRelease(record), func(filter model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
				if !filter.ExactOnly {
					t.Fatal("a similar title is not evidence for a book")
				}
				return tc.works, false, nil
			})
			if err != nil || result.Status != tc.status || result.Work != nil && result.Work.ID != tc.id {
				t.Fatal(result.Status, result.Work, err)
			}
		})
	}
}
