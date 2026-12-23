// Package release parses release metadata and selects files for playback and downloads.
package release

import (
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/software"
)

type Resource struct {
	File            string
	AllFiles        bool
	Kind, ID, Type  string
	Season, Episode *int
}

var resourceRE = regexp.MustCompile(`(?i)^(tt|imdb|tmdb|tvdb|mal|kitsu|anilist)[:-]?(\d+)(?::(\d+))?(?::(\d+))?$`)

func ParseID(id, mediaType string) (Resource, error) {
	r := Resource{Type: mediaType}
	if mediaType == "game" {
		key, ok := strings.CutPrefix(id, "igdb:")
		n, err := strconv.ParseUint(key, 10, 53)
		if !ok || err != nil || n == 0 || strconv.FormatUint(n, 10) != key {
			return r, errors.New("invalid game resource")
		}
		r.Kind, r.ID = "igdb", key
		return r, nil
	}
	if mediaType == "software" {
		key, ok := strings.CutPrefix(id, "software:")
		if !ok || software.CanonicalSoftwareKey(key) == "" || software.CanonicalSoftwareKey(key) != key {
			return r, errors.New("invalid software resource")
		}
		r.Kind, r.ID = "software", key
		return r, nil
	}
	if mediaType == "book" {
		key, ok := strings.CutPrefix(id, "openlibrary:")
		if !ok || !books.WorkKey(key) {
			return r, errors.New("invalid book resource")
		}
		r.Kind, r.ID = "openlibrary", key
		return r, nil
	}
	if mediaType == "music" {
		key, ok := strings.CutPrefix(id, "musicbrainz:")
		if !ok || music.MBID(key) == "" || music.MBID(key) != key {
			return r, errors.New("invalid music resource")
		}
		r.Kind, r.ID = "musicbrainz", key
		return r, nil
	}
	m := resourceRE.FindStringSubmatch(strings.TrimSpace(id))
	if len(m) == 0 || (mediaType != "movie" && mediaType != "series" && mediaType != "anime") {
		return r, errors.New("unsupported resource")
	}
	r.Kind = strings.ToLower(m[1])
	if r.Kind == "tt" {
		r.Kind = "imdb"
	}
	r.ID = m[2]
	n, err := strconv.ParseUint(r.ID, 10, 53)
	if err != nil || n == 0 {
		return r, errors.New("invalid ID")
	}
	if r.Kind == "imdb" {
		r.ID = "tt" + r.ID
	} else {
		r.ID = strconv.FormatUint(n, 10)
	}
	idx := func(s string) (*int, error) {
		if s == "" {
			return nil, nil
		}
		n, e := strconv.ParseUint(s, 10, 31)
		v := int(n)
		return &v, e
	}
	if r.Kind == "mal" || r.Kind == "kitsu" || r.Kind == "anilist" {
		if m[4] != "" {
			return r, errors.New("invalid absolute episode")
		}
		r.Episode, err = idx(m[3])
	} else {
		if (m[3] == "") != (m[4] == "") {
			return r, errors.New("season and episode required together")
		}
		r.Season, err = idx(m[3])
		if err == nil {
			r.Episode, err = idx(m[4])
		}
	}
	if mediaType == "movie" {
		r.Season = nil
		r.Episode = nil
	}
	return r, err
}
func NFC(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return norm.NFC.String(s)
		}
	}
	return s
}

func Normalize(s string) string { return model.NormalizeTitle(s) }

type Parsed struct {
	Title, Normalized string
	Year              *int
	Type              string
	Seasons, Episodes []int
	Pack              bool
	InvalidNumbering  bool
	// Date is a broadcast day (2006-01-02). Its year supports a match but cannot
	// refute one: daily series keep the same title for decades.
	Date string
	// SecondTitle is another title given in parentheses after the attributes.
	SecondTitle string
}

// boundaries locates everything that can end the title inside the cleaned name.
// Its years start with the release year.
type boundaries struct {
	text                 string
	numbering, technical int
	years                [][]int
}

// All the digits are read, so that "S2003E01" is not season 200.
var seasonRE = regexp.MustCompile(`(?i)\bS(\d+)(?:\s*(?:[-–]\s*S?|(?:to|à)\s*S)(\d{1,3})\b)?`)

const episodeMarker = `(?:[eé]pisodes?\s*|ep\s*|E)`

var episodeRE = regexp.MustCompile(`(?i)` + episodeMarker + `(\d{1,4})(?:\s*(?:[-–]|to\s|à\s)\s*` + episodeMarker + `?(\d{1,4}))?`)
var episodePrefixRE = regexp.MustCompile(`(?i)\bS\d{1,4}(?:` + episodeMarker + `\d{1,4})*$`)
var startsWithYearRE = regexp.MustCompile(`^[ (\[]+(?:19|20)\d{2}\b`)
var crossRE = regexp.MustCompile(`(?i)\b(\d{1,2})x(\d{1,3})\b`)
var seasonWordRE = regexp.MustCompile(`(?i)\b(?:seasons?|saisons?)\s*(\d{1,3})(?:\s*(?:[-–]|to\s|à\s|a\s)\s*(?:season|saison)?\s*(\d{1,3}))?(?:\b|E)`)
var absoluteRE = regexp.MustCompile(`(?i)(?:\s-\s|\b(?:ep|episode)\s*)(\d{1,4})(?:\s*[-–]\s*(\d{1,4}))?(?:v[0-9]+)?\b`)
var ordinalSeasonRE = regexp.MustCompile(`(?i)\b(\d{1,3})(?:st|nd|rd|th)\s+season\b`)
var separatedSeasonEpisodeRE = regexp.MustCompile(`(?i)\b(?:S|season\s*|saison\s*)(\d{1,4})\s+[-–]\s+(\d{1,4})(?:\s*[-–]\s*(\d{1,4}))?(?:v[0-9]+)?\b`)
var localEpisodeRE = regexp.MustCompile(`(?i)\bS\d{1,4}\s*E\d{1,4}(?:(?:[-–+&]` + episodeMarker + `|\s*[+&]\s*E|\s*[-–]\s*E?|\s*(?:to|à)\s+E?|\s*E)\d{1,4})*`)

// "Example (01-12)" is a batch and "Example 2of6" one part of a series.
var batchRE = regexp.MustCompile(`[\[(](\d{2,3})\s*[-–]\s*(\d{2,3})[\])]`)
var partOfRE = regexp.MustCompile(`(?i)\b(\d{1,2})\s?of\s?\d{1,2}\b`)
var numberedPieceRE = regexp.MustCompile(`(?i)(?:parts?|pt|chapter|vol(?:ume)?|dis[ck]s?|cd|dvd)\s*$`)
var packMarkerRE = regexp.MustCompile(`(?i)\b(?:complete|integrale|intégrale|pack)\b`)
var fullDateRE = regexp.MustCompile(`\b(?:(?:19|20)\d{2}[ -](?:0[1-9]|1[0-2])[ -](?:0[1-9]|[12]\d|3[01])|(?:0[1-9]|[12]\d|3[01])[ -](?:0[1-9]|1[0-2])[ -](?:19|20)\d{2})\b`)
var yearRE = regexp.MustCompile(`\b(?:18|19|20|21)\d{2}\b`)

const technicalTerms = `4320p|2160p|1440p|1080[pi]|720p|576p|480p|4k|4klight|hdlight|web[ ._-]?(?:dl|rip)?|bluray|blu[ ._-]?ray|bdmv|bdrip|brrip|hdrip|dvdrip|dvdscr|hdtv|sdtv|pdtv|tvrip|satrip|remux|x26[45]|h[ .]?26[45]|hevc|avc|av1|dts(?:[ ._-]?hd)?|aac|e?ac3|ddp|flac|xvid|divx|french|vff|vfq|vostfr|multi|truefrench|english|complete|integrale|intégrale`
const otherLanguages = `arabic|castellano|chinese|czech|danish|dutch|finnish|german|greek|hebrew|hindi|hungarian|italian|japanese|korean|latino|norwegian|polish|portuguese|romanian|russian|spanish|swedish|thai|turkish|ukrainian|vietnamese`

var technicalRE = regexp.MustCompile(`(?i)\b(?:` + technicalTerms + `)\b`)

// Titles often have one of these words: it is a label only before another one.
var languageLabelRE = regexp.MustCompile(`(?i)\b(?:` + otherLanguages + `)(?:[ -]+(?:dl|ml|dubbed|subbed))*[ -]+(?:` + technicalTerms + `|` + otherLanguages + `)\b`)
var languageWordRE = regexp.MustCompile(`(?i)^(?:french|english|` + otherLanguages + `)\b`)
var leadingGroupRE = regexp.MustCompile(`^\s*\[[^\]]+\]\s*`)

func ints(matches [][]string) []int {
	out := []int{}
	for _, m := range matches {
		n, _ := strconv.Atoi(m[1])
		end := n
		if len(m) > 2 && m[2] != "" {
			end, _ = strconv.Atoi(m[2])
		}
		if end < n || end-n > 100 {
			continue
		}
		for i := n; i <= end; i++ {
			if !slices.Contains(out, i) {
				out = append(out, i)
			}
		}
	}
	return out
}

// A trailing e followed by digits inside a word is part of that title. Episode
// markers still support S01E02E03 as well as separated and ranged numbering.
// When the name has a complete numbering, only its own spans count: a second
// absolute annotation (S02E03 EP1158) must not turn a relative episode into
// another playback candidate.
func parsedEpisodes(s string) ([]int, bool) {
	matches := [][]string{}
	local := localEpisodeRE.FindAllStringIndex(s, -1)
	for _, at := range episodeRE.FindAllStringSubmatchIndex(s, -1) {
		end := len(s)
		if len(local) > 0 {
			scope := slices.IndexFunc(local, func(span []int) bool { return span[0] <= at[0] && at[0] < span[1] })
			if scope < 0 {
				continue
			}
			end = local[scope][1]
		}
		if at[0] > 0 {
			before, _ := utf8.DecodeLastRuneInString(s[:at[0]])
			if (unicode.IsLetter(before) || unicode.IsNumber(before) || before == '_') && !episodePrefixRE.MatchString(s[:at[0]]) {
				continue
			}
		}
		match := []string{s[at[0]:at[1]], s[at[2]:at[3]], ""}
		if at[4] >= 0 && at[5] <= end && closesRange(s, at[2:4], at[4:6]) {
			match[2] = s[at[4]:at[5]]
		}
		matches = append(matches, match)
	}
	return ints(matches), invalidRanges(matches)
}

var numberSuffixRE = regexp.MustCompile(`(?i)^(?:v\d|E\d)`)
var nextWordRE = regexp.MustCompile(`^\s*([\p{L}\p{N}]*)`)

// closesRange tells the end of a range from a number that follows an episode:
// "S01E05 - 1080p" and "S01E03 - 24 Hours Later" name one episode.
func closesRange(s string, first, last []int) bool {
	between, rest := s[first[1]:last[0]], s[last[1]:]
	if strings.ContainsAny(between, "Ee") {
		return true
	}
	if next, _ := utf8.DecodeRuneInString(rest); unicode.IsLetter(next) || unicode.IsNumber(next) {
		return numberSuffixRE.MatchString(rest)
	}
	from, _ := strconv.Atoi(s[first[0]:first[1]])
	to, _ := strconv.Atoi(s[last[0]:last[1]])
	if to >= 1800 && to <= 2199 && to-from > 100 {
		return false
	}
	if !strings.HasPrefix(between, " ") || !strings.HasSuffix(between, " ") {
		return true
	}
	// A title goes on in lower case. Labels and other numbers do not.
	word := nextWordRE.FindStringSubmatch(rest)[1]
	return word == strings.ToUpper(word) || unicode.IsNumber(rune(word[0])) || technicalRE.MatchString(word) || packMarkerRE.MatchString(word)
}

// ValidSeason accepts small numbers and the year in which a season aired.
func ValidSeason(n int) bool { return n >= 0 && (n <= 999 || n >= 1900 && n <= 2199) }

func invalidRanges(matches [][]string) bool {
	for _, m := range matches {
		if len(m) < 3 || m[2] == "" {
			continue
		}
		first, _ := strconv.Atoi(m[1])
		last, _ := strconv.Atoi(m[2])
		if last < first || last-first > 100 {
			return true
		}
	}
	return false
}

// A structured source year completes a title without one.
func WithSourceYear(p Parsed, year *int) Parsed {
	if p.Year == nil {
		p.Year = year
	}
	return p
}

// Structured source numbering supplies missing scope; conflicting title
// numbering is retained so the chooser can reject it rather than overwrite it.
func WithSourceNumbering(p Parsed, observed SourceEpisode) Parsed {
	if len(p.Seasons) == 0 && observed.Season != nil && *observed.Season >= 0 {
		p.Seasons = []int{*observed.Season}
	}
	if len(p.Episodes) == 0 && !p.Pack && observed.Episode != nil && *observed.Episode >= 0 {
		p.Episodes = []int{*observed.Episode}
	}
	if p.Type == "" && (len(p.Seasons) > 0 || len(p.Episodes) > 0) {
		p.Type = "tv"
	}
	if len(p.Seasons) > 0 && len(p.Episodes) == 0 {
		p.Pack = true
	}
	return p
}

func Parse(raw string) Parsed {
	p, _ := parse(raw)
	return p
}

func parse(raw string) (Parsed, boundaries) {
	// Strip the leading release group before interpreting years and seasons,
	// unless nothing else names the work: "[Example] (2007)".
	if at := leadingGroupRE.FindStringIndex(raw); at != nil {
		if p, b := parseName(raw[at[1]:]); p.Title != "" {
			return p, b
		}
	}
	return parseName(raw)
}

func parseName(raw string) (Parsed, boundaries) {
	s := strings.ReplaceAll(raw, ".", " ")
	s = strings.ReplaceAll(s, "_", " ")
	s = ordinalSeasonRE.ReplaceAllString(s, "Season $1")
	// A day such as 17-09-2024 is neither an episode range nor a release year.
	dated := fullDateRE.FindStringIndex(s)
	date := ""
	if dated != nil {
		date = isoDate(s[dated[0]:dated[1]])
		s = s[:dated[0]] + s[dated[1]:]
	}
	// Without an explicit pack marker, "Season 3 - 09" denotes an episode.
	// Explicit season ranges retain their original pack semantics.
	if matches := separatedSeasonEpisodeRE.FindAllStringSubmatchIndex(s, -1); len(matches) > 0 {
		hasPackMarker := packMarkerRE.MatchString(s)
		var out strings.Builder
		out.Grow(len(s))
		last := 0
		for _, loc := range matches {
			out.WriteString(s[last:loc[0]])
			m1 := s[loc[2]:loc[3]]
			m2 := s[loc[4]:loc[5]]
			m3 := ""
			if loc[6] >= 0 {
				if closesRange(s, loc[4:6], loc[6:8]) {
					m3 = s[loc[6]:loc[7]]
				} else {
					loc[1] = loc[5]
				}
			}
			n, _ := strconv.Atoi(m2)
			if n >= 1800 && n <= 2199 {
				out.WriteByte('S')
				out.WriteString(m1)
				out.WriteByte(' ')
				out.WriteString(m2)
			} else if m3 == "" && hasPackMarker {
				out.WriteByte('S')
				out.WriteString(m1)
				out.WriteString("-S")
				out.WriteString(m2)
			} else {
				out.WriteByte('S')
				out.WriteString(m1)
				out.WriteByte('E')
				out.WriteString(m2)
				if m3 != "" {
					out.WriteString("-E")
					out.WriteString(m3)
				}
			}
			last = loc[1]
		}
		out.WriteString(s[last:])
		s = out.String()
	}
	cut := len(s)
	if dated != nil && strings.Trim(s[:dated[0]], " []()-") != "" {
		cut = dated[0]
	}
	seasonLocs := slices.DeleteFunc(seasonRE.FindAllStringSubmatchIndex(s, -1), func(at []int) bool {
		n, err := strconv.Atoi(s[at[2]:at[3]])
		return err != nil || !ValidSeason(n)
	})
	seasons := submatchesFromIndex(s, seasonLocs)
	if len(seasonLocs) > 0 && seasonLocs[0][0] < cut {
		cut = seasonLocs[0][0]
	}
	episodes, invalidEpisodes := parsedEpisodes(s)
	p := Parsed{Seasons: ints(seasons), Episodes: episodes, InvalidNumbering: invalidRanges(seasons) || invalidEpisodes}
	if len(p.Seasons) == 0 {
		wordLocs := seasonWordRE.FindAllStringSubmatchIndex(s, -1)
		wordSeasons := submatchesFromIndex(s, wordLocs)
		p.Seasons = ints(wordSeasons)
		p.InvalidNumbering = p.InvalidNumbering || invalidRanges(wordSeasons)
		if len(wordLocs) > 0 && wordLocs[0][0] < cut {
			cut = wordLocs[0][0]
		}
	} else if at := seasonWordRE.FindStringIndex(s); at != nil && at[0] < cut {
		cut = at[0]
	}
	// "12x34 (2021)" is a title.
	if loc := crossRE.FindStringSubmatchIndex(s); len(loc) >= 6 && (loc[0] > 0 || !startsWithYearRE.MatchString(s[loc[1]:])) {
		a, _ := strconv.Atoi(s[loc[2]:loc[3]])
		b, _ := strconv.Atoi(s[loc[4]:loc[5]])
		// "S01E02 The 4x4 Challenge"
		if len(p.Seasons) == 0 && len(p.Episodes) == 0 {
			p.Seasons, p.Episodes = []int{a}, []int{b}
		}
		if loc[0] < cut {
			cut = loc[0]
		}
	}
	if len(p.Episodes) == 0 && len(p.Seasons) == 0 {
		absLocs := absoluteRE.FindAllStringSubmatchIndex(s, -1)
		if len(absLocs) > 0 && absLocs[0][0] < cut {
			cut = absLocs[0][0]
		}
		absolute := make([][]string, 0, len(absLocs))
		for i, m := range submatchesFromIndex(s, absLocs) {
			if at := absLocs[i]; m[2] != "" && !closesRange(s, at[2:4], at[4:6]) {
				m[2] = ""
			}
			n, _ := strconv.Atoi(m[1])
			if n >= 1800 && n <= 2199 && strings.HasPrefix(strings.TrimSpace(m[0]), "-") {
				continue
			}
			absolute = append(absolute, m)
		}
		p.Episodes = ints(absolute)
		p.InvalidNumbering = p.InvalidNumbering || invalidRanges(absolute)
	} else if at := absoluteRE.FindStringIndex(s); at != nil && at[0] < cut {
		cut = at[0]
	}
	for _, numbering := range []*regexp.Regexp{batchRE, partOfRE} {
		if len(p.Seasons) > 0 || len(p.Episodes) > 0 {
			break
		}
		for _, at := range numbering.FindAllStringSubmatchIndex(s, 1) {
			// "Part 1 of 2" and "CD 1 of 2" cut one film in pieces.
			if !numberedPieceRE.MatchString(s[:at[0]]) {
				p.Episodes = ints(submatchesFromIndex(s, [][]int{at}))
				cut = min(cut, at[0])
			}
		}
	}
	if len(p.Seasons) > 0 || len(p.Episodes) > 0 {
		p.Type = "tv"
	}
	p.Pack = len(p.Seasons) > 0 && len(p.Episodes) == 0
	// A standalone E05 is already recognised as numbering above. Remove it
	// from the title too, applying the same boundary guard as parsedEpisodes.
	for _, at := range episodeRE.FindAllStringIndex(s, -1) {
		if at[0] >= cut {
			break
		}
		if at[0] > 0 {
			before, _ := utf8.DecodeLastRuneInString(s[:at[0]])
			if (unicode.IsLetter(before) || unicode.IsNumber(before) || before == '_') && !episodePrefixRE.MatchString(s[:at[0]]) {
				continue
			}
		}
		cut = at[0]
		break
	}
	b := boundaries{text: s, numbering: cut, technical: len(s)}
	// A numeric movie title (1936) must not consume the actual release year.
	years := yearRE.FindAllStringIndex(s, -1)
	for i, at := range years {
		if at[0] == 0 {
			continue
		}
		n, _ := strconv.Atoi(s[at[0]:at[1]])
		p.Year = &n
		b.years = years[i:]
		cut = min(cut, at[0])
		break
	}
	if p.Date = date; date != "" && p.Year == nil {
		year, _ := strconv.Atoi(date[:4])
		p.Year = &year
	}
	for _, label := range []*regexp.Regexp{technicalRE, languageLabelRE} {
		if at := label.FindStringIndex(s); at != nil {
			b.technical = min(b.technical, at[0])
		}
	}
	cut = min(cut, b.technical)
	title := strings.Trim(s[:cut], " []()-")
	p.Title = NFC(title)
	p.Normalized = Normalize(title)
	if at := secondTitleRE.FindStringSubmatchIndex(s); at != nil && at[0] >= cut {
		p.SecondTitle = NFC(strings.TrimSpace(s[at[2]:at[3]]))
	}
	return p, b
}

// isoDate writes a day that starts or ends with its year.
func isoDate(day string) string {
	parts := strings.FieldsFunc(day, func(r rune) bool { return r == ' ' || r == '-' })
	if len(parts[0]) == 2 {
		slices.Reverse(parts)
	}
	return strings.Join(parts, "-")
}

func submatchesFromIndex(s string, locs [][]int) [][]string {
	if len(locs) == 0 {
		return nil
	}
	out := make([][]string, len(locs))
	for i, loc := range locs {
		row := make([]string, len(loc)/2)
		for g := 0; g < len(loc); g += 2 {
			if loc[g] >= 0 {
				row[g/2] = s[loc[g]:loc[g+1]]
			}
		}
		out[i] = row
	}
	return out
}
func MatchesEpisode(rec model.AIORecord, p Parsed, r Resource) bool {
	if rec.ReviewedEpisode {
		p.Seasons, p.Episodes = nil, nil
		p.Pack = true
		p.InvalidNumbering = false
	}
	if r.Type == "movie" || r.Episode == nil {
		return true
	}
	if p.InvalidNumbering {
		return false
	}
	if r.Season != nil {
		if len(p.Seasons) > 0 && !slices.Contains(p.Seasons, *r.Season) {
			return false
		}
		if rec.Season != nil {
			packAnchor := p.Pack && len(p.Seasons) > 1 && slices.Contains(p.Seasons, *rec.Season)
			if (!packAnchor && *rec.Season != *r.Season) || (len(p.Seasons) > 0 && !slices.Contains(p.Seasons, *rec.Season)) {
				return false
			}
		}
	}
	if len(p.Episodes) > 0 && !slices.Contains(p.Episodes, *r.Episode) {
		return false
	}
	if rec.Episode != nil {
		return *rec.Episode == *r.Episode
	}
	// Listing eligibility rejects contradictory evidence. Missing numbering
	// remains eligible so provider files can establish the requested episode;
	// playback still requires exactly one matching video through SelectFile.
	return slices.Contains(p.Episodes, *r.Episode) || p.Pack || len(p.Episodes) == 0
}

var videoRE = regexp.MustCompile(`(?i)\.(mkv|mp4|avi|mov|wmv|webm|m4v|mpg|mpeg|m2ts|ts|ogm)$`)
var sampleRE = regexp.MustCompile(`(?i)(?:^|[/ ._-])sample(?:[ ._-]|$)`)
var numberedFileRE = regexp.MustCompile(`^([0-9]{1,3})(?:[ ._-].*)?\.[^.]+$`)

func fileNumbering(path string) Parsed {
	path = strings.ReplaceAll(path, `\`, `/`)
	p := Parse(filepath.Base(path))
	if len(p.Episodes) == 0 {
		// A bare number is usable only in an immediate, single-season folder.
		// An unscoped file, extras directory or multi-season folder is ambiguous.
		parent := Parse(filepath.Base(filepath.Dir(path)))
		if parent.InvalidNumbering {
			p.InvalidNumbering = true
			return p
		}
		if m := numberedFileRE.FindStringSubmatch(filepath.Base(path)); len(m) > 0 && len(parent.Seasons) == 1 {
			n, _ := strconv.Atoi(m[1])
			p.Seasons, p.Episodes = parent.Seasons, []int{n}
		}
	}
	if len(p.Seasons) == 0 {
		for parent := filepath.Dir(path); parent != "." && parent != "/"; parent = filepath.Dir(parent) {
			scope := Parse(filepath.Base(parent))
			if scope.InvalidNumbering {
				p.InvalidNumbering = true
				break
			}
			if len(scope.Seasons) > 0 {
				if len(scope.Seasons) == 1 {
					p.Seasons = scope.Seasons
				}
				break
			}
		}
	}
	return p
}

func SelectFile(files []model.AIOFile, r Resource) (model.AIOFile, bool) {
	if r.Type == "torrent" || r.Type == "game" || r.Type == "software" || r.Type == "music" {
		return selectDownloadFile(files, r)
	}
	if r.Type == "book" {
		return selectBookFile(files, r.File)
	}
	var selected model.AIOFile
	count := 0
	for _, f := range files {
		if !videoRE.MatchString(f.Path) || sampleRE.MatchString(strings.ReplaceAll(f.Path, `\`, `/`)) {
			continue
		}
		if r.Type == "movie" || r.Episode == nil {
			if count == 0 || f.Size > selected.Size {
				selected = f
			}
			count++
			continue
		}
		p := fileNumbering(f.Path)
		if p.InvalidNumbering {
			continue
		}
		if !slices.Contains(p.Episodes, *r.Episode) {
			continue
		}
		if r.Season != nil {
			if !slices.Contains(p.Seasons, *r.Season) {
				continue
			}
		}
		selected = f
		count++
	}
	return selected, count > 0 && (r.Type == "movie" || r.Episode == nil || count == 1)
}
