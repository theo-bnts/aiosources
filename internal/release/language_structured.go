package release

import (
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
)

func parseStructuredLanguageValue(value string, subtitleOnly bool, audio, subs *languageSet, originalVersion *bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	if !subtitleOnly {
		folded := foldLanguageToken(value)
		for _, prefix := range []string{"subtitles:", "subtitle:", "sous-titres:", "sous-titre:", "subs:", "sub:", "untertitel:", "subtitulos:", "sottotitoli:", "napisy:"} {
			if strings.HasPrefix(folded, prefix) {
				subtitleOnly = true
				break
			}
		}
	}
	// Split explicit lists separated by commas, semicolons or pipes.
	// Keep parentheses intact inside a segment first so phrases like
	// "Multi (Français inclus)" or "Français (VFF/TrueFrench)" parse cleanly.
	segments := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ';' || r == '|'
	})
	for _, seg := range segments {
		parseStructuredSegment(seg, subtitleOnly, audio, subs, originalVersion)
	}
}

func parseStructuredSegment(seg string, subtitleOnly bool, audio, subs *languageSet, originalVersion *bool) {
	seg = strings.TrimSpace(seg)
	if seg == "" {
		return
	}
	// First try exact atomic lookup on the whole segment (e.g. "fr", "fr-FR", "eng", "JAPONAIS", "pt_BR", "VOSTFR").
	if handleStructuredExact(seg, subtitleOnly, audio, subs, originalVersion) {
		return
	}
	// If the segment contains slash/plus lists without prose (e.g. "fr/en", "FR + EN", "VFF/TrueFrench"),
	// split on / and + and try exact lookup on each part.
	if strings.ContainsAny(seg, "/+&") && !strings.ContainsAny(seg, "()") {
		parts := strings.FieldsFunc(seg, func(r rune) bool { return r == '/' || r == '+' || r == '&' })
		matchedAny := false
		for _, part := range parts {
			if handleStructuredExact(part, subtitleOnly, audio, subs, originalVersion) {
				matchedAny = true
			}
		}
		if matchedAny {
			return
		}
	}
	// Check exact multi-word CLDR language name (e.g. "Brazilian Portuguese", "Simplified Chinese", "Chinois simplifié").
	foldedWhole := foldLanguageToken(seg)
	if lang, ok := structuredLanguageMultiWord[foldedWhole]; ok {
		if subtitleOnly {
			subs.add(lang)
		} else {
			audio.add(lang)
		}
		return
	}

	// Descriptive structured label (e.g. "Multi (Français inclus)", "Français (VFF/TrueFrench)",
	// "Multi VF2 (FR + QC inclus)", "Québecois (VFQ/French)", "Español (Latino)", "Subtitles: English").
	segSubtitleOnly := subtitleOnly
	if !segSubtitleOnly {
		if originalVersion != nil {
			for _, phrase := range []string{"version originale", "original version", "version original", "versione originale", "originalversion"} {
				if strings.Contains(foldedWhole, phrase) {
					*originalVersion = true
					break
				}
			}
		}
		if strings.Contains(foldedWhole, "sous-titr") || strings.Contains(foldedWhole, "subtitl") || strings.Contains(foldedWhole, "subbed") {
			segSubtitleOnly = true
		}
	}
	tokens := streamLanguageTokenRE.FindAllString(seg, -1)
	for _, raw := range tokens {
		tok := foldLanguageToken(raw)
		if tok == "" || tok == "und" || tok == "unknown" || tok == "none" || tok == "muet" || tok == "silent" {
			continue
		}
		if tok == "vost" || tok == "omu" || tok == "fansub" || tok == "fastsub" || tok == "subbed" ||
			(isAllCapsToken(raw) && (tok == "vo" || tok == "ov" || tok == "vos")) {
			if !subtitleOnly && originalVersion != nil {
				*originalVersion = true
			}
			continue
		}
		if tok == "vo" {
			continue
		}
		if tok == "multi" || tok == "multilingual" || tok == "multilang" || tok == "multiaudio" || tok == "dual" || tok == "dualaudio" || tok == "multilingue" {
			if segSubtitleOnly {
				subs.addCode("multi")
			} else {
				audio.addCode("multi")
			}
			continue
		}
		if subCode, ok := subtitleCompoundTokens[tok]; ok {
			subs.addCode(subCode)
			if !subtitleOnly && originalVersion != nil && (strings.HasPrefix(tok, "vost") || tok == "vose" || tok == "omeu") {
				*originalVersion = true
			}
			if audioCode, alsoAudio := titleUnambiguousAudio[tok]; alsoAudio && !segSubtitleOnly {
				audio.addCode(audioCode)
			}
			continue
		}
		if lang, ok := structuredLanguagePhraseWord[tok]; ok {
			if segSubtitleOnly {
				subs.add(lang)
			} else {
				audio.add(lang)
			}
			continue
		}
		// Inside a multi-word description, only accept 2-letter codes when explicitly ALL-CAPS
		// and not common short words (e.g. "(FR + QC inclus)" matches FR/QC, while "not a language" / "Audio en français" ignores "en").
		if isAllCapsToken(raw) && !structuredPhraseIgnoredTwoLetter[tok] {
			if lang, ok := structuredLanguageExact[tok]; ok {
				if segSubtitleOnly {
					subs.add(lang)
				} else {
					audio.add(lang)
				}
			}
		}
	}
}

func handleStructuredExact(raw string, subtitleOnly bool, audio, subs *languageSet, originalVersion *bool) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	folded := foldLanguageToken(raw)
	switch folded {
	case "", "und", "unknown", "zxx", "none", "muet", "silent", "na":
		return true
	case "vo", "vost", "vos", "ov", "omu", "original", "original version", "version originale", "version original", "versione originale", "originalversion", "subbed", "fansub", "fastsub":
		if !subtitleOnly && originalVersion != nil {
			*originalVersion = true
		}
		return true
	case "multi", "multilingual", "multilang", "multiaudio", "dual", "dualaudio", "multilingue":
		if subtitleOnly {
			subs.addCode("multi")
		} else {
			audio.addCode("multi")
		}
		return true
	}
	if subCode, ok := subtitleCompoundTokens[folded]; ok {
		subs.addCode(subCode)
		if !subtitleOnly && originalVersion != nil && (strings.HasPrefix(folded, "vost") || folded == "vose" || folded == "omeu") {
			*originalVersion = true
		}
		if audioCode, alsoAudio := titleUnambiguousAudio[folded]; alsoAudio && !subtitleOnly {
			audio.addCode(audioCode)
		}
		return true
	}
	if lang, ok := lookupStructuredExact(raw); ok {
		if subtitleOnly {
			subs.add(lang)
		} else {
			audio.add(lang)
		}
		return true
	}
	return false
}

func lookupStructuredExact(raw string) (Language, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Language{}, false
	}
	folded := foldLanguageToken(raw)
	if folded == "" || folded == "und" || folded == "unknown" || folded == "vo" || folded == "zxx" {
		return Language{}, false
	}
	if lang, ok := structuredLanguageExact[folded]; ok {
		return lang, true
	}
	if strings.ContainsAny(raw, "-_") {
		normalized := model.NormalizeLanguage(strings.ReplaceAll(raw, "_", "-"))
		if normalized != "" {
			return streamLanguageForCode(normalized), true
		}
	}
	if normalized := model.NormalizeLanguage(folded); normalized != "" {
		return streamLanguageForCode(normalized), true
	}
	return Language{}, false
}
