package connectors

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestRemoteCatalogSelectionMismatchRequiresMatchingStatusAndCode(t *testing.T) {
	for _, test := range []struct {
		status     int
		code, want string
	}{
		{422, "catalog_selection_mismatch", "configuration"},
		{422, "unrelated", "http"},
		{401, "catalog_selection_mismatch", "authentication"},
	} {
		t.Run(test.want, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(test.status)
				_ = json.NewEncoder(w).Encode(map[string]string{"code": test.code, "error": "private-upstream-message"})
			}))
			defer server.Close()
			previous := protocolCursor(t, model.CatalogCursor{Version: 1, Checkpoint: "last-good"})
			page, err := trustedCatalog(t, server).Fetch(t.Context(), previous)
			if err == nil || FailureCode(err) != test.want || page.Done || !bytes.Equal(page.Next, previous) || strings.Contains(page.Error, "private-upstream-message") {
				t.Fatal("catalog failure lost its category, advanced the checkpoint or exposed upstream text")
			}
			if got := page.Metadata["failure_reason"]; test.want == "configuration" {
				if got != "catalog_selection_mismatch" || !strings.Contains(page.Error, "Shared data") {
					t.Fatal("missing data selection guidance")
				}
			} else if got != nil {
				t.Fatal("unrelated response was treated as a selection error")
			}
		})
	}
}

func TestRemoteCatalogAdditionalDataNegotiationAndOldPeerFallback(t *testing.T) {
	for _, version := range []int{1, 2} {
		t.Run(map[int]string{1: "older peer", 2: "shared data"}[version], func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get(model.CatalogEntitiesHeader) != "metadata,availability" || r.URL.Query().Has("include") {
					t.Error("optional capabilities were not negotiated compatibly")
				}
				e := model.CatalogEnvelope{Version: version, InstanceID: "owner", Mode: "full", Items: []model.CatalogItem{}, Checkpoint: "done"}
				if version == 2 {
					e.Entities = model.CatalogEntities{Metadata: true}
					e.Supplement.Metadata = []model.CatalogMetadata{model.CatalogWork(model.AIOWork{Type: "movie", TMDB: "101", Titles: []string{"Example Film"}, DisplayTitle: "Example Film"}, time.Now())}
				}
				_ = json.NewEncoder(w).Encode(e)
			}))
			defer server.Close()
			c := trustedCatalog(t, server)
			c.provider.CatalogEntities = model.CatalogEntities{Metadata: true, Availability: true}
			page, err := c.Fetch(t.Context(), nil)
			if err != nil || !page.Done || !page.ResetStaging {
				t.Fatalf("compatible shared import failed: %+v %v", page, err)
			}
			if len(page.CatalogSupplement.Metadata) != version-1 {
				t.Fatal("negotiation lost or invented metadata")
			}
		})
	}
}

func TestRemoteCatalogAdditionalDataRejectsSecretsAndUnrequestedEntities(t *testing.T) {
	for _, test := range []struct {
		name, body string
		selection  model.CatalogEntities
	}{
		{"not requested", `{"metadata":[{"type":"movie"}]}`, model.CatalogEntities{}},
		{"unknown fields", `{"api_key":"private"}`, model.CatalogEntities{Metadata: true, Availability: true}},
		{"private link", `{"availability":[{"service":"torbox","hash":"0123456789abcdef0123456789abcdef01234567","checked_at":"2026-01-01T00:00:00Z","files":[{"path":"file.mkv","size":1,"link":"https://private.invalid/"}]}]}`, model.CatalogEntities{Metadata: true, Availability: true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			wire := []byte(`{"version":2,"instance_id":"owner","mode":"full","entities":{"metadata":true,"availability":true},"items":[],"supplement":` + test.body + `,"checkpoint":"must-not-advance"}`)
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(wire) }))
			defer server.Close()
			c := trustedCatalog(t, server)
			c.provider.CatalogEntities = test.selection
			previous := protocolCursor(t, model.CatalogCursor{Version: 1, Checkpoint: "last-good"})
			page, err := c.Fetch(t.Context(), previous)
			if err == nil || page.Done || !bytes.Equal(page.Next, previous) || !bytes.Equal(page.Body, wire) {
				t.Fatal("invalid shared data advanced or lost diagnostics")
			}
		})
	}
}

func TestRemoteCatalogTorrentDetailsVersionNegotiationAndSafety(t *testing.T) {
	for _, version := range []int{1, 2, 3, 5} {
		t.Run(string(rune('0'+version)), func(t *testing.T) {
			origin := model.CatalogOrigin{InstanceID: "owner", ProviderID: "source", SourceID: "opaque"}
			item := model.CatalogItem{ID: model.CatalogItemID(origin), Origin: origin, Fields: map[string]any{"title": "Example Series"}}
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get(model.CatalogEntitiesHeader) != "metadata" || r.Header.Get(model.CatalogDetailsHeader) != "identifiers,languages,technical,files" || r.Header.Get(model.CatalogProtocolHeader) != "5" {
					t.Error("new details broke backward-compatible negotiation")
				}
				e := model.CatalogEnvelope{Version: version, InstanceID: "owner", Mode: "full", Items: []model.CatalogItem{item}, Checkpoint: "done"}
				if version >= 2 {
					e.Entities.Metadata = true
				}
				if version >= 3 {
					e.Entities.Identifiers = true
					e.Items[0].Details = map[string]any{"tmdb_id": json.Number("9007199254740993"), "season": "1", "episode": "2"}
				}
				if version == 5 {
					e.Items[0].Details["isbn"] = "9780306406157"
				}
				_ = json.NewEncoder(w).Encode(e)
			}))
			defer server.Close()
			c := trustedCatalog(t, server)
			c.provider.CatalogEntities = model.CatalogEntities{Metadata: true, Identifiers: true, Languages: true, Technical: true, Files: true}
			page, err := c.Fetch(t.Context(), nil)
			if err != nil || len(page.Items) != 1 || !page.Done {
				t.Fatal("compatible import failed", err)
			}
			if version == 5 && page.Items[0].Fields["isbn"] != "9780306406157" {
				t.Fatal("the book identifier was dropped")
			}
			if version >= 3 && page.Items[0].Fields["tmdb_id"] != json.Number("9007199254740993") {
				t.Fatal("inline details were dropped or rounded")
			}
		})
	}
	for _, test := range []struct {
		name        string
		fields      map[string]any
		permissions model.CatalogEntities
	}{
		{"not requested", map[string]any{"language": "fr"}, model.CatalogEntities{}},
		{"identifier of a later version", map[string]any{"isbn": "9780306406157"}, model.CatalogEntities{Identifiers: true}},
		{"nested secret", map[string]any{"attributes": map[string]any{"api_key": "private"}}, model.CatalogEntities{Identifiers: true}},
		{"subtitle url", map[string]any{"subtitles": []any{map[string]any{"language": "fr", "url": "https://private.invalid/"}}}, model.CatalogEntities{Languages: true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			origin := model.CatalogOrigin{InstanceID: "owner", ProviderID: "source", SourceID: "opaque"}
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(model.CatalogEnvelope{Version: 3, InstanceID: "owner", Mode: "full", Entities: test.permissions,
					Items: []model.CatalogItem{{ID: model.CatalogItemID(origin), Origin: origin, Fields: map[string]any{"title": "Example"}, Details: test.fields}}, Checkpoint: "must-not-advance"})
			}))
			defer server.Close()
			c := trustedCatalog(t, server)
			c.provider.CatalogEntities = test.permissions
			previous := protocolCursor(t, model.CatalogCursor{Version: 1, Checkpoint: "last-good"})
			page, err := c.Fetch(t.Context(), previous)
			if err == nil || page.Done || !bytes.Equal(page.Next, previous) {
				t.Fatal("unsafe/unrequested torrent facts advanced the checkpoint")
			}
		})
	}
}

func TestRemoteCatalogDetailDeltasIgnoreTheirOwnOrigin(t *testing.T) {
	origin := model.CatalogOrigin{InstanceID: "local", ProviderID: "source", SourceID: "opaque"}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(model.CatalogEnvelope{Version: 3, InstanceID: "owner", Mode: "full", Entities: model.CatalogEntities{Languages: true}, Items: []model.CatalogItem{},
			Supplement: model.CatalogSupplement{Torrents: []model.CatalogTorrentDetails{{ID: model.CatalogItemID(origin), Origin: origin, BaseFingerprint: model.CatalogFieldsFingerprint(map[string]any{}), Fields: map[string]any{"language": "fr"}}}}, Checkpoint: "done"})
	}))
	defer server.Close()
	c := trustedCatalog(t, server)
	c.localInstanceID = "local"
	c.provider.CatalogEntities.Languages = true
	page, err := c.Fetch(t.Context(), nil)
	if err != nil || !page.Done || len(page.CatalogSupplement.Torrents) != 0 {
		t.Fatal("detail deltas bypassed replication loop protection", err)
	}
}

func TestRemoteCatalogV4CacheOnlyNegotiationAndValidation(t *testing.T) {
	obs := model.CatalogCacheObservation{
		Service:   "torbox",
		Hash:      "0123456789abcdef0123456789abcdef01234567",
		CheckedAt: time.Now(),
		Files:     []model.AIOFile{{Path: "Example.mkv", Size: 123}},
	}
	wantEntities := model.CatalogEntities{
		Torrents:             model.CatalogTorrentsPtr(false),
		Availability:         true,
		AvailabilityServices: []string{"torbox"},
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(model.CatalogEntitiesHeader) != "no_torrents,availability" ||
			r.Header.Get(model.CatalogAvailabilityServicesHeader) != "torbox" {
			t.Errorf("unexpected v4 headers: entities=%q services=%q", r.Header.Get(model.CatalogEntitiesHeader), r.Header.Get(model.CatalogAvailabilityServicesHeader))
		}
		_ = json.NewEncoder(w).Encode(model.CatalogEnvelope{
			Version:    4,
			InstanceID: "owner",
			Mode:       "full",
			Entities:   wantEntities,
			Items:      []model.CatalogItem{},
			Supplement: model.CatalogSupplement{Availability: []model.CatalogCacheObservation{obs}},
			Checkpoint: "done",
		})
	}))
	defer server.Close()
	c := trustedCatalog(t, server)
	c.provider.CatalogEntities = wantEntities
	page, err := c.Fetch(t.Context(), nil)
	if err != nil || !page.Done || len(page.Items) != 0 || len(page.CatalogSupplement.Availability) != 1 {
		t.Fatalf("v4 cache-only import failed: %+v %v", page, err)
	}

	// A legacy server can ignore the selection and send a valid torrent page.
	origin := model.CatalogOrigin{InstanceID: "owner", ProviderID: "source", SourceID: "one"}
	for _, test := range []struct {
		name string
		env  model.CatalogEnvelope
	}{
		{
			name: "disallowed service",
			env: model.CatalogEnvelope{
				Version:    4,
				InstanceID: "owner",
				Mode:       "full",
				Entities:   wantEntities,
				Items:      []model.CatalogItem{},
				Supplement: model.CatalogSupplement{Availability: []model.CatalogCacheObservation{{Service: "alldebrid", Hash: obs.Hash, CheckedAt: obs.CheckedAt, Files: obs.Files}}},
				Checkpoint: "bad",
			},
		},
		{
			name: "unexpected torrent items",
			env: model.CatalogEnvelope{
				Version:    4,
				InstanceID: "owner",
				Mode:       "full",
				Entities:   wantEntities,
				Items:      []model.CatalogItem{{ID: model.CatalogItemID(model.CatalogOrigin{InstanceID: "owner", ProviderID: "src", SourceID: "1"}), Origin: model.CatalogOrigin{InstanceID: "owner", ProviderID: "src", SourceID: "1"}, Fields: map[string]any{"title": "Nope"}}},
				Checkpoint: "bad",
			},
		},
		{
			name: "legacy peer cannot honor a torrent opt-out",
			env: model.CatalogEnvelope{
				Version:    1,
				InstanceID: "owner",
				Mode:       "full",
				Items:      []model.CatalogItem{{ID: model.CatalogItemID(origin), Origin: origin, Fields: map[string]any{"title": "Example"}}},
				Checkpoint: "bad",
			},
		},
		{
			name: "v4 entities on v2 envelope",
			env: model.CatalogEnvelope{
				Version:    2,
				InstanceID: "owner",
				Mode:       "full",
				Entities:   wantEntities,
				Items:      []model.CatalogItem{},
				Checkpoint: "bad",
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			bad := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(test.env)
			}))
			defer bad.Close()
			c := trustedCatalog(t, bad)
			c.provider.CatalogEntities = wantEntities
			previous := protocolCursor(t, model.CatalogCursor{Version: 1, Checkpoint: "last-good"})
			page, err := c.Fetch(t.Context(), previous)
			if err == nil || page.Done || !bytes.Equal(page.Next, previous) {
				t.Fatalf("invalid v4 response accepted: %+v %v", page, err)
			}
			if test.env.Version == 1 && (len(page.Items) != 0 || page.Metadata["failure_reason"] != "catalog_torrents_required") {
				t.Fatal("legacy fallback ignored the torrent selection")
			}
		})
	}
}

func TestRemoteCatalogExplainsSharedDataItCannotContinue(t *testing.T) {
	for _, test := range []struct {
		name    string
		version int
		cursor  model.CatalogCursor
		reason  string
	}{
		{"newer protocol", 99, model.CatalogCursor{}, "catalog_protocol_unsupported"},
		{"permissions changed", 2, model.CatalogCursor{Version: 1, InstanceID: "owner", Mode: "full", Cursor: "next", Protocol: 2, Entities: model.CatalogEntities{Metadata: true, Availability: true}}, "catalog_permissions_changed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(model.CatalogEnvelope{Version: test.version, InstanceID: "owner", Mode: "full", Entities: model.CatalogEntities{Metadata: true}, Items: []model.CatalogItem{}, Checkpoint: "done"})
			}))
			defer server.Close()
			c := trustedCatalog(t, server)
			c.provider.CatalogEntities = model.CatalogEntities{Metadata: true, Availability: true}
			var previous json.RawMessage
			if test.cursor.Version != 0 {
				previous = protocolCursor(t, test.cursor)
			}
			page, err := c.Fetch(t.Context(), previous)
			if err == nil || page.Done || !bytes.Equal(page.Next, previous) || page.Metadata["failure_reason"] != test.reason {
				t.Fatalf("got reason %v, want %s: %v", page.Metadata["failure_reason"], test.reason, err)
			}
		})
	}
}

func TestRemoteCatalogClockAheadOfLocalTime(t *testing.T) {
	entities := model.CatalogEntities{Metadata: true, Availability: true}
	for _, test := range []struct {
		name     string
		ahead    time.Duration
		accepted bool
	}{
		{"two minutes", 2 * time.Minute, true},
		{"one year", 365 * 24 * time.Hour, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			dated := time.Now().Add(test.ahead)
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(model.CatalogEnvelope{Version: 2, InstanceID: "owner", Mode: "full", Entities: entities, Items: []model.CatalogItem{}, Checkpoint: "done", Supplement: model.CatalogSupplement{
					Metadata:     []model.CatalogMetadata{model.CatalogWork(model.AIOWork{Type: "movie", TMDB: "101", Titles: []string{"Example Film"}, DisplayTitle: "Example Film"}, dated)},
					Availability: []model.CatalogCacheObservation{{Service: "torbox", Hash: "0123456789abcdef0123456789abcdef01234567", CheckedAt: dated, Files: []model.AIOFile{{Path: "Example.mkv", Size: 123}}}},
				}})
			}))
			defer server.Close()
			c := trustedCatalog(t, server)
			c.provider.CatalogEntities = entities
			page, err := c.Fetch(t.Context(), nil)
			if accepted := err == nil; accepted != test.accepted {
				t.Fatalf("accepted=%v, want %v: %v", accepted, test.accepted, err)
			}
			if test.accepted && (page.CatalogSupplement.Metadata[0].UpdatedAt.After(time.Now()) || page.CatalogSupplement.Availability[0].CheckedAt.After(time.Now())) {
				t.Fatal("a future date was kept")
			}
		})
	}
}
