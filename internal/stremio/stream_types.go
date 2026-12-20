package stremio

import (
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

type Stream struct {
	Name     string   `json:"name"`
	Title    string   `json:"description"`
	InfoHash string   `json:"infoHash,omitempty"`
	URL      string   `json:"url,omitempty"`
	Sources  []string `json:"sources,omitempty"`
	Hints    Behavior `json:"behaviorHints"`
}
type Behavior struct {
	BingeGroup  string  `json:"bingeGroup,omitempty"`
	Size        int64   `json:"videoSize,omitempty"`
	Filename    string  `json:"filename,omitempty"`
	NotWebReady bool    `json:"notWebReady,omitempty"`
	FolderName  string  `json:"folderName,omitempty"`
	FolderSize  int64   `json:"folderSize,omitempty"`
	Indexer     string  `json:"indexer,omitempty"`
	Service     string  `json:"service,omitempty"`
	Cached      *bool   `json:"cached,omitempty"`
	PublishDate string  `json:"publishDate,omitempty"`
	Duration    float64 `json:"duration,omitempty"`
}

func quality(title string) string {
	upper := strings.ToUpper(title)
	out := []string{}
	for _, v := range []string{"2160P", "1080P", "720P", "480P", "WEB-DL", "WEBRIP", "BLURAY", "REMUX", "HEVC", "X265", "H264", "X264", "AV1", "HDR", "DOLBY VISION"} {
		if strings.Contains(upper, v) {
			out = append(out, v)
		}
	}
	return strings.Join(out, " ")
}

func RawStream(rec model.AIORecord, r release.Resource, sourceName string) Stream {
	if strings.TrimSpace(sourceName) == "" {
		sourceName = rec.Provider
	}
	q := quality(rec.Title)
	languages := release.Languages(rec)
	hints := ReleaseBehavior(rec, sourceName)
	hints.BingeGroup = streamBingeGroup(rec, r, q, languages)
	hints.NotWebReady = true
	return Stream{InfoHash: rec.Hash, Hints: hints}
}

func BaseStream(rec model.AIORecord, r release.Resource, sourceName string) Stream {
	return FormatStream(RawStream(rec, r, sourceName), rec)
}
