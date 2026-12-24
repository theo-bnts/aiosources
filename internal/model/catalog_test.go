package model

import "testing"

func TestCatalogIdentityKeepsTheAIOSourcesProtocol(t *testing.T) {
	origin := CatalogOrigin{InstanceID: "fixture-instance", ProviderID: "fixture-source", SourceID: "item-42"}
	got := CatalogItemID(origin)
	if len(got) != 64 {
		t.Fatalf("expected AIOSources v2 64-hex catalog identity, got %q", got)
	}
	if !MatchesCatalogItemID(got, origin) {
		t.Fatal("MatchesCatalogItemID must accept the canonical AIOSources identity")
	}
	if MatchesCatalogItemID("0000", origin) || MatchesCatalogItemID(got, CatalogOrigin{InstanceID: "other", ProviderID: origin.ProviderID, SourceID: origin.SourceID}) {
		t.Fatal("MatchesCatalogItemID accepted an invalid identity")
	}
}
