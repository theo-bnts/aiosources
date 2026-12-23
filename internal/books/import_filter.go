package books

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/language"

	"github.com/theo-bnts/aiosources/internal/model"
)

// Probe only the fields needed by the selection. Large descriptions, subject
// lists and source-specific metadata are skipped by the JSON decoder rather
// than copied into a map and decoded again for an excluded edition.
func ProbeEdition(line []byte) (Edition, error) {
	columns := bytes.SplitN(line, []byte{'\t'}, 5)
	if len(columns) != 5 || string(columns[0]) != "/type/edition" {
		return Edition{}, errors.New("invalid edition export record")
	}
	if revision, err := strconv.ParseInt(string(columns[2]), 10, 64); err != nil || revision < 1 {
		return Edition{}, errors.New("invalid edition revision")
	}
	var fields struct {
		Key       string          `json:"key"`
		Title     string          `json:"title"`
		Format    json.RawMessage `json:"physical_format"`
		Archive   json.RawMessage `json:"ocaid"`
		Sources   json.RawMessage `json:"source_records"`
		Languages json.RawMessage `json:"languages"`
		ISBN10    json.RawMessage `json:"isbn_10"`
		ISBN13    json.RawMessage `json:"isbn_13"`
		Works     json.RawMessage `json:"works"`
		Authors   json.RawMessage `json:"authors"`
	}
	if err := json.Unmarshal(columns[4], &fields); err != nil {
		return Edition{}, err
	}
	e := Edition{ID: Key(fields.Key), Title: fields.Title, Works: []string{}, ISBN: []string{}, Authors: []string{}, Languages: []string{}}
	if e.ID == "" || Key(string(columns[1])) != e.ID || !strings.HasSuffix(e.ID, "M") || strings.TrimSpace(e.Title) == "" {
		return Edition{}, errors.New("invalid edition identity")
	}
	var archive string
	_ = json.Unmarshal(fields.Archive, &archive)
	_ = json.Unmarshal(fields.Format, &e.Format)
	sources := decodeJSONStrings(fields.Sources)
	e.Digital = digitalEvidence(e.Format, archive, sources)
	e.Languages = decodeEditionLanguages(fields.Languages)
	e.ISBN = decodeEditionISBNs(fields.ISBN10, fields.ISBN13)
	e.Works = decodeEditionWorks(fields.Works, e.ID)
	e.Authors = decodeAuthorKeys(fields.Authors)
	return e, nil
}

func ExportPartName(phase int) string {
	switch phase {
	case 1:
		return "editions"
	case 2:
		return "redirects"
	case 3:
		return "works"
	case 4:
		return "authors"
	}
	return ""
}

// A digital trace indicates a potentially useful edition, not an available
// download. Print editions can also qualify through an existing local book.
var digitalFormatRE = regexp.MustCompile(`(?i)\b(e[ -]?books?|electronic|digital|online|epub|pdf|mobi|kindle|audio(?:[ -]?books?)?|sound recording|cassette|compact disc|mp3|mp4|m4b|daisy|cd[ -]?rom|elektronisch\w*|numerique|numérique)\b`)

func digitalEvidence(format, archive string, sources []string) bool {
	if digitalFormatRE.MatchString(format) || strings.TrimSpace(archive) != "" {
		return true
	}
	for _, source := range sources {
		if strings.HasPrefix(source, "ia:") && strings.TrimSpace(strings.TrimPrefix(source, "ia:")) != "" {
			return true
		}
	}
	return false
}

func editionLanguage(key string) string {
	value := strings.TrimPrefix(key, "/languages/")
	if tag, err := language.Parse(value); err == nil {
		if tag == language.Und {
			return ""
		}
		base, _ := tag.Base()
		value = base.String()
	}
	if len(value) == 2 || len(value) == 3 {
		return value
	}
	return ""
}

type ImportSelection struct {
	RelevantOnly bool
	Languages    []string
	Titles       map[string]bool
	Identifiers  map[string]bool
	// Reviewed books were chosen by hand and ignore every filter.
	Reviewed map[string]bool
}

func SelectionFromConfig(c model.AIOConfig) ImportSelection {
	return ImportSelection{RelevantOnly: c.OpenLibraryRelevantOnly, Languages: c.OpenLibraryLanguages}
}

func (s ImportSelection) Key() string {
	languages, _ := ImportLanguages(s.Languages)
	return strconv.FormatBool(s.RelevantOnly) + "|" + strings.Join(languages, ",")
}

func ImportLanguages(values []string) ([]string, bool) {
	return model.ImportLanguages(values)
}

func (s ImportSelection) Filtered() bool { return s.RelevantOnly || len(s.Languages) > 0 }

func (s *ImportSelection) Review(keys []string) {
	s.Reviewed = make(map[string]bool, len(keys))
	for _, key := range keys {
		s.Reviewed[key] = true
	}
}

func (s ImportSelection) Allows(e Edition) bool {
	if s.Reviewed[e.ID] || slices.ContainsFunc(e.Works, func(key string) bool { return s.Reviewed[key] }) {
		return true
	}
	if len(s.Languages) > 0 && !slices.ContainsFunc(e.Languages, func(value string) bool { return slices.Contains(s.Languages, value) }) {
		return false
	}
	if !s.RelevantOnly || e.Digital || s.Identifiers[e.ID] {
		return true
	}
	normalized := e.Normalized
	if normalized == "" && len(s.Titles) > 0 {
		normalized = Normalize(e.Title)
	}
	if s.Titles[normalized] {
		return true
	}
	for _, key := range e.Works {
		if s.Identifiers[key] {
			return true
		}
	}
	for _, key := range e.ISBN {
		if s.Identifiers[key] {
			return true
		}
	}
	return false
}

// Include keeps every title that identification looks up. A name without
// separators only counts as a whole: its pieces are too common to select books.
// No source payloads, provider names or links are copied into the selection, and
// it is never published or saved.
func (s *ImportSelection) Include(record Release) {
	if record.Kind == "" {
		return
	}
	if s.Titles == nil {
		s.Titles = map[string]bool{}
	}
	if s.Identifiers == nil {
		s.Identifiers = map[string]bool{}
	}
	titles := record.separatedReadings()
	titles.add(joinParts(record.parts))
	for _, reading := range append(titles, model.BookReading{Title: record.Title}) {
		if normalized := Normalize(reading.Title); normalized != "" {
			s.Titles[normalized] = true
		}
	}
	if record.ISBN != "" {
		s.Identifiers[record.ISBN] = true
	}
	if record.OpenLibrary != "" {
		s.Identifiers[record.OpenLibrary] = true
	}
}
