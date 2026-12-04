package connectors

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// --- Parser 2: Standard MediaInfo Text (multilingual) ---

type mediaInfoSection struct {
	kind string // general, video, audio, text
	kv   map[string]string
}

var sectionHeaderSuffixRE = regexp.MustCompile(`^(.*?)(?:\s*#?\s*\d+)?$`)

func classifyMediaInfoSectionHeader(line string) string {
	if line == "" || utf8.RuneCountInString(line) > 40 || strings.ContainsAny(line, ":;=[]/\\") {
		return ""
	}
	folded := foldMediaInfoToken(line)
	m := sectionHeaderSuffixRE.FindStringSubmatch(folded)
	if len(m) != 2 {
		return ""
	}
	base := strings.TrimSpace(m[1])
	switch base {
	case "general", "allgemein", "generale", "geral", "ogolne", "algemeen", "genel", "общее", "общие":
		return "general"
	case "video", "wideo", "видео":
		return "video"
	case "audio", "dzwiek", "аудио":
		return "audio"
	case "text", "texte", "texto", "testo", "tekst", "текст", "subtitle", "subtitles", "sous-titres", "sous titres", "untertitel", "sottotitoli", "subtitulos", "napisy":
		return "text"
	case "menu", "chapters", "chapitres", "kapitel", "capitulos", "capitoli", "меню", "other", "autres", "andere", "image", "images":
		return "stop"
	}
	return ""
}

func normalizeMediaInfoKey(raw string) string {
	folded := foldMediaInfoToken(raw)
	folded = strings.Join(strings.Fields(folded), " ")
	switch folded {
	case "language", "langue", "sprache", "idioma", "lingua", "jezyk", "taal", "язык":
		return "language"
	case "title", "titre", "titel", "titulo", "titolo", "tytul", "заголовок", "название":
		return "title"
	case "forced", "force", "erzwungen", "forzado", "forzato", "wymuszony", "принудительный":
		return "forced"
	case "service kind", "type de service", "serviceart":
		return "service_kind"
	case "format", "формат":
		return "format"
	case "commercial name", "nom commercial", "kommerzieller name", "nombre comercial", "nome commerciale", "коммерческое название":
		return "commercial_name"
	case "format/info", "format info", "format/url":
		return "format_info"
	case "format settings", "parametres du format":
		return "format_settings"
	case "codec id", "identifiant du codec", "codec-id", "идентификатор кодека":
		return "codec_id"
	case "channel(s)", "channels", "channel", "canaux", "kanal", "kanale", "canales", "canali", "kanaly", "каналы":
		return "channels"
	case "duration", "duree", "dauer", "duracion", "durata", "czas trwania", "продолжительность":
		return "duration"
	case "overall bit rate", "debit global moyen", "debit global", "gesamte bitrate", "tasa de bits general", "bitrate totale", "calkowita przeplywnosc", "общий поток":
		return "overall_bitrate"
	case "bit rate", "debit", "bitrate", "tasa de bits", "битрейт":
		return "bitrate"
	case "width", "largeur", "breite", "ancho", "larghezza", "szerokosc", "ширина":
		return "width"
	case "height", "hauteur", "hohe", "alto", "altezza", "wysokosc", "высота":
		return "height"
	case "scan type", "type de balayage", "scantyp", "tipo de exploracion", "tipo di scansione":
		return "scan_type"
	case "hdr format", "format hdr", "hdr-format":
		return "hdr_format"
	case "transfer characteristics", "caracteristiques de transfert", "transfer-eigenschaften":
		return "transfer"
	case "colour primaries", "color primaries", "coordonnees de chromaticite", "primaries":
		return "primaries"
	case "complete name", "nom complet", "vollstandiger name", "nombre completo", "id", "unique id", "identifiant unique", "format version", "format profile", "file size", "taille du fichier":
		return "marker"
	}
	return ""
}

func parseMediaInfoText(text string) (MediaInfoSummary, bool) {
	lines := strings.Split(text, "\n")
	var sections []mediaInfoSection
	var current *mediaInfoSection
	stopped := false
	knownKVCount := 0
	hasTechSection := false

	flush := func() {
		if current != nil && len(current.kv) > 0 {
			sections = append(sections, *current)
		}
		current = nil
	}

	for _, rawLine := range lines {
		line := trimNFOLine(rawLine)
		if line == "" {
			continue
		}
		if kind := classifyMediaInfoSectionHeader(line); kind != "" {
			flush()
			if kind == "stop" {
				stopped = true
				continue
			}
			stopped = false
			if kind == "video" || kind == "audio" || kind == "text" {
				hasTechSection = true
			}
			current = &mediaInfoSection{kind: kind, kv: map[string]string{}}
			continue
		}
		if stopped || current == nil {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 || utf8.RuneCountInString(line[:colon]) > 48 {
			continue
		}
		key := normalizeMediaInfoKey(line[:colon])
		if key == "" {
			continue
		}
		val := strings.TrimSpace(line[colon+1:])
		if val == "" {
			continue
		}
		knownKVCount++
		if key == "marker" {
			continue
		}
		if _, exists := current.kv[key]; !exists {
			current.kv[key] = val
		}
	}
	flush()

	if len(sections) == 0 || knownKVCount < 2 || (!hasTechSection && knownKVCount < 3) {
		return MediaInfoSummary{}, false
	}
	summary := buildSummaryFromSections(sections)
	return summary, !summary.empty()
}

func buildSummaryFromSections(sections []mediaInfoSection) MediaInfoSummary {
	var summary MediaInfoSummary
	bestAudioRank := -1

	for _, sec := range sections {
		switch sec.kind {
		case "general":
			if summary.DurationSeconds == 0 {
				summary.DurationSeconds = parseMediaInfoDuration(sec.kv["duration"])
			}
			if summary.BitrateBPS == 0 {
				summary.BitrateBPS = parseMediaInfoBitrate(sec.kv["overall_bitrate"])
			}
		case "video":
			if summary.DurationSeconds == 0 {
				summary.DurationSeconds = parseMediaInfoDuration(sec.kv["duration"])
			}
			if summary.Resolution == "" {
				w := parseMediaInfoPixels(sec.kv["width"])
				h := parseMediaInfoPixels(sec.kv["height"])
				interlaced := strings.Contains(strings.ToLower(sec.kv["scan_type"]), "interlac")
				summary.Resolution = resolutionFromDimensions(w, h, interlaced)
			}
			if summary.VideoCodec == "" {
				summary.VideoCodec = normalizeMediaInfoVideoCodec(sec.kv["format"], sec.kv["commercial_name"], sec.kv["codec_id"])
			}
			if hdr := normalizeMediaInfoHDR(sec.kv["hdr_format"], sec.kv["hdr_compat"], sec.kv["transfer"], sec.kv["primaries"]); hdr != "" {
				if summary.HDR == "" {
					summary.HDR = hdr
				} else if !strings.Contains(summary.HDR, hdr) {
					summary.HDR = mergeHDRStrings(summary.HDR, hdr)
				}
			}
		case "audio":
			if isCommentaryTrack(sec.kv["title"], sec.kv["service_kind"]) {
				continue
			}
			langCode := parseMediaInfoTrackLanguage(sec.kv["language"], sec.kv["title"])
			if langCode != "" && len(summary.AudioLanguages) < maxMediaInfoLanguages && !slices.Contains(summary.AudioLanguages, langCode) {
				summary.AudioLanguages = append(summary.AudioLanguages, langCode)
			}
			codec, rank := normalizeMediaInfoAudioCodec(sec.kv["commercial_name"], sec.kv["format"], sec.kv["format_info"], sec.kv["format_additional"], sec.kv["codec_id"])
			channels := normalizeMediaInfoChannels(sec.kv["channels"])
			if codec != "" && rank > bestAudioRank {
				bestAudioRank = rank
				summary.AudioCodec = codec
				if channels != "" {
					summary.AudioChannels = channels
				}
			} else if summary.AudioChannels == "" && channels != "" {
				summary.AudioChannels = channels
			}
		case "text":
			if isForcedSubtitleTrack(sec.kv["forced"], sec.kv["title"]) {
				continue
			}
			langCode := parseMediaInfoTrackLanguage(sec.kv["language"], sec.kv["title"])
			if langCode != "" && len(summary.SubtitleLanguages) < maxMediaInfoLanguages && !slices.Contains(summary.SubtitleLanguages, langCode) {
				summary.SubtitleLanguages = append(summary.SubtitleLanguages, langCode)
			}
		}
	}
	return summary
}
