package connectors

import (
	"regexp"
	"slices"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

var mediaInfoTokenRE = regexp.MustCompile(`[\p{L}\p{N}]+`)

// Folded values that name no single language.
var undeterminedLanguages = []string{"", "und", "undetermined", "unknown", "inconnu", "inconnue", "unbekannt", "desconocido", "sconosciuto", "zxx", "mul", "multi", "multiple", "multiple languages", "none", "n/a"}

// titleWordLanguage reads one word of a track title. "PTBR" is safe there, unlike
// the other short codes.
func titleWordLanguage(word string) string {
	folded := foldMediaInfoToken(word)
	if folded == "ptbr" {
		return "pt"
	}
	return release.LanguageWord(folded)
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
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	folded := foldMediaInfoToken(raw)
	if slices.Contains(undeterminedLanguages, folded) {
		return ""
	}
	if code := release.LanguageCode(folded); code != "" {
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
	if code := release.LanguageWord(foldMediaInfoToken(raw)); code != "" {
		return code
	}
	for _, word := range mediaInfoTokenRE.FindAllString(raw, -1) {
		if code := titleWordLanguage(word); code != "" {
			return code
		}
	}
	return ""
}

func lookupAllMediaInfoLanguages(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	folded := foldMediaInfoToken(raw)
	if slices.Contains(undeterminedLanguages, folded) {
		return nil
	}
	if code := release.LanguageCode(folded); code != "" {
		return []string{code}
	}
	if strings.ContainsAny(raw, "-_") && !strings.Contains(raw, " ") {
		if code := model.NormalizeLanguage(strings.ReplaceAll(raw, "_", "-")); code != "" && code != "xx" && code != "zxx" && code != "mul" {
			return []string{code}
		}
	}
	var out []string
	for _, word := range mediaInfoTokenRE.FindAllString(raw, -1) {
		if code := titleWordLanguage(word); code != "" && !slices.Contains(out, code) {
			out = append(out, code)
		}
	}
	return out
}
