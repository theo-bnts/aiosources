package aiosources

import (
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
	"github.com/theo-bnts/aiosources/internal/stremio"
)

func TestPropagatedLanguagesIntegrateWithFilteringAndPresentation(t *testing.T) {
	rec := model.AIORecord{
		Provider:                    "source_a",
		SourceID:                    "1",
		Title:                       "Example.Film.2024.1080p.BluRay.x264-GRP",
		Hash:                        strings.Repeat("c", 40),
		Size:                        8_431_912_347,
		PropagatedLanguages:         []string{"fr", "en", "multi"},
		PropagatedSubtitleLanguages: []string{"fr"},
	}
	if !AllowsLanguage(rec, model.StreamPreferences{Language: "fr", Mode: "preferred"}) {
		t.Fatalf("expected strict preferred French filter to accept propagated French audio")
	}
	if AllowsLanguage(rec, model.StreamPreferences{Language: "de", Mode: "preferred"}) {
		t.Fatalf("expected strict preferred German filter to reject French/English release")
	}
	stream := stremio.FormatStream(stremio.RawStream(rec, release.Resource{Type: "movie"}, "Source A"), rec)
	if !strings.Contains(stream.Name, "French") || !strings.Contains(stream.Name, "🇫🇷") || !strings.Contains(stream.Name, "French subtitles") {
		t.Fatalf("propagated languages not reflected in stream presentation: %q", stream.Name)
	}
	// Native evidence must remain empty so recomputation cannot feed back into itself.
	nativeAudio, nativeSubs := release.NativeLanguageEvidence(rec)
	if len(nativeAudio) != 0 || len(nativeSubs) != 0 {
		t.Fatalf("native evidence leaked propagated languages: audio=%v subs=%v", nativeAudio, nativeSubs)
	}
}
