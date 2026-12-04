package connectors

import (
	"strings"
)

// --- Parser 1: MediaInfo JSON ---

func parseMediaInfoJSON(root map[string]any) (MediaInfoSummary, bool) {
	var tracksRaw []any
	if media, ok := root["media"].(map[string]any); ok {
		tracksRaw, _ = media["track"].([]any)
	} else {
		tracksRaw, _ = root["track"].([]any)
	}
	if len(tracksRaw) == 0 {
		return MediaInfoSummary{}, false
	}
	var sections []mediaInfoSection
	for _, entry := range tracksRaw {
		obj, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		typ := strings.ToLower(strings.TrimSpace(FieldString(obj["@type"])))
		kind := ""
		switch typ {
		case "general":
			kind = "general"
		case "video":
			kind = "video"
		case "audio":
			kind = "audio"
		case "text":
			kind = "text"
		default:
			continue
		}
		sec := mediaInfoSection{kind: kind, kv: map[string]string{}}
		for k, v := range obj {
			if k == "@type" || k == "extra" {
				continue
			}
			val := strings.TrimSpace(FieldString(v))
			if val == "" {
				continue
			}
			switch strings.ToLower(k) {
			case "language":
				sec.kv["language"] = val
			case "title":
				sec.kv["title"] = val
			case "forced":
				sec.kv["forced"] = val
			case "servicekind":
				sec.kv["service_kind"] = val
			case "format":
				sec.kv["format"] = val
			case "format_commercial_ifany", "format_commercial":
				sec.kv["commercial_name"] = val
			case "format_additionalfeatures":
				sec.kv["format_additional"] = val
			case "codecid":
				sec.kv["codec_id"] = val
			case "channels":
				sec.kv["channels"] = val
			case "duration":
				sec.kv["duration"] = val
			case "overallbitrate":
				sec.kv["overall_bitrate"] = val
			case "bitrate":
				sec.kv["bitrate"] = val
			case "width":
				sec.kv["width"] = val
			case "height":
				sec.kv["height"] = val
			case "scantype":
				sec.kv["scan_type"] = val
			case "hdr_format":
				sec.kv["hdr_format"] = val
			case "hdr_format_compatibility":
				sec.kv["hdr_compat"] = val
			case "transfer_characteristics":
				sec.kv["transfer"] = val
			case "colour_primaries", "color_primaries":
				sec.kv["primaries"] = val
			}
		}
		sections = append(sections, sec)
	}
	if len(sections) == 0 {
		return MediaInfoSummary{}, false
	}
	summary := buildSummaryFromSections(sections)
	return summary, !summary.empty()
}
