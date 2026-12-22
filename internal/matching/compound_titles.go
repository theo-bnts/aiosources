package matching

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

// A bilingual release name is useful only if every complete component is a
// known alias of the same work. Never accept an arbitrary title prefix or
// discard an unrecognised subtitle, sequel, collection or edition qualifier.
var compoundTitleSeparator = regexp.MustCompile(`(?i)\s+(?:[-–—|/]|aka|a k a)\s+|[()\[\]]`)

func compoundTitleParts(title string) []string {
	parts := compoundTitleSeparator.Split(title, -1)
	if len(parts) < 2 || len(parts) > 8 {
		return nil
	}
	result := []string{}
	for _, part := range parts {
		normalized := release.Normalize(part)
		if normalized == "" {
			continue
		}
		if !distinctiveTitle(normalized) {
			return nil
		}
		result = append(result, strings.TrimSpace(part))
	}
	if len(result) < 2 || len(result) > 4 {
		return nil
	}
	return result
}

// A complete Japanese or Chinese alias can be only two characters. Other
// fragments need five before they can stand for a whole title.
func distinctiveTitle(normalized string) bool {
	minimum := 5
	if strings.ContainsFunc(normalized, func(r rune) bool { return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) }) {
		minimum = 2
	}
	return len([]rune(strings.ReplaceAll(normalized, " ", ""))) >= minimum
}

func hasAlias(title string, aliases []string) bool {
	return slices.ContainsFunc(aliases, func(alias string) bool { return model.SameTitle(title, alias) })
}

func exactCompoundAlias(title string, aliases []string) bool {
	if parts := compoundTitleParts(title); len(parts) > 0 {
		return !slices.ContainsFunc(parts, func(part string) bool { return !hasAlias(part, aliases) })
	}
	// Two aliases can also follow each other without any separator.
	title = release.Normalize(title)
	for _, alias := range aliases {
		first := release.Normalize(alias)
		second, ok := strings.CutPrefix(title, first+" ")
		if ok && first != second && distinctiveTitle(first) && distinctiveTitle(second) && hasAlias(second, aliases) {
			return true
		}
	}
	return false
}

func hasExactReleaseAlias(parsed release.Parsed, aliases []string) bool {
	return hasAlias(parsed.Title, aliases) || exactCompoundAlias(parsed.Title, aliases)
}
