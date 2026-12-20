package metadata

import (
	"slices"
	"testing"
)

func TestProjectedCatalogTitlesUseTheStoredAliasIdentity(t *testing.T) {
	got := projectedCatalogTitles("Neon Horizon", []string{"NEON-HORIZON", "Horizon néon", "horizon neon", "..."})
	if !slices.Equal(got, []string{"Neon Horizon", "Horizon néon"}) {
		t.Fatalf("unexpected projected titles: %v", got)
	}
}
