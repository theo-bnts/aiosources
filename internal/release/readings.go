package release

import (
	"regexp"
	"strconv"
	"strings"
)

// Words describing an edition or a file also occur in real titles, so they only
// end one when the catalog has no complete title.
var editionRE = regexp.MustCompile(`(?i)(?:[ ([-]+(?:(?:extended|director'?s|director s|final) cut|extended|theatrical|uncut|unrated|remastered|restored|upscaled?|custom|repack|version longue|documentaire|documentary|doc|integral|3d|imax|hd|sd|vo|vf|vostf|subforced|[1-4]cd))+[ )\]-]*$`)

var leadingYearRE = regexp.MustCompile(`^[ ([]*((?:18|19|20)\d{2})[ )\]]*\s-\s+`)
var secondTitleRE = regexp.MustCompile(`\(([^()]+)\)\s*$`)
var absoluteNumberRE = regexp.MustCompile(`^(.*\D)\s(\d{2,4})$`)

// Readings are the ways to split one release name into a title and attributes.
// Parse stops at the first obvious boundary. Only a catalog can tell whether the
// title continued past it or ended before it, so every other reading requires a
// complete known title.
type Readings struct {
	Literal Parsed
	// Longer keeps a technical word that may belong to the title.
	Longer []Parsed
	Others []Parsed
	// Absolute reads a trailing number as an episode of a series.
	Absolute *Parsed
}

func Read(raw string) Readings {
	p, b := parse(raw)
	r := Readings{Literal: p}
	reading := func(title string, year *int) (Parsed, bool) {
		alternative := p
		alternative.Title = NFC(strings.Trim(title, " []()-"))
		alternative.Normalized, alternative.Year = Normalize(alternative.Title), year
		return alternative, alternative.Normalized != "" && alternative.Normalized != p.Normalized
	}
	other := func(title string, year *int) {
		if alternative, ok := reading(title, year); ok {
			r.Others = append(r.Others, alternative)
		}
	}
	end := b.numbering
	if len(b.years) > 0 {
		end = min(end, b.years[0][0])
	}
	longer := func(title string) {
		if alternative, ok := reading(title, p.Year); ok {
			r.Longer = append(r.Longer, alternative)
		}
	}
	// "The French Orchard 2021", "Arden English S01"
	if b.technical < end && end < len(b.text) {
		longer(b.text[:end])
	}
	// "The French Orchard 1080p"
	if languageWordRE.MatchString(b.text[b.technical:]) {
		for _, at := range technicalRE.FindAllStringIndex(b.text[:end], 2) {
			if at[0] > b.technical {
				longer(b.text[:at[0]])
				break
			}
		}
	}
	if len(b.years) > 0 && b.years[0][0] == min(end, b.technical) {
		year := b.years[0]
		var next *int
		rest := min(b.numbering, len(b.text))
		if b.technical > year[1] {
			rest = min(rest, b.technical)
		}
		if len(b.years) > 1 {
			rest = min(rest, b.years[1][0])
			n, _ := strconv.Atoi(b.text[b.years[1][0]:b.years[1][1]])
			next = &n
		}
		// "Example City 2049 2017", "Example Police 1900 S01"
		other(b.text[:year[1]], next)
		if rest > year[1] {
			other(b.text[:rest], next)
			// "Example (2017) Second Chapter"
			other(b.text[:year[0]]+b.text[year[1]:rest], p.Year)
		}
	}
	// "1954 - Example"
	if at := leadingYearRE.FindStringSubmatchIndex(p.Title); at != nil && p.Year == nil {
		n, _ := strconv.Atoi(p.Title[at[2]:at[3]])
		other(p.Title[at[1]:], &n)
	}
	// "Exemple 2024 1080p (Example)"
	if p.Year != nil && editionRE.ReplaceAllString("("+p.SecondTitle+")", "") != "" {
		other(p.SecondTitle, p.Year)
	}
	other(editionRE.ReplaceAllString(p.Title, ""), p.Year)
	// "Example Series 113 VOSTFR"
	if at := absoluteNumberRE.FindStringSubmatch(p.Title); at != nil && p.Type == "" && p.Year == nil {
		if episode, ok := reading(at[1], nil); ok {
			n, _ := strconv.Atoi(at[2])
			episode.Type, episode.Episodes = "tv", []int{n}
			r.Absolute = &episode
		}
	}
	return r
}
