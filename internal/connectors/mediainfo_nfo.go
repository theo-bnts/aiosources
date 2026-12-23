package connectors

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// --- Parser 4: Structured Key-Value NFO Fallback ---

var nfoAudioListSplitRE = regexp.MustCompile(`[,;/+|&]+`)
var nfoTrackNumberSuffixRE = regexp.MustCompile(`\s*#?\s*\d+$`)

func parseStructuredNFO(text string) (MediaInfoSummary, bool) {
	var summary MediaInfoSummary
	matchedFields := 0

	for _, rawLine := range strings.Split(text, "\n") {
		line := trimNFOLine(rawLine)
		if line == "" || utf8.RuneCountInString(line) > 260 {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 || utf8.RuneCountInString(line[:colon]) > 40 {
			continue
		}
		rawKey := foldMediaInfoToken(line[:colon])
		rawKey = strings.TrimSpace(strings.Trim(rawKey, ".-_*•>"))
		rawKey = strings.TrimSpace(nfoTrackNumberSuffixRE.ReplaceAllString(rawKey, ""))
		val := strings.TrimSpace(line[colon+1:])
		if val == "" || utf8.RuneCountInString(val) > 200 {
			continue
		}

		switch rawKey {
		case "audio", "langue", "langues", "langue(s)", "language", "languages",
			"langue audio", "langues audio", "piste audio", "pistes audio",
			"audio language", "audio languages", "ton", "tonspur", "sprache", "sprachen",
			"idioma", "idiomas", "lingua", "lingue":
			if isCommentaryTrack(val, "") {
				continue
			}
			added := false
			for _, part := range nfoAudioListSplitRE.Split(val, -1) {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				if subCode, isSubOnly := nfoSubtitleCompoundCode(part); isSubOnly {
					if len(summary.SubtitleLanguages) < maxMediaInfoLanguages && !slices.Contains(summary.SubtitleLanguages, subCode) {
						summary.SubtitleLanguages = append(summary.SubtitleLanguages, subCode)
						added = true
					}
					continue
				}
				for _, tok := range mediaInfoTokenRE.FindAllString(part, -1) {
					if subCode, isSubOnly := nfoSubtitleCompoundCode(tok); isSubOnly {
						if len(summary.SubtitleLanguages) < maxMediaInfoLanguages && !slices.Contains(summary.SubtitleLanguages, subCode) {
							summary.SubtitleLanguages = append(summary.SubtitleLanguages, subCode)
							added = true
						}
					}
				}
				for _, code := range lookupAllMediaInfoLanguages(part) {
					if len(summary.AudioLanguages) < maxMediaInfoLanguages && !slices.Contains(summary.AudioLanguages, code) {
						summary.AudioLanguages = append(summary.AudioLanguages, code)
						added = true
					}
				}
			}
			if added {
				matchedFields++
			}
		case "sous-titre", "sous-titres", "sous titre", "sous titres", "sous-titre(s)", "sous titre(s)",
			"subtitle", "subtitles", "sub", "subs", "untertitel", "subtitulos", "sottotitoli", "napisy":
			if isNFONoneValue(val) {
				continue
			}
			added := false
			for _, part := range nfoAudioListSplitRE.Split(val, -1) {
				part = strings.TrimSpace(part)
				if part == "" || isNFONoneValue(part) || isForcedSubtitleTrack("", part) {
					continue
				}
				for _, code := range lookupAllMediaInfoLanguages(part) {
					if len(summary.SubtitleLanguages) < maxMediaInfoLanguages && !slices.Contains(summary.SubtitleLanguages, code) {
						summary.SubtitleLanguages = append(summary.SubtitleLanguages, code)
						added = true
					}
				}
			}
			if added {
				matchedFields++
			}
		case "duree", "duration", "runtime", "laufzeit", "duracion", "durata", "temps":
			if summary.DurationSeconds == 0 {
				if d := parseMediaInfoDuration(val); d > 0 {
					summary.DurationSeconds = d
					matchedFields++
				}
			}
		}
	}
	return summary, matchedFields > 0 && !summary.empty()
}

func isNFONoneValue(val string) bool {
	switch foldMediaInfoToken(val) {
	case "", "none", "no", "non", "aucun", "aucune", "sans", "nein", "ninguno", "nessuno", "brak", "n/a", "na", "-":
		return true
	}
	return false
}

func nfoSubtitleCompoundCode(part string) (string, bool) {
	folded := foldMediaInfoToken(part)
	switch folded {
	case "vostfr", "subfrench", "stfr", "subfr":
		return "fr", true
	case "vose", "vostes", "subesp", "subspanish":
		return "es", true
	case "vosta", "vosten", "engsub", "engsubs", "subeng":
		return "en", true
	case "vostit", "subita":
		return "it", true
	case "vostde", "subger":
		return "de", true
	case "vostpt", "legendado":
		return "pt", true
	}
	return "", false
}

// --- Track Filters (Commentary / Forced Subtitles) ---

func isCommentaryTrack(title, serviceKind string) bool {
	if strings.EqualFold(strings.TrimSpace(serviceKind), "cm") {
		return true
	}
	folded := foldMediaInfoToken(title)
	if folded == "" {
		return false
	}
	for _, marker := range []string{
		"commentary", "commentaire", "kommentar", "comentario", "commento",
		"komentarz", "комментарий", "коментар",
	} {
		if strings.Contains(folded, marker) {
			return true
		}
	}
	return false
}

func isForcedSubtitleTrack(forced, title string) bool {
	switch foldMediaInfoToken(forced) {
	case "yes", "oui", "ja", "si", "sim", "tak", "да", "true", "1":
		return true
	}
	folded := foldMediaInfoToken(title)
	if folded == "" {
		return false
	}
	// If the track explicitly states it also covers full dialogue, keep it.
	if strings.Contains(folded, "full") || strings.Contains(folded, "complet") {
		return false
	}
	for _, marker := range []string{
		"forced", "force", "forzado", "erzwungen", "forzati", "forzato", "wymuszony", "принудител",
		"signs & songs", "signs/songs", "songs & signs", "signs only", "songs only", "panneaux", "chansons",
		"commentary", "commentaire", "kommentar", "comentario", "commento",
	} {
		if strings.Contains(folded, marker) {
			return true
		}
	}
	return false
}

// --- Duration, Bitrate, Video/Audio Technical Normalizers ---

var (
	hmsColonDurationRE = regexp.MustCompile(`\b(\d{1,2}):(\d{2}):(\d{2})(?:\.\d+)?\b`)
	unitDurationRE     = regexp.MustCompile(`(?i)(\d+)\s*(h(?:ours?|eures?|oras?|rs?)?\b|std\b\.?|stunden?\b|godz\b\.?|ч(?:ас(?:а|ов)?)?|min(?:utes?|s?)?\b\.?|мин(?:ут[аы]?)?|mn\b|m\b|s(?:ec(?:onds?|ondes?)?|ek(?:unden?)?)?\b\.?|сек(?:унд[аы]?)?)`)
	bitrateValueRE     = regexp.MustCompile(`(?i)(\d+(?:[\s\x{00a0}]\d{3})*(?:[.,]\d+)?)\s*(mb/s|mbps|mbit/s|мбит/с|kb/s|kbps|kbit/s|кбит/с|b/s|bps|бит/с)`)
	gluedDurationRE    = regexp.MustCompile(`(\p{L})(\d)`)
	hourMinutesRE      = regexp.MustCompile(`(?i)^(\d{1,2})\s*h\s*(\d{2})$`)
	digitsRE           = regexp.MustCompile(`\d+`)
)

func parseMediaInfoDuration(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	// MediaInfo JSON emits numeric seconds (e.g. "7215.040").
	if f, err := strconv.ParseFloat(raw, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		sec := int64(math.Round(f))
		if sec >= 30 && sec <= 86400*7 {
			return sec
		}
		return 0
	}
	if m := hmsColonDurationRE.FindStringSubmatch(raw); len(m) == 4 {
		h, _ := strconv.Atoi(m[1])
		mi, _ := strconv.Atoi(m[2])
		s, _ := strconv.Atoi(m[3])
		sec := int64(h*3600 + mi*60 + s)
		if sec >= 30 && sec <= 86400*7 {
			return sec
		}
		return 0
	}
	if m := hourMinutesRE.FindStringSubmatch(raw); m != nil {
		raw = m[1] + "h " + m[2] + "min"
	}
	// "1h42min" has no word boundary after its first unit.
	raw = gluedDurationRE.ReplaceAllString(raw, "$1 $2")
	matches := unitDurationRE.FindAllStringSubmatch(raw, -1)
	if len(matches) == 0 {
		return 0
	}
	var total int64
	for _, m := range matches {
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil || n < 0 {
			continue
		}
		unit := strings.ToLower(m[2])
		switch {
		case strings.HasPrefix(unit, "h") || strings.HasPrefix(unit, "std") || strings.HasPrefix(unit, "stu") || strings.HasPrefix(unit, "godz") || strings.HasPrefix(unit, "ч"):
			total += n * 3600
		case strings.HasPrefix(unit, "m") || strings.HasPrefix(unit, "мин"):
			total += n * 60
		case strings.HasPrefix(unit, "s") || strings.HasPrefix(unit, "сек"):
			total += n
		}
	}
	if total >= 30 && total <= 86400*7 {
		return total
	}
	return 0
}

func parseMediaInfoBitrate(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	// MediaInfo JSON emits integer bps (e.g. "12400000").
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if n >= 50_000 && n <= 500_000_000 {
			return n
		}
		return 0
	}
	m := bitrateValueRE.FindStringSubmatch(raw)
	if len(m) != 3 {
		return 0
	}
	numStr := strings.ReplaceAll(strings.ReplaceAll(m[1], " ", ""), "\u00a0", "")
	numStr = strings.ReplaceAll(numStr, ",", ".")
	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil || val <= 0 || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0
	}
	unit := strings.ToLower(m[2])
	var bps float64
	switch {
	case strings.HasPrefix(unit, "m") || strings.HasPrefix(unit, "м"):
		bps = val * 1_000_000
	case strings.HasPrefix(unit, "k") || strings.HasPrefix(unit, "к"):
		bps = val * 1_000
	default:
		bps = val
	}
	result := int64(math.Round(bps))
	if result >= 50_000 && result <= 500_000_000 {
		return result
	}
	return 0
}

func parseMediaInfoPixels(raw string) int {
	if raw == "" {
		return 0
	}
	// Strip thousands spaces ("3 840 pixels" -> "3840").
	cleaned := strings.ReplaceAll(strings.ReplaceAll(raw, " ", ""), "\u00a0", "")
	m := digitsRE.FindString(cleaned)
	if m == "" {
		return 0
	}
	n, _ := strconv.Atoi(m)
	return n
}

func resolutionFromDimensions(width, height int, interlaced bool) string {
	switch {
	case width >= 7600 || height >= 4300:
		return "4320p"
	case width >= 3800 || height >= 2100:
		return "2160p"
	case width >= 2500 || height >= 1400:
		return "1440p"
	case width >= 1900 || height >= 1070:
		if interlaced {
			return "1080i"
		}
		return "1080p"
	case width >= 1260 || height >= 700:
		return "720p"
	case height >= 540:
		return "576p"
	case height >= 440:
		return "480p"
	default:
		return ""
	}
}

func normalizeMediaInfoVideoCodec(format, commercial, codecID string) string {
	combined := strings.ToUpper(format + " " + commercial + " " + codecID)
	switch {
	case strings.Contains(combined, "HEVC") || strings.Contains(combined, "H.265") || strings.Contains(combined, "H265") || strings.Contains(combined, "X265"):
		return "HEVC"
	case strings.Contains(combined, "AV1") || strings.Contains(combined, "AV01"):
		return "AV1"
	case strings.Contains(combined, "AVC") || strings.Contains(combined, "H.264") || strings.Contains(combined, "H264") || strings.Contains(combined, "X264"):
		return "H264"
	case strings.Contains(combined, "VC-1") || strings.Contains(combined, "WVC1"):
		return "VC-1"
	case strings.Contains(combined, "MPEG VIDEO") || strings.Contains(combined, "MPEG-2") || strings.Contains(combined, "V_MPEG2"):
		return "MPEG-2"
	case strings.Contains(combined, "XVID") || strings.Contains(combined, "MPEG-4 VISUAL"):
		return "XVID"
	}
	return ""
}

func normalizeMediaInfoHDR(hdrFormat, hdrCompat, transfer, primaries string) string {
	combined := strings.ToUpper(hdrFormat + " " + hdrCompat)
	var tags []string
	add := func(tag string) {
		if !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	if strings.Contains(combined, "DOLBY VISION") {
		add("DV")
	}
	if strings.Contains(combined, "HDR10+") || strings.Contains(combined, "SMPTE ST 2094") {
		add("HDR10+")
	} else if strings.Contains(combined, "HDR10") || strings.Contains(combined, "SMPTE ST 2086") {
		add("HDR10")
	}
	transUpper := strings.ToUpper(transfer)
	primUpper := strings.ToUpper(primaries)
	if strings.Contains(combined, "HLG") || strings.Contains(transUpper, "HLG") {
		add("HLG")
	} else if len(tags) == 0 && strings.Contains(transUpper, "PQ") && strings.Contains(primUpper, "BT.2020") {
		add("HDR10")
	}
	return strings.Join(tags, " ")
}

func mergeHDRStrings(a, b string) string {
	var tags []string
	for _, part := range append(strings.Fields(a), strings.Fields(b)...) {
		if !slices.Contains(tags, part) {
			tags = append(tags, part)
		}
	}
	return strings.Join(tags, " ")
}

func normalizeMediaInfoAudioCodec(commercial, format, formatInfo, additional, codecID string) (string, int) {
	combined := strings.ToUpper(commercial + " " + format + " " + formatInfo + " " + additional + " " + codecID)
	hasAtmos := strings.Contains(combined, "ATMOS") || strings.Contains(combined, "JOC")
	switch {
	case strings.Contains(combined, "TRUEHD") || strings.Contains(combined, "MLP FBA"):
		if hasAtmos {
			return "TRUEHD ATMOS", 100
		}
		return "TRUEHD", 95
	case strings.Contains(combined, "DTS:X") || strings.Contains(combined, "DTS XLL X") || strings.Contains(combined, "XLL X"):
		return "DTS:X", 98
	case strings.Contains(combined, "DTS-HD MASTER") || strings.Contains(combined, "DTS XLL") || strings.Contains(combined, "XLL"):
		return "DTS-HD MA", 90
	case strings.Contains(combined, "DTS-HD HIGH") || strings.Contains(combined, "DTS XBR") || strings.Contains(combined, "XBR"):
		return "DTS-HD", 80
	case strings.Contains(combined, "E-AC-3") || strings.Contains(combined, "EAC3") || strings.Contains(combined, "DOLBY DIGITAL PLUS"):
		if hasAtmos {
			return "DDP ATMOS", 75
		}
		return "DDP", 70
	case strings.Contains(combined, "FLAC"):
		return "FLAC", 85
	case strings.Contains(combined, "PCM") || strings.Contains(combined, "LPCM"):
		return "PCM", 82
	case strings.Contains(combined, "DTS"):
		return "DTS", 65
	case strings.Contains(combined, "AC-3") || strings.Contains(combined, "AC3") || strings.Contains(combined, "DOLBY DIGITAL"):
		return "AC3", 60
	case strings.Contains(combined, "OPUS"):
		return "OPUS", 55
	case strings.Contains(combined, "AAC"):
		return "AAC", 50
	case strings.Contains(combined, "MPEG AUDIO") || strings.Contains(combined, "MP3"):
		return "MP3", 40
	}
	return "", -1
}

func normalizeMediaInfoChannels(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if m := bdInfoChanRE.FindStringSubmatch(raw); len(m) == 2 {
		return m[1]
	}
	m := digitsRE.FindString(raw)
	if m == "" {
		return ""
	}
	switch m {
	case "8":
		return "7.1"
	case "6":
		return "5.1"
	case "2":
		return "2.0"
	case "1":
		return "1.0"
	}
	return ""
}
