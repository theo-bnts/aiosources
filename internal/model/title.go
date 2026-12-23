package model

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// NormalizeTitle gives local and imported metadata the same alias spelling.
// The SQL function music_term_norm follows the same rules.
func NormalizeTitle(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	var b strings.Builder
	b.Grow(len(s))
	space := false
	if ascii {
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
				if space && b.Len() > 0 {
					b.WriteByte(' ')
				}
				b.WriteByte(c)
				space = false
			} else {
				space = true
			}
		}
		return b.String()
	}
	for _, r := range norm.NFKD.String(strings.ToLower(s)) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteRune(r)
			space = false
		} else {
			space = true
		}
	}
	return b.String()
}

// SameTitle reports whether two titles are the same words in another spelling.
// Release names lose apostrophes and hyphens, write "&" as a word and mix Roman
// with Arabic sequel numbers; catalogs keep the original typography.
func SameTitle(a, b string) bool {
	return (NormalizeTitle(a) == NormalizeTitle(b) || titleKey(a) == titleKey(b) || sameUmlauts(a, b) || sameUmlauts(b, a)) &&
		letterMarks(a) == letterMarks(b)
}

// "Mädchen" is written "Madchen" or "Maedchen".
func sameUmlauts(a, b string) bool {
	return strings.ContainsAny(a, "äöüÄÖÜ") && titleKey(writtenUmlauts.Replace(a)) == titleKey(b)
}

// Accents and vowel points are optional in these scripts. Elsewhere a mark makes
// another letter: "ガラス" and "カラス" are two words.
func letterMarks(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxLatin1 && !unicode.In(r, accentedScripts...) }) {
		return ""
	}
	var b strings.Builder
	accent := false
	for _, r := range norm.NFKD.String(s) {
		if !unicode.Is(unicode.M, r) {
			accent = unicode.In(r, accentedScripts...)
		} else if !accent {
			b.WriteRune(r)
		}
	}
	return b.String()
}

var accentedScripts = []*unicode.RangeTable{unicode.Latin, unicode.Greek, unicode.Cyrillic, unicode.Arabic, unicode.Hebrew}

// Letters that no accent rule decomposes. Release names write them plainly.
var titleLigatures = strings.NewReplacer("œ", "oe", "æ", "ae", "ß", "ss", "ł", "l", "ø", "o", "đ", "d", "ð", "d", "þ", "th", "ı", "i",
	"Œ", "Oe", "Æ", "Ae", "ẞ", "SS", "Ł", "L", "Ø", "O", "Đ", "D", "Ð", "D", "Þ", "Th")
var writtenUmlauts = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "Ä", "Ae", "Ö", "Oe", "Ü", "Ue")
var writtenLigatures = strings.NewReplacer("oe", "œ")

var romanNumerals = func() map[string]string {
	numerals := map[string]string{}
	for i, numeral := range strings.Fields("ii iii iv v vi vii viii ix x xi xii xiii xiv xv xvi xvii xviii xix xx") {
		numerals[numeral] = strconv.Itoa(i + 2)
	}
	return numerals
}()

var romanNumbers = func() map[string]string {
	numbers := map[string]string{}
	for numeral, number := range romanNumerals {
		numbers[number] = numeral
	}
	return numbers
}()

var partWords = strings.Fields("part chapter volume partie chapitre")
var spelledNumbers = strings.Fields("two three four five six seven eight nine ten")

// titleWords writes Roman sequel numbers and "Part Two" in digits. A lone V or X
// is a number only at the end: "Example V", not "Example x Example".
func titleWords(s string) []string {
	words := strings.Fields(NormalizeTitle(s))
	for i, word := range words {
		if n := slices.Index(spelledNumbers, word); n >= 0 && i > 0 && slices.Contains(partWords, words[i-1]) {
			words[i] = strconv.Itoa(n + 2)
		} else if number := romanNumerals[word]; number != "" && i > 0 && (len(word) > 1 || i == len(words)-1) {
			words[i] = number
		}
	}
	return words
}

// TitleNumbers lists the numbers that tell a title from its sequels.
func TitleNumbers(s string) []string {
	return strings.FieldsFunc(strings.Join(titleWords(s), " "), func(r rune) bool { return !unicode.IsNumber(r) })
}

// Word boundaries are dropped, except between two numbers: "9 1 1" is not "91 1".
// Very short titles keep them, because nothing else would tell them apart.
func titleKey(s string) string {
	words := titleWords(strings.ReplaceAll(s, "&", " and "))
	var b strings.Builder
	digit := false
	for _, word := range words {
		if word == "et" || word == "und" {
			word = "and"
		}
		first, _ := utf8.DecodeRuneInString(word)
		if digit && unicode.IsNumber(first) {
			b.WriteByte(' ')
		}
		b.WriteString(word)
		last, _ := utf8.DecodeLastRuneInString(word)
		digit = unicode.IsNumber(last)
	}
	key := titleLigatures.Replace(b.String())
	if utf8.RuneCountInString(key) < 5 {
		return titleLigatures.Replace(strings.Join(words, " "))
	}
	return key
}

var packageLabelRE = regexp.MustCompile(`^(.*[^\s-])-([A-Za-z0-9]*[A-Z][A-Za-z0-9]*[A-Z][A-Za-z0-9]*)$`)
var packageNumeralRE = regexp.MustCompile(`^[IVX]+$`)

// WithoutPackageLabel removes a last word that labels the package rather than
// the work: it is glued with a hyphen and has several capitals ("-GRP",
// "-ExampleTeam"). A title can end the same way, so callers look up the complete
// one first. keep matches the words that belong to the titles of one catalog.
func WithoutPackageLabel(title string, keep *regexp.Regexp) (string, bool) {
	match := packageLabelRE.FindStringSubmatch(title)
	if match == nil || match[1] == strings.ToUpper(match[1]) || len(match[2]) < 3 || len(match[2]) > 20 ||
		packageNumeralRE.MatchString(match[2]) || keep != nil && keep.MatchString(match[2]) {
		return title, false
	}
	return match[1], true
}

// TitleSpellings lists the normalized titles to look up exactly for one title:
// itself, then its usual other spellings. SameTitle decides what they found.
func TitleSpellings(title string) []string {
	base := []string{NormalizeTitle(title)}
	if strings.Contains(title, "&") {
		base = append(base, NormalizeTitle(strings.ReplaceAll(title, "&", " and ")))
	}
	spellings := []string{}
	add := func(words ...string) {
		if spelling := strings.Join(words, " "); !slices.Contains(spellings, spelling) {
			spellings = append(spellings, spelling)
		}
	}
	for _, normalized := range base {
		words := strings.Fields(normalized)
		add(words...)
		add(titleWords(normalized)...)
		add(titleLigatures.Replace(normalized))
		add(writtenLigatures.Replace(normalized))
		add(swapWords(words, romanNumbers)...)
		// Normalizing "&" leaves nothing of it.
		add(swapWords(words, map[string]string{"and": "", "et": "", "und": ""})...)
		add(swapWords(words, map[string]string{"et": "and", "und": "and"})...)
		for i, word := range words {
			before, after := words[:i:i], words[i+1:]
			// "Lets Go", "Dont Stop"
			if letters := len(word) - 1; letters > 1 && (word[letters] == 's' || word[letters] == 't') {
				add(slices.Concat(before, []string{word[:letters], word[letters:]}, after)...)
			}
			if len(after) > 0 {
				add(slices.Concat(before, []string{word + after[0]}, after[1:])...)
			}
		}
	}
	return spellings
}

// PlainTitles lists the titles that release names write with other letters
// ("Biały Żółw", "Bialy Zolw"). Catalogs store them as aliases: a search cannot
// guess which letters were lost.
func PlainTitles(titles []string) []string {
	known := map[string]bool{}
	for _, title := range titles {
		known[NormalizeTitle(title)] = true
	}
	plain := []string{}
	for _, title := range titles {
		alias := titleLigatures.Replace(title)
		if normalized := NormalizeTitle(alias); alias != title && !known[normalized] {
			known[normalized] = true
			plain = append(plain, alias)
		}
	}
	return plain
}

func swapWords(words []string, other map[string]string) []string {
	swapped := []string{}
	for i, word := range words {
		if replacement, ok := other[word]; ok && i > 0 {
			word = replacement
		}
		if word != "" {
			swapped = append(swapped, word)
		}
	}
	return swapped
}

func trigrams(s string, buf []uint64) []uint64 {
	var r0, r1 rune
	n := 0
	for _, r2 := range s {
		if n >= 2 {
			g := uint64(r0)<<42 | uint64(r1)<<21 | uint64(r2)
			dup := false
			for _, existing := range buf {
				if existing == g {
					dup = true
					break
				}
			}
			if !dup {
				buf = append(buf, g)
			}
		}
		r0, r1 = r1, r2
		n++
	}
	return buf
}

// TitleSimilarity compares already normalized titles using character trigrams.
// Candidate discovery and the final decision must use the same score.
func TitleSimilarity(a, b string) float64 {
	if a == b {
		return 1
	}
	var bufA, bufB [64]uint64
	x := trigrams(a, bufA[:0])
	y := trigrams(b, bufB[:0])
	if len(x)+len(y) == 0 {
		return 0
	}
	n := 0
	for _, gx := range x {
		for _, gy := range y {
			if gx == gy {
				n++
				break
			}
		}
	}
	return 2 * float64(n) / float64(len(x)+len(y))
}
