package model

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestMusicCoverURLAndValidation(t *testing.T) {
	valid := "11111111-2222-3333-4444-555555555555"
	if got := CoverURL("music", valid, 0); got != "https://coverartarchive.org/release-group/11111111-2222-3333-4444-555555555555/front-500" {
		t.Fatalf("CoverURL music = %q", got)
	}
	for _, invalid := range []string{
		"",
		"not-a-uuid",
		"11111111-2222-3333-4444-555555555555/../../secret",
		"https://evil.example/cover.jpg",
		"11111111-2222-3333-4444-555555555555?token=secret",
		"11111111-2222-3333-4444-55555555555G",
	} {
		if got := CoverURL("music", invalid, 0); got != "" {
			t.Fatalf("unsafe music cover accepted for %q: %q", invalid, got)
		}
	}
}

func TestMusicSourceHintsAndCompactStorage(t *testing.T) {
	fields := map[string]any{
		"title":      "Synthetic Duo - Neon Horizon (2024) [FLAC]",
		"categories": []any{3000, 3040},
		"artist":     "Synthetic Duo",
		"album":      "Neon Horizon",
		"label":      "Orbit Records",
		"catno":      "ORB-042",
		"barcode":    "0123456789012",
		"external_ids": map[string]any{
			"mbid":        "11111111-2222-3333-4444-555555555555",
			"discogs_id":  "990000042",
			"wikidata_id": "Q990000042",
		},
		"private_token": "must-be-dropped",
	}
	hints := MusicSourceHints(fields)
	if hints.Kind != "lossless" || hints.Artist != "Synthetic Duo" || hints.Album != "Neon Horizon" || hints.Label != "Orbit Records" ||
		hints.CatalogNumber != "ORB-042" || hints.Barcode != "0123456789012" ||
		hints.MBID != "11111111-2222-3333-4444-555555555555" || hints.DiscogsID != "990000042" || hints.WikidataID != "Q990000042" {
		t.Fatalf("unexpected music hints: %+v", hints)
	}

	// Audiobooks (3030) must never be claimed as music.
	audiobook := MusicSourceHints(map[string]any{
		"title":      "Morgan Vale - The Amber Orchard [Audiobook]",
		"categories": []any{3030},
	})
	if audiobook.Kind != "" {
		t.Fatalf("audiobook category 3030 became music hints: %+v", audiobook)
	}

	compacted := compactTorrentFields(fields)
	if compacted["artist"] != "Synthetic Duo" || compacted["album"] != "Neon Horizon" || compacted["barcode"] != "0123456789012" {
		t.Fatalf("compact storage dropped music fields: %+v", compacted)
	}
	ext, _ := compacted["external_ids"].(map[string]any)
	if ext["mbid"] != "11111111-2222-3333-4444-555555555555" || ext["discogs_id"] != "990000042" || ext["wikidata_id"] != "Q990000042" {
		t.Fatalf("compact storage dropped music external IDs: %+v", compacted)
	}
	if _, leaked := compacted["private_token"]; leaked {
		t.Fatal("compact storage kept unknown private field")
	}

	// Catalog details projection preserves music identifiers and rejects unsafe strings.
	projected := ProjectCatalogDetails(map[string]any{
		"mbid":        "11111111-2222-3333-4444-555555555555",
		"discogs_id":  "990000042",
		"wikidata_id": "Q990000042",
		"barcode":     "0123456789012",
		"external_ids": map[string]any{
			"mbid": "https://evil.example/mbid",
		},
	}, CatalogEntities{Identifiers: true}, CatalogProtocol)
	if projected["mbid"] != "11111111-2222-3333-4444-555555555555" || projected["discogs_id"] != "990000042" || projected["wikidata_id"] != "Q990000042" || projected["barcode"] != "0123456789012" {
		t.Fatalf("catalog details dropped valid music identifiers: %+v", projected)
	}
	if projected["external_ids"].(map[string]any)["mbid"] != catalogConflicting {
		t.Fatalf("unsafe mbid was not flagged as conflicting: %+v", projected)
	}

	cfg := AIOConfig{MusicBrainzSecret: "mb_live_token"}
	if !slices.Contains(cfg.SecretReferences(), "mb_live_token") {
		t.Fatal("AIOConfig.SecretReferences omitted MusicBrainzSecret")
	}

	numHints := MusicSourceHints(map[string]any{
		"title":      "Synthetic Duo - Neon Horizon (2024) [FLAC]",
		"categories": []any{3040},
		"barcode":    json.Number("0123456789012"),
		"discogs_id": json.Number("990000042"),
	})
	if numHints.Barcode != "0123456789012" || numHints.DiscogsID != "990000042" {
		t.Fatalf("json.Number hints were dropped: %+v", numHints)
	}
}

func TestFoldLanguageTokenHandlesNFD(t *testing.T) {
	if got := FoldLanguageToken("Franc\u0327ais"); got != "francais" {
		t.Fatalf("FoldLanguageToken(NFD Français) = %q, want francais", got)
	}
	if got := FoldLanguageToken("Espan\u0303ol"); got != "espanol" {
		t.Fatalf("FoldLanguageToken(NFD Español) = %q, want espanol", got)
	}
	if got := FoldLanguageToken("日本語"); got != "日本語" {
		t.Fatalf("FoldLanguageToken(Japanese) = %q, want 日本語", got)
	}
}
