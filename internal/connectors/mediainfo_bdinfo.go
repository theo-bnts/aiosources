package connectors

import (
	"regexp"
	"slices"
	"strings"
)

// --- Parser 3: BDInfo Text ---

var (
	bdInfoHeaderRE = regexp.MustCompile(`(?i)\b(?:DISC INFO|PLAYLIST REPORT|QUICK SUMMARY)\s*:`)
	bdInfoAudioRE  = regexp.MustCompile(`(?i)(?:DTS(?:-HD)?\s*(?:Master|High-?Res|Express)?\s*Audio|DTS:X\s*Master\s*Audio|Dolby\s+(?:TrueHD(?:/Atmos)?|Digital(?:\s+Plus(?:/Atmos)?|\s+EX)?)\s*Audio|LPCM\s*Audio|AC3\s+Embedded|FLAC\s+Audio|MPEG\s+Audio)\s+([A-Za-zÀ-ÿ][A-Za-zÀ-ÿ\s()/,-]{1,36}?)\s+(\d[\d.,]*\s*kbps|\d+\.\d+\b)`)
	bdInfoSubRE    = regexp.MustCompile(`(?i)(?:Presentation\s+Graphics|Text)\s+([A-Za-zÀ-ÿ][A-Za-zÀ-ÿ\s()/,-]{1,36}?)(?:\s+(?:\d[\d.,]*\s*kbps|\d+\.\d+\s*%)|$)`)
	bdInfoResRE    = regexp.MustCompile(`(?i)\b(2160p|1080[pi]|720p|576[pi]|480[pi])\b`)
	bdInfoChanRE   = regexp.MustCompile(`\b([1257]\.[01])\b`)
)

var bdInfoFallbackRE = regexp.MustCompile(`(?i)MPEG-H HEVC|MPEG-4 AVC|DTS-HD|DOLBY TRUEHD|PRESENTATION GRAPHICS`)

func parseBDInfoText(text string) (MediaInfoSummary, bool) {
	isBDInfo := bdInfoHeaderRE.MatchString(text)
	if !isBDInfo && bdInfoFallbackRE.MatchString(text) {
		upper := strings.ToUpper(text)
		isBDInfo = strings.Contains(upper, "VIDEO:") && strings.Contains(upper, "AUDIO:")
	}
	if !isBDInfo {
		return MediaInfoSummary{}, false
	}

	var summary MediaInfoSummary
	section := ""
	bestAudioRank := -1

	handleVideoLine := func(line, upper string) {
		if summary.VideoCodec == "" {
			switch {
			case strings.Contains(upper, "HEVC") || strings.Contains(upper, "H.265"):
				summary.VideoCodec = "HEVC"
			case strings.Contains(upper, "AVC") || strings.Contains(upper, "H.264"):
				summary.VideoCodec = "H264"
			case strings.Contains(upper, "VC-1"):
				summary.VideoCodec = "VC-1"
			case strings.Contains(upper, "MPEG-2"):
				summary.VideoCodec = "MPEG-2"
			}
		}
		if summary.Resolution == "" {
			if m := bdInfoResRE.FindStringSubmatch(line); len(m) == 2 {
				summary.Resolution = strings.ToLower(m[1])
			}
		}
		if hdr := normalizeMediaInfoHDR(line, "", "", ""); hdr != "" {
			if summary.HDR == "" {
				summary.HDR = hdr
			} else if !strings.Contains(summary.HDR, hdr) {
				summary.HDR = mergeHDRStrings(summary.HDR, hdr)
			}
		}
	}

	handleAudioCodec := func(line string) {
		codec, rank := normalizeMediaInfoAudioCodec(line, line, "", "", "")
		ch := ""
		if cm := bdInfoChanRE.FindStringSubmatch(line); len(cm) == 2 {
			ch = cm[1]
		}
		if codec != "" && rank > bestAudioRank {
			bestAudioRank = rank
			summary.AudioCodec = codec
			if ch != "" {
				summary.AudioChannels = ch
			}
		}
	}

	for _, rawLine := range strings.Split(text, "\n") {
		line := trimNFOLine(rawLine)
		if line == "" {
			continue
		}
		upper := strings.ToUpper(line)
		switch {
		case upper == "VIDEO:":
			section = "video"
			continue
		case strings.HasPrefix(upper, "VIDEO:"):
			rest := strings.TrimSpace(line[len("VIDEO:"):])
			handleVideoLine(rest, strings.ToUpper(rest))
			continue
		case upper == "AUDIO:" || upper == "AUDIO TRACKS:":
			section = "audio"
			continue
		case strings.HasPrefix(upper, "AUDIO:"):
			rest := strings.TrimSpace(line[len("AUDIO:"):])
			if !isCommentaryTrack(rest, "") {
				parts := strings.Split(rest, "/")
				if len(parts) > 0 {
					if code := lookupMediaInfoLanguage(strings.TrimSpace(parts[0])); code != "" && len(summary.AudioLanguages) < maxMediaInfoLanguages && !slices.Contains(summary.AudioLanguages, code) {
						summary.AudioLanguages = append(summary.AudioLanguages, code)
					}
				}
				handleAudioCodec(rest)
			}
			continue
		case upper == "SUBTITLES:" || upper == "SUBTITLE:":
			section = "subtitles"
			continue
		case strings.HasPrefix(upper, "SUBTITLE:") || strings.HasPrefix(upper, "SUBTITLES:"):
			colon := strings.IndexByte(line, ':')
			rest := strings.TrimSpace(line[colon+1:])
			if !isForcedSubtitleTrack("", rest) {
				parts := strings.Split(rest, "/")
				if len(parts) > 0 {
					if code := lookupMediaInfoLanguage(strings.TrimSpace(parts[0])); code != "" && len(summary.SubtitleLanguages) < maxMediaInfoLanguages && !slices.Contains(summary.SubtitleLanguages, code) {
						summary.SubtitleLanguages = append(summary.SubtitleLanguages, code)
					}
				}
			}
			continue
		case upper == "FILES:" || upper == "CHAPTERS:" || upper == "STREAM DIAGNOSTICS:":
			section = "stop"
			continue
		}

		if strings.HasPrefix(upper, "LENGTH:") {
			if d := parseMediaInfoDuration(strings.TrimSpace(line[len("LENGTH:"):])); d > 0 && summary.DurationSeconds == 0 {
				summary.DurationSeconds = d
			}
			continue
		}
		if strings.HasPrefix(upper, "TOTAL BITRATE:") {
			if b := parseMediaInfoBitrate(strings.TrimSpace(line[len("TOTAL BITRATE:"):])); b > 0 && summary.BitrateBPS == 0 {
				summary.BitrateBPS = b
			}
			continue
		}

		switch section {
		case "video":
			handleVideoLine(line, upper)
		case "audio":
			if isCommentaryTrack(line, "") {
				continue
			}
			if m := bdInfoAudioRE.FindStringSubmatch(line); len(m) == 3 {
				if code := lookupMediaInfoLanguage(m[1]); code != "" && len(summary.AudioLanguages) < maxMediaInfoLanguages && !slices.Contains(summary.AudioLanguages, code) {
					summary.AudioLanguages = append(summary.AudioLanguages, code)
				}
				handleAudioCodec(line)
			}
		case "subtitles":
			if isForcedSubtitleTrack("", line) {
				continue
			}
			if m := bdInfoSubRE.FindStringSubmatch(line); len(m) == 2 {
				if code := lookupMediaInfoLanguage(m[1]); code != "" && len(summary.SubtitleLanguages) < maxMediaInfoLanguages && !slices.Contains(summary.SubtitleLanguages, code) {
					summary.SubtitleLanguages = append(summary.SubtitleLanguages, code)
				}
			}
		}
	}
	return summary, !summary.empty()
}
