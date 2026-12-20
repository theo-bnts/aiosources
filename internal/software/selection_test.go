package software

import (
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestSoftwareSelectionKeyChangesOnlyOnMeaningfulFilterChanges(t *testing.T) {
	base := model.AIOConfig{
		SoftwareIncludeNVD:     true,
		SoftwareExcludePlugins: true,
		SoftwareIncludeOS:      false,
		SoftwareIncludeIcons:   true,
		SoftwarePlatforms:      []string{"windows", "macos", "linux", "android", "ios"},
	}
	reordered := base
	reordered.SoftwarePlatforms = []string{"iOS", "LINUX", "windows", "Android", "macOS"}
	if SelectionFromConfig(base).Key() != SelectionFromConfig(reordered).Key() {
		t.Fatalf("reordered platforms produced different keys: %q vs %q", SelectionFromConfig(base).Key(), SelectionFromConfig(reordered).Key())
	}

	noIcons := base
	noIcons.SoftwareIncludeIcons = false
	if SelectionFromConfig(base).Key() == SelectionFromConfig(noIcons).Key() {
		t.Fatal("toggling icons index kept the same selection key")
	}

	withOS := base
	withOS.SoftwareIncludeOS = true
	if SelectionFromConfig(base).Key() == SelectionFromConfig(withOS).Key() {
		t.Fatal("toggling operating systems kept the same selection key")
	}

	noNVD := base
	noNVD.SoftwareIncludeNVD = false
	if SelectionFromConfig(base).Key() == SelectionFromConfig(noNVD).Key() {
		t.Fatal("toggling NVD CPE catalog kept the same selection key")
	}
}
