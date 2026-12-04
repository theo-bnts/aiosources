package connectors

import (
	"encoding/base64"
	"encoding/json"
	"html"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	maxMediaInfoInputBytes = 256 * 1024
	maxMediaInfoLanguages  = 16
)

// MediaInfoSummary holds verified technical and language facts extracted from
// an already-received MediaInfo, BDInfo, or structured NFO payload.
type MediaInfoSummary struct {
	AudioLanguages    []string
	SubtitleLanguages []string
	DurationSeconds   int64
	BitrateBPS        int64
	Resolution        string
	VideoCodec        string
	AudioCodec        string
	AudioChannels     string
	HDR               string
}

func (s MediaInfoSummary) empty() bool {
	return len(s.AudioLanguages) == 0 && len(s.SubtitleLanguages) == 0 &&
		s.DurationSeconds == 0 && s.BitrateBPS == 0 &&
		s.Resolution == "" && s.VideoCodec == "" &&
		s.AudioCodec == "" && s.AudioChannels == "" && s.HDR == ""
}

// supplementMediaInfo opportunistically extracts structured audio/subtitle
// languages and technical facts from MediaInfo/BDInfo/NFO payloads already
// present on mapped fields. It never mutates nested source containers and
// never overwrites non-empty fields already mapped from the source.
func supplementMediaInfo(fields map[string]any) {
	if len(fields) == 0 {
		return
	}
	candidates := collectMediaInfoCandidates(fields)
	if len(candidates) == 0 {
		return
	}
	var merged MediaInfoSummary
	for _, cand := range candidates {
		parsed := parseMediaInfoCandidate(cand)
		mergeMediaInfoSummary(&merged, parsed)
	}
	if merged.empty() {
		return
	}
	if isFieldMissingOrEmpty(fields["audiolangs"]) && len(merged.AudioLanguages) > 0 {
		fields["audiolangs"] = merged.AudioLanguages
	}
	if isFieldMissingOrEmpty(fields["sublangs"]) && len(merged.SubtitleLanguages) > 0 {
		fields["sublangs"] = merged.SubtitleLanguages
	}
	if isFieldMissingOrEmpty(fields["duration"]) && merged.DurationSeconds > 0 {
		fields["duration"] = merged.DurationSeconds
	}
	if isFieldMissingOrEmpty(fields["bitrate"]) && merged.BitrateBPS > 0 {
		fields["bitrate"] = merged.BitrateBPS
	}
	if isFieldMissingOrEmpty(fields["resolution"]) && merged.Resolution != "" {
		fields["resolution"] = merged.Resolution
	}
	if isFieldMissingOrEmpty(fields["video_codec"]) && isFieldMissingOrEmpty(fields["codec"]) && merged.VideoCodec != "" {
		fields["video_codec"] = merged.VideoCodec
	}
	if isFieldMissingOrEmpty(fields["audio_codec"]) && merged.AudioCodec != "" {
		fields["audio_codec"] = merged.AudioCodec
	}
	if isFieldMissingOrEmpty(fields["audio_channels"]) && merged.AudioChannels != "" {
		fields["audio_channels"] = merged.AudioChannels
	}
	if isFieldMissingOrEmpty(fields["hdr"]) && merged.HDR != "" {
		fields["hdr"] = merged.HDR
	}
}

func mergeMediaInfoSummary(dst *MediaInfoSummary, src MediaInfoSummary) {
	for _, code := range src.AudioLanguages {
		if len(dst.AudioLanguages) < maxMediaInfoLanguages && !slices.Contains(dst.AudioLanguages, code) {
			dst.AudioLanguages = append(dst.AudioLanguages, code)
		}
	}
	for _, code := range src.SubtitleLanguages {
		if len(dst.SubtitleLanguages) < maxMediaInfoLanguages && !slices.Contains(dst.SubtitleLanguages, code) {
			dst.SubtitleLanguages = append(dst.SubtitleLanguages, code)
		}
	}
	if dst.DurationSeconds == 0 && src.DurationSeconds > 0 {
		dst.DurationSeconds = src.DurationSeconds
	}
	if dst.BitrateBPS == 0 && src.BitrateBPS > 0 {
		dst.BitrateBPS = src.BitrateBPS
	}
	if dst.Resolution == "" && src.Resolution != "" {
		dst.Resolution = src.Resolution
	}
	if dst.VideoCodec == "" && src.VideoCodec != "" {
		dst.VideoCodec = src.VideoCodec
	}
	if dst.AudioCodec == "" && src.AudioCodec != "" {
		dst.AudioCodec = src.AudioCodec
	}
	if dst.AudioChannels == "" && src.AudioChannels != "" {
		dst.AudioChannels = src.AudioChannels
	}
	if dst.HDR == "" && src.HDR != "" {
		dst.HDR = src.HDR
	}
}

func isFieldMissingOrEmpty(value any) bool {
	if value == nil {
		return true
	}
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v) == ""
	case []string:
		return len(v) == 0
	case []any:
		return len(v) == 0
	case json.Number:
		s := strings.TrimSpace(string(v))
		return s == "" || s == "0"
	case int:
		return v == 0
	case int64:
		return v == 0
	case float64:
		return v == 0
	}
	return false
}

type mediaInfoCandidate struct {
	text       string
	jsonObj    map[string]any
	strictOnly bool // true for description: accept only explicit MediaInfo/BDInfo blocks
}

var mediaInfoFieldKeys = []string{
	"mediainfo", "media_info", "bdinfo", "bd_info",
	"nfoContent", "nfo_content", "nfo",
}

func collectMediaInfoCandidates(fields map[string]any) []mediaInfoCandidate {
	var out []mediaInfoCandidate
	add := func(value any, strictOnly bool) {
		if value == nil {
			return
		}
		text, obj := decodeMediaInfoInput(value)
		if text != "" || obj != nil {
			out = append(out, mediaInfoCandidate{text: text, jsonObj: obj, strictOnly: strictOnly})
		}
	}
	for _, key := range mediaInfoFieldKeys {
		add(fields[key], false)
	}
	if meta, ok := fields["metadata"].(map[string]any); ok {
		for _, key := range mediaInfoFieldKeys {
			add(meta[key], false)
		}
	}
	switch attrs := fields["attributes"].(type) {
	case map[string]any:
		for _, key := range mediaInfoFieldKeys {
			add(attrs[key], false)
		}
		if desc, ok := attrs["description"]; ok {
			add(desc, true)
		}
	case map[string][]string:
		for _, key := range mediaInfoFieldKeys {
			if vals := attrs[key]; len(vals) > 0 {
				add(vals[0], false)
			}
		}
		if vals := attrs["description"]; len(vals) > 0 {
			add(vals[0], true)
		}
	case map[string]string:
		for _, key := range mediaInfoFieldKeys {
			if val := attrs[key]; val != "" {
				add(val, false)
			}
		}
		if val := attrs["description"]; val != "" {
			add(val, true)
		}
	}
	if desc, ok := fields["description"]; ok {
		add(desc, true)
	}
	return out
}

func decodeMediaInfoInput(value any) (string, map[string]any) {
	switch v := value.(type) {
	case string:
		text := sanitizeMediaInfoString(v)
		if text == "" {
			return "", nil
		}
		trimmed := strings.TrimSpace(text)
		if strings.HasPrefix(trimmed, "{") && strings.Contains(trimmed, `"track"`) {
			var obj map[string]any
			if err := decodeJSON([]byte(trimmed), &obj); err == nil {
				return text, obj
			}
		}
		return text, nil
	case map[string]any:
		if enc, _ := v["encoding"].(string); enc == "base64" {
			if data, ok := v["data"].(string); ok && len(data) <= maxMediaInfoInputBytes*2 {
				if raw, err := base64.StdEncoding.DecodeString(data); err == nil {
					return sanitizeMediaInfoString(string(raw)), nil
				}
			}
			return "", nil
		}
		if _, hasMedia := v["media"]; hasMedia {
			return "", v
		}
		if _, hasTrack := v["track"]; hasTrack {
			return "", v
		}
		return "", nil
	case []string:
		for _, item := range v {
			if text, obj := decodeMediaInfoInput(item); text != "" || obj != nil {
				return text, obj
			}
		}
	case []any:
		for _, item := range v {
			if text, obj := decodeMediaInfoInput(item); text != "" || obj != nil {
				return text, obj
			}
		}
	}
	return "", nil
}

func sanitizeMediaInfoString(s string) string {
	if len(s) > maxMediaInfoInputBytes {
		s = s[:maxMediaInfoInputBytes]
		for !utf8.ValidString(s) && len(s) > 0 {
			s = s[:len(s)-1]
		}
	}
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "")
	}
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return s
}

func parseMediaInfoCandidate(c mediaInfoCandidate) MediaInfoSummary {
	if c.jsonObj != nil {
		if parsed, ok := parseMediaInfoJSON(c.jsonObj); ok {
			return parsed
		}
	}
	if c.text == "" {
		return MediaInfoSummary{}
	}
	return ParseMediaInfo(c.text, c.strictOnly)
}

// ParseMediaInfo parses a MediaInfo, BDInfo, or (when strictOnly is false)
// structured key-value NFO text block into normalized language and technical
// metadata. Free-form prose is ignored to avoid false positives.
func ParseMediaInfo(raw string, strictOnly bool) MediaInfoSummary {
	cleaned := cleanMediaInfoText(raw)
	if cleaned == "" {
		return MediaInfoSummary{}
	}
	if summary, ok := parseMediaInfoText(cleaned); ok {
		return summary
	}
	if summary, ok := parseBDInfoText(cleaned); ok {
		return summary
	}
	if !strictOnly {
		if summary, ok := parseStructuredNFO(cleaned); ok {
			return summary
		}
	}
	return MediaInfoSummary{}
}

var (
	bbcodeBlockStripRE  = regexp.MustCompile(`(?i)\[/?(?:code|spoiler(?:=[^\]]*)?|pre|quote(?:=[^\]]*)?|center|left|right|hide(?:=[^\]]*)?|mediainfo|nfo)\]`)
	bbcodeInlineStripRE = regexp.MustCompile(`(?i)\[/?(?:b|i|u|s|color(?:=[^\]]*)?|font(?:=[^\]]*)?|size(?:=[^\]]*)?)\]`)
	htmlBreakRE         = regexp.MustCompile(`(?i)<(?:br\s*/?|/(?:p|div|tr|li|h[1-6]))>`)
	htmlTagStripRE      = regexp.MustCompile(`<[^>]{1,120}>`)
	ansiEscapeRE        = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	markdownFenceRE     = regexp.MustCompile("(?m)^[ \t]*```[A-Za-z0-9_-]*[ \t]*$")
	mediaInfoBoxBorder  = "│║┌┐└┘├┤┬┴┼─═█▀▄▌▐░▒▓|"
)

func cleanMediaInfoText(raw string) string {
	s := raw
	if strings.IndexByte(s, '\r') >= 0 {
		s = strings.ReplaceAll(s, "\r\n", "\n")
		s = strings.ReplaceAll(s, "\r", "\n")
	}
	if strings.IndexByte(s, '\x1b') >= 0 {
		s = ansiEscapeRE.ReplaceAllString(s, "")
	}
	if strings.IndexByte(s, '[') >= 0 {
		s = bbcodeBlockStripRE.ReplaceAllString(s, "\n")
		s = bbcodeInlineStripRE.ReplaceAllString(s, "")
	}
	if strings.IndexByte(s, '<') >= 0 {
		s = htmlBreakRE.ReplaceAllString(s, "\n")
		s = htmlTagStripRE.ReplaceAllString(s, "")
	}
	if strings.IndexByte(s, '&') >= 0 {
		s = html.UnescapeString(s)
	}
	if strings.Contains(s, "```") {
		s = markdownFenceRE.ReplaceAllString(s, "")
	}
	if strings.Contains(s, "\u00a0") {
		s = strings.ReplaceAll(s, "\u00a0", " ")
	}
	return s
}

func trimNFOLine(line string) string {
	line = strings.TrimSpace(line)
	line = strings.TrimLeft(line, mediaInfoBoxBorder)
	line = strings.TrimRight(line, mediaInfoBoxBorder)
	return strings.TrimSpace(line)
}
