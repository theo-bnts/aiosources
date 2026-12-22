package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/theo-bnts/aiosources/internal/aiosources"
)

func TestVisitorConfigPreservesUndisclosedAndDisabledSettings(t *testing.T) {
	encode := func(config visitorConfig) map[string]json.RawMessage {
		t.Helper()
		data, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			t.Fatal(err)
		}
		return fields
	}
	hidden := encode(visitorConfig{})
	for _, key := range []string{"trusted", "credential_scope", "alerts_enabled", "auto_seeders", "sources", "private_sources", "catalog_link_ready", "catalog_fields", "catalog_sources", "catalog_revision", "catalog_entities"} {
		if _, ok := hidden[key]; ok {
			t.Errorf("unexpected field %q in public configuration", key)
		}
	}
	disclosed := encode(visitorConfig{
		Enabled: true, Trusted: true, AutoSeeders: new(false), AlertsEnabled: new(false),
		Sources:        &[]aiosources.PublicPrivateSource{},
		PrivateSources: &[]aiosources.PublicPrivateSource{},
		catalogAccess:  &catalogAccess{CatalogSources: []aiosources.PublicPrivateSource{}, CatalogRevision: 7},
	})
	for key, want := range map[string]string{
		"trusted": "true", "alerts_enabled": "false", "auto_seeders": "false", "sources": "[]",
		"private_sources": "[]", "catalog_sources": "[]", "catalog_revision": "7", "catalog_link_ready": "false",
	} {
		if got := string(disclosed[key]); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
}
