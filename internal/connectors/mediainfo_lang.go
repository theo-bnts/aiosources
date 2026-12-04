package connectors

import (
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/model"
)

// --- Multilingual CLDR Language Lookup for MediaInfo/BDInfo/NFO ---

var (
	mediaInfoLangExact     map[string]string
	mediaInfoLangTitleWord map[string]string
	mediaInfoLangMultiWord map[string]string
	mediaInfoTokenRE       = regexp.MustCompile(`[\p{L}\p{N}]+`)
)

var mediaInfoLangOnce sync.Once

func ensureMediaInfoLanguageTables() {
	mediaInfoLangOnce.Do(initMediaInfoLanguageTables)
}

func initMediaInfoLanguageTables() {
	mediaInfoLangExact = make(map[string]string, 2400)
	mediaInfoLangTitleWord = make(map[string]string, 2400)
	mediaInfoLangMultiWord = make(map[string]string, 256)

	for _, code := range model.CatalogLanguageCodes {
		mediaInfoLangExact[code] = code
	}
	// ISO 639-2 / regional aliases & unambiguous dub tags used in MediaInfo Language/Title lines.
	aliases := map[string]string{
		"fra": "fr", "fre": "fr", "french": "fr", "francais": "fr", "quebecois": "fr",
		"vff": "fr", "vfq": "fr", "vfi": "fr", "vof": "fr", "vf2": "fr", "vfb": "fr", "truefrench": "fr",
		"eng": "en", "english": "en", "anglais": "en",
		"spa": "es", "esp": "es", "spanish": "es", "espanol": "es", "castellano": "es", "latino": "es",
		"ger": "de", "deu": "de", "german": "de", "deutsch": "de", "allemand": "de",
		"ita": "it", "italian": "it", "italiano": "it", "italien": "it",
		"por": "pt", "pob": "pt", "ptbr": "pt", "portuguese": "pt", "portugues": "pt", "brazilian": "pt", "brasileiro": "pt", "dublado": "pt",
		"dut": "nl", "nld": "nl", "dutch": "nl", "nederlands": "nl", "vlaams": "nl", "flemish": "nl",
		"rus": "ru", "russian": "ru", "russe": "ru",
		"jpn": "ja", "jap": "ja", "japanese": "ja", "japonais": "ja",
		"kor": "ko", "korean": "ko", "coreen": "ko",
		"zho": "zh", "chi": "zh", "cmn": "zh", "yue": "zh", "chinese": "zh", "chinois": "zh", "mandarin": "zh", "cantonese": "zh", "cantonais": "zh",
		"hin": "hi", "hindi": "hi",
		"ara": "ar", "arabic": "ar", "arabe": "ar",
		"pol": "pl", "polish": "pl", "polonais": "pl", "polski": "pl", "lektor": "pl",
		"tur": "tr", "turkish": "tr", "turkce": "tr", "dublaj": "tr",
		"swe": "sv", "swedish": "sv", "svenska": "sv",
		"nor": "no", "nob": "no", "nno": "no", "norwegian": "no", "norsk": "no",
		"dan": "da", "danish": "da", "dansk": "da",
		"fin": "fi", "finnish": "fi", "suomi": "fi",
		"ces": "cs", "cze": "cs", "czech": "cs", "cestina": "cs",
		"slk": "sk", "slo": "sk", "slovak": "sk",
		"hun": "hu", "hungarian": "hu", "magyar": "hu",
		"ron": "ro", "rum": "ro", "romanian": "ro", "romana": "ro",
		"ell": "el", "gre": "el", "greek": "el",
		"heb": "he", "hebrew": "he", "ivrit": "he",
		"tha": "th", "thai": "th",
		"vie": "vi", "vietnamese": "vi",
		"ind": "id", "indonesian": "id",
		"ukr": "uk", "ukrainian": "uk",
		"bul": "bg", "bulgarian": "bg",
		"hrv": "hr", "croatian": "hr",
		"srp": "sr", "scc": "sr", "serbian": "sr",
		"slv": "sl", "slovenian": "sl", "slovene": "sl",
		"fas": "fa", "per": "fa", "persian": "fa", "farsi": "fa",
		"urd": "ur", "ben": "bn", "tam": "ta", "tel": "te", "mal": "ml", "kan": "kn",
		"mar": "mr", "guj": "gu", "pan": "pa", "msa": "ms", "may": "ms", "tgl": "tl", "fil": "tl",
		"cat": "ca", "eus": "eu", "baq": "eu", "glg": "gl", "isl": "is", "ice": "is",
		"est": "et", "lav": "lv", "lit": "lt", "kat": "ka", "geo": "ka", "hye": "hy", "arm": "hy",
		"aze": "az", "kaz": "kk", "sqi": "sq", "alb": "sq", "mkd": "mk", "mac": "mk",
		"bos": "bs", "gle": "ga", "afr": "af", "swa": "sw", "bel": "be", "cym": "cy", "wel": "cy",
	}
	for k, v := range aliases {
		mediaInfoLangExact[k] = v
		if utf8.RuneCountInString(k) >= 4 || k == "vff" || k == "vfq" || k == "vfi" || k == "vof" || k == "vf2" || k == "vfb" {
			mediaInfoLangTitleWord[k] = v
		}
	}

	cldrSingle, cldrMulti := model.CLDRLanguageNames()
	for k, code := range cldrSingle {
		if _, exists := mediaInfoLangExact[k]; !exists {
			mediaInfoLangExact[k] = code
		}
		if _, exists := mediaInfoLangTitleWord[k]; !exists {
			mediaInfoLangTitleWord[k] = code
		}
	}
	for k, code := range cldrMulti {
		mediaInfoLangMultiWord[k] = code
	}
}

func foldMediaInfoToken(s string) string {
	return model.FoldLanguageToken(s)
}

func parseMediaInfoTrackLanguage(langField, titleField string) string {
	if code := lookupMediaInfoLanguage(langField); code != "" {
		return code
	}
	// Fallback to unambiguous language names / dub tags in Track Title ONLY when
	// the track Language header is absent or Undetermined.
	if titleField != "" {
		return lookupMediaInfoLanguageInTitle(titleField)
	}
	return ""
}

func lookupMediaInfoLanguage(raw string) string {
	ensureMediaInfoLanguageTables()
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	folded := foldMediaInfoToken(raw)
	switch folded {
	case "", "und", "undetermined", "unknown", "inconnu", "inconnue", "unbekannt", "desconocido", "sconosciuto", "zxx", "mul", "multi", "multiple", "multiple languages", "none", "n/a":
		return ""
	}
	if code, ok := mediaInfoLangExact[folded]; ok {
		return code
	}
	if code, ok := mediaInfoLangMultiWord[folded]; ok {
		return code
	}
	// Strip parenthetical regional qualifiers like "French (France)" or "Chinese (Simplified)".
	if idx := strings.IndexByte(raw, '('); idx > 0 {
		if code := lookupMediaInfoLanguage(raw[:idx]); code != "" {
			return code
		}
	}
	// BCP-47 tags like "fr-FR", "pt-BR", "zh-Hans", "en_US".
	if strings.ContainsAny(raw, "-_") && !strings.Contains(raw, " ") {
		if code := model.NormalizeLanguage(strings.ReplaceAll(raw, "_", "-")); code != "" && code != "xx" && code != "zxx" && code != "mul" {
			return code
		}
	}
	// Try safe multi-word / single-word tokens inside a label like "Français (VFF)" or "English 5.1".
	return lookupMediaInfoLanguageInTitle(raw)
}

func lookupMediaInfoLanguageInTitle(raw string) string {
	ensureMediaInfoLanguageTables()
	foldedWhole := foldMediaInfoToken(raw)
	if code, ok := mediaInfoLangMultiWord[foldedWhole]; ok {
		return code
	}
	for _, tok := range mediaInfoTokenRE.FindAllString(raw, -1) {
		f := foldMediaInfoToken(tok)
		if code, ok := mediaInfoLangTitleWord[f]; ok {
			return code
		}
	}
	return ""
}

func lookupAllMediaInfoLanguages(raw string) []string {
	ensureMediaInfoLanguageTables()
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	folded := foldMediaInfoToken(raw)
	switch folded {
	case "", "und", "undetermined", "unknown", "inconnu", "inconnue", "unbekannt", "desconocido", "sconosciuto", "zxx", "mul", "multi", "multiple", "multiple languages", "none", "n/a":
		return nil
	}
	if code, ok := mediaInfoLangExact[folded]; ok {
		return []string{code}
	}
	if code, ok := mediaInfoLangMultiWord[folded]; ok {
		return []string{code}
	}
	if strings.ContainsAny(raw, "-_") && !strings.Contains(raw, " ") {
		if code := model.NormalizeLanguage(strings.ReplaceAll(raw, "_", "-")); code != "" && code != "xx" && code != "zxx" && code != "mul" {
			return []string{code}
		}
	}
	var out []string
	for _, tok := range mediaInfoTokenRE.FindAllString(raw, -1) {
		f := foldMediaInfoToken(tok)
		if code, ok := mediaInfoLangTitleWord[f]; ok && !slices.Contains(out, code) {
			out = append(out, code)
		}
	}
	return out
}
