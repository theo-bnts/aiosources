package model

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
	"golang.org/x/text/unicode/norm"
)

// CatalogLanguageCodes lists the canonical ISO 639-1 codes indexed across
// MediaInfo track parsing and stream language detection.
var CatalogLanguageCodes = []string{
	"fr", "en", "es", "de", "it", "pt", "nl", "ru", "ja", "ko", "zh", "hi", "ar",
	"pl", "tr", "sv", "no", "da", "fi", "cs", "sk", "hu", "ro", "el", "he", "th",
	"vi", "id", "uk", "bg", "hr", "sr", "sl", "fa", "ur", "bn", "ta", "te", "ml",
	"kn", "mr", "gu", "pa", "ms", "tl", "ca", "eu", "gl", "is", "et", "lv", "lt",
	"ka", "hy", "az", "kk", "sq", "mk", "bs", "ga", "af", "sw", "be", "cy", "mn",
	"ne", "si", "km", "lo", "my", "uz",
}

var (
	cldrLangOnce   sync.Once
	cldrLangSingle map[string]string
	cldrLangMulti  map[string]string
)

// CLDRLanguageNames returns unambiguous single-word and multi-word folded
// language names across major CLDR display locales for CatalogLanguageCodes.
// The maps are computed once and must be treated as read-only by callers.
func CLDRLanguageNames() (single, multi map[string]string) {
	cldrLangOnce.Do(func() {
		namers := []display.Namer{
			display.English.Languages(), display.French.Languages(), display.Spanish.Languages(),
			display.German.Languages(), display.Italian.Languages(), display.Portuguese.Languages(),
			display.Dutch.Languages(), display.Polish.Languages(), display.Russian.Languages(),
			display.Turkish.Languages(), display.Swedish.Languages(), display.Norwegian.Languages(),
			display.Danish.Languages(), display.Finnish.Languages(), display.Czech.Languages(),
			display.Slovak.Languages(), display.Hungarian.Languages(), display.Romanian.Languages(),
			display.Greek.Languages(), display.Hebrew.Languages(), display.Arabic.Languages(),
			display.Japanese.Languages(), display.Korean.Languages(), display.Chinese.Languages(),
			display.TraditionalChinese.Languages(), display.Hindi.Languages(), display.Ukrainian.Languages(),
			display.Bulgarian.Languages(), display.Croatian.Languages(), display.Serbian.Languages(),
			display.Slovenian.Languages(), display.Catalan.Languages(), display.Indonesian.Languages(),
			display.Vietnamese.Languages(), display.Thai.Languages(), display.Persian.Languages(),
			display.Self,
		}
		rawSingle := make(map[string]string, 2200)
		rawMulti := make(map[string]string, 256)
		ambigSingle := map[string]bool{}
		ambigMulti := map[string]bool{}
		for _, code := range CatalogLanguageCodes {
			tag := language.Make(code)
			for _, namer := range namers {
				raw := namer.Name(tag)
				if raw == "" {
					continue
				}
				folded := FoldLanguageToken(raw)
				if folded == "" {
					continue
				}
				if strings.ContainsAny(folded, " -()/,.·'") {
					if prev, exists := rawMulti[folded]; exists && prev != code {
						ambigMulti[folded] = true
					} else {
						rawMulti[folded] = code
					}
					continue
				}
				if IsLatinText(folded) && utf8.RuneCountInString(folded) < 4 {
					continue
				}
				if prev, exists := rawSingle[folded]; exists && prev != code {
					ambigSingle[folded] = true
				} else {
					rawSingle[folded] = code
				}
			}
		}
		cldrLangSingle = make(map[string]string, len(rawSingle))
		for k, code := range rawSingle {
			if !ambigSingle[k] {
				cldrLangSingle[k] = code
			}
		}
		cldrLangMulti = make(map[string]string, len(rawMulti))
		for k, code := range rawMulti {
			if !ambigMulti[k] {
				cldrLangMulti[k] = code
			}
		}
	})
	return cldrLangSingle, cldrLangMulti
}

// FoldLanguageToken lowercases and strips diacritics from Latin letters only,
// normalizing to NFC first so NFD-decomposed Latin text folds identically while
// preserving non-Latin scripts such as Cyrillic й and Korean Hangul syllables.
func FoldLanguageToken(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range norm.NFC.String(s) {
		if r < utf8.RuneSelf {
			b.WriteRune(r)
			continue
		}
		if unicode.Is(unicode.Latin, r) {
			for _, d := range norm.NFD.String(string(r)) {
				if !unicode.Is(unicode.Mn, d) {
					b.WriteRune(d)
				}
			}
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// IsLatinText reports whether every letter rune in s belongs to the Latin script.
func IsLatinText(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) {
			return false
		}
	}
	return true
}

// ImportLanguages validates and deduplicates ISO 639-1/639-3 language codes
// for catalog import filters (books and music).
func ImportLanguages(values []string) ([]string, bool) {
	if len(values) > 30 {
		return nil, false
	}
	out := []string{}
	for _, value := range values {
		if value == "" || len(value) > 3 {
			return nil, false
		}
		tag, err := language.Parse(value)
		if err != nil || tag == language.Und {
			return nil, false
		}
		base, _ := tag.Base()
		code := base.String()
		if code == "und" || (len(code) != 2 && len(code) != 3) {
			return nil, false
		}
		if !slices.Contains(out, code) {
			out = append(out, code)
		}
	}
	slices.Sort(out)
	return out, true
}

// CatalogScalar reports whether a decoded JSON value is a scalar permitted in
// projected catalog fields.
func CatalogScalar(value any) bool {
	switch value.(type) {
	case nil, string, bool, json.Number:
		return true
	default:
		return false
	}
}

func hintText(v any) string {
	switch value := v.(type) {
	case string:
		return strings.TrimSpace(value)
	case json.Number:
		return strings.TrimSpace(string(value))
	case int:
		return strconv.Itoa(value)
	case int64:
		return strconv.FormatInt(value, 10)
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	case []string:
		if len(value) > 0 {
			return strings.TrimSpace(value[0])
		}
	case []any:
		if len(value) > 0 {
			if s, ok := value[0].(string); ok {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func firstHintField(fields, ext, attrs map[string]any, keys ...string) string {
	for _, source := range []map[string]any{fields, ext, attrs} {
		if source == nil {
			continue
		}
		for _, key := range keys {
			if s := hintText(source[key]); s != "" && len(s) <= 500 {
				return s
			}
		}
	}
	return ""
}

func appendCategoryNames(dst *[]string, value any) {
	if len(*dst) >= 64 {
		return
	}
	switch v := value.(type) {
	case string:
		if _, err := strconv.Atoi(strings.TrimSpace(v)); err != nil && len(v) <= 200 {
			*dst = append(*dst, v)
		}
	case []any:
		for _, item := range v[:min(64, len(v))] {
			appendCategoryNames(dst, item)
		}
	case []string:
		for _, item := range v[:min(64, len(v))] {
			appendCategoryNames(dst, item)
		}
	}
}
