package model

import "testing"

func TestCatalogIdentityKeepsTheReleasedProtocol(t *testing.T) {
	origin := CatalogOrigin{InstanceID: "fixture-instance", ProviderID: "fixture-source", SourceID: "item-42"}
	const published = "b495859f20ae6aab5a0858a05ac1ea6f0cceed6bd53fd569f04fe3155c3ab267"
	if got := CatalogItemID(origin); got != published {
		t.Fatal("catalog identity changed; synchronized records would be duplicated")
	}
	v2 := CatalogItemIDV2(origin)
	if len(v2) != 64 || v2 == published {
		t.Fatalf("expected distinct 64-hex v2 identity, got %q", v2)
	}
	if !MatchesCatalogItemID(published, origin) || !MatchesCatalogItemID(v2, origin) {
		t.Fatal("MatchesCatalogItemID must accept both v1 and v2 identities")
	}
	if MatchesCatalogItemID("0000", origin) || MatchesCatalogItemID(v2, CatalogOrigin{InstanceID: "other", ProviderID: origin.ProviderID, SourceID: origin.SourceID}) {
		t.Fatal("MatchesCatalogItemID accepted an invalid identity")
	}
}
