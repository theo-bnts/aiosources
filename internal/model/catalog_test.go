package model

import "testing"

func TestCatalogIdentityKeepsTheAIOSourcesProtocol(t *testing.T) {
	origin := CatalogOrigin{InstanceID: "fixture-instance", ProviderID: "fixture-source", SourceID: "item-42"}
	got := CatalogItemID(origin)
	const retiredLegacyV1 = "b495859f20ae6aab5a0858a05ac1ea6f0cceed6bd53fd569f04fe3155c3ab267"
	if len(got) != 64 || got == retiredLegacyV1 {
		t.Fatalf("expected AIOSources v2 64-hex catalog identity, got %q", got)
	}
	if !MatchesCatalogItemID(got, origin) {
		t.Fatal("MatchesCatalogItemID must accept the canonical AIOSources identity")
	}
	if MatchesCatalogItemID(retiredLegacyV1, origin) || MatchesCatalogItemID("0000", origin) || MatchesCatalogItemID(got, CatalogOrigin{InstanceID: "other", ProviderID: origin.ProviderID, SourceID: origin.SourceID}) {
		t.Fatal("MatchesCatalogItemID accepted an invalid or retired identity")
	}
}
