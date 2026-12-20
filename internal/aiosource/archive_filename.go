package aiosource

import (
	"strings"
	"unicode/utf8"
)

func archiveFilename(title string) string {
	name := strings.TrimSpace(title)
	if !utf8.ValidString(name) {
		name = strings.ToValidUTF8(name, "")
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		default:
			return r
		}
	}, name)
	name = strings.TrimRight(strings.TrimSpace(name), ".")
	if name == "" || name == "." {
		name = "download"
	}
	if strings.HasSuffix(strings.ToLower(name), ".zip") {
		name = strings.TrimRight(strings.TrimSpace(name[:len(name)-4]), ".")
		if name == "" || name == "." {
			name = "download"
		}
	}
	const maxStemBytes = 200
	if len(name) > maxStemBytes {
		cut := maxStemBytes
		for cut > 0 && !utf8.RuneStart(name[cut]) {
			cut--
		}
		name = strings.TrimRight(strings.TrimSpace(name[:cut]), ".")
		if name == "" || name == "." {
			name = "download"
		}
	}
	return name + ".zip"
}
