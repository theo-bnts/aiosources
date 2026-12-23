package model

import (
	"strings"
	"unicode/utf8"
)

// TruncateUTF8 shortens s to at most maxBytes bytes without splitting a
// multi-byte UTF-8 rune, replacing invalid byte sequences first.
func TruncateUTF8(s string, maxBytes int) string {
	s = strings.ToValidUTF8(s, "")
	for len(s) > maxBytes {
		_, size := utf8.DecodeLastRuneInString(s)
		if size <= 0 {
			break
		}
		s = s[:len(s)-size]
	}
	return s
}
