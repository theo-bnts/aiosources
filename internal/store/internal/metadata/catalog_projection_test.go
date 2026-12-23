package metadata

import (
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestOnlyDecisionFieldsWithdrawCatalogMatches(t *testing.T) {
	base := model.AIOWork{
		DisplayTitle: "Example", Titles: []string{"Example", "Example Alias"}, Years: []int{2024},
		Game:     model.GameInformation{Platforms: []model.GamePlatform{{Slug: "synthbox"}}},
		Music:    model.MusicInformation{ArtistCredit: "Example Artist", TrackCounts: []int{10}, Barcodes: []string{"0123456789012"}},
		Software: model.SoftwareInformation{Vendor: "Example", LatestVersion: "1.0", Platforms: []string{"windows"}},
	}
	for name, test := range map[string]struct {
		signature func(model.AIOWork) string
		cosmetic  func(*model.AIOWork)
		decisive  []func(*model.AIOWork)
	}{
		"game": {gameSignature,
			func(w *model.AIOWork) { w.Game.Edition, w.PosterPath = "Gold", "new" },
			[]func(*model.AIOWork){func(w *model.AIOWork) { w.Game.Platforms = []model.GamePlatform{{Slug: "synthstation"}} }}},
		"music": {musicSignature,
			func(w *model.AIOWork) {
				w.Music.Labels, w.Music.Formats, w.Music.Languages = []string{"Orbit"}, []string{"CD"}, []string{"en"}
				w.Music.HasCover, w.PosterPath = true, "new"
			},
			[]func(*model.AIOWork){
				func(w *model.AIOWork) { w.Music.ArtistCredit = "Another Artist" },
				func(w *model.AIOWork) { w.Music.TrackCounts = []int{12} },
				func(w *model.AIOWork) { w.Music.Barcodes = nil },
				func(w *model.AIOWork) { w.DisplayTitle = "Example Alias" },
			}},
		"software": {softwareSignature,
			func(w *model.AIOWork) {
				w.Software.LatestVersion, w.Software.Description, w.Software.License = "1.1", "New text", "MIT"
				w.Software.IconRef, w.Software.HasIcon, w.PosterPath = "new", true, "new"
			},
			[]func(*model.AIOWork){
				func(w *model.AIOWork) { w.Software.Vendor = "Another" },
				func(w *model.AIOWork) { w.Software.Platforms = []string{"macos"} },
				func(w *model.AIOWork) { w.Software.WinGetID = "Example.Example" },
				func(w *model.AIOWork) { w.DisplayTitle = "Example Alias" },
			}},
	} {
		w := base
		test.cosmetic(&w)
		if test.signature(w) != test.signature(base) {
			t.Error(name, "withdraws matches for a detail that no decision reads")
		}
		for i, change := range test.decisive {
			w := base
			if change(&w); test.signature(w) == test.signature(base) {
				t.Error(name, "keeps matches after decisive change", i)
			}
		}
	}
}
