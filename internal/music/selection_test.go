package music

import (
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestMusicSelectionKeyChangesOnlyOnMeaningfulFilterChanges(t *testing.T) {
	base := model.AIOConfig{
		MusicBrainzOfficialOnly:  true,
		MusicBrainzExcludeSpoken: true,
		MusicBrainzIncludeCovers: true,
		MusicBrainzTypes:         []string{"album", "ep", "single"},
		MusicBrainzLanguages:     []string{"en", "fr"},
	}
	reordered := base
	reordered.MusicBrainzTypes = []string{"Single", "ALBUM", "ep"}
	reordered.MusicBrainzLanguages = []string{"FR", "eng"}
	if SelectionFromConfig(base).Key() != SelectionFromConfig(reordered).Key() {
		t.Fatalf("reordered filters produced different keys: %q vs %q", SelectionFromConfig(base).Key(), SelectionFromConfig(reordered).Key())
	}

	noCovers := base
	noCovers.MusicBrainzIncludeCovers = false
	if SelectionFromConfig(base).Key() == SelectionFromConfig(noCovers).Key() {
		t.Fatal("toggling cover import kept the same selection key")
	}

	withSpoken := base
	withSpoken.MusicBrainzExcludeSpoken = false
	if SelectionFromConfig(base).Key() == SelectionFromConfig(withSpoken).Key() {
		t.Fatal("toggling spokenword exclusion kept the same selection key")
	}
}

// The language filter excludes them, as its help says.
func TestMusicWithoutWordsOrWithSeveralLanguagesHasNoFilterLanguage(t *testing.T) {
	for _, code := range []string{"zxx", "mul", "und", ""} {
		if got := NormalizeLanguage("", code); got != "" {
			t.Errorf("%q gave the language %q", code, got)
		}
	}
}
