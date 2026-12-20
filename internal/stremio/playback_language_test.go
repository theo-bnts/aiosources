package stremio

import (
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

func TestPlaybackPresentationReadsSelectedFilenameLanguages(t *testing.T) {
	rec := model.AIORecord{
		Provider: "source",
		Hash:     strings.Repeat("b", 40),
		Size:     20_000_000_000,
		Title:    "Example.Series.S01.COMPLETE.1080p.WEB-DL",
	}
	base := BaseStream(rec, release.Resource{Type: "series"}, "Example")
	cached := true
	stream := PlaybackStream(base, rec, "alldebrid", &cached, &model.AIOFile{
		Path: "Example.Series.S01/Example.Series.S01E01.MULTi.VFF.VOSTFR.1080p.WEB-DL.mkv",
		Size: 2_000_000_000,
	}, "https://files.example/ep1")
	if !strings.Contains(stream.Name, "French") || !strings.Contains(stream.Name, "🇫🇷") || !strings.Contains(stream.Name, "French subtitles") {
		t.Fatalf("selected file languages/subtitles not reflected in presentation: %q", stream.Name)
	}
}
