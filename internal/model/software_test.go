package model

import (
	"slices"
	"strings"
	"testing"
)

func TestSoftwareCoverURLStrictValidation(t *testing.T) {
	if got := CoverURL("software", "caskflow:visual-studio-code", 0); got != "https://raw.githubusercontent.com/alielsokary/CaskFlow/icons/visual-studio-code.png" {
		t.Fatalf("unexpected valid CaskFlow icon URL: %q", got)
	}
	if got := CoverURL("software", "caskflow:4k-video-downloader+", 0); got != "https://raw.githubusercontent.com/alielsokary/CaskFlow/icons/4k-video-downloader+.png" {
		t.Fatalf("unexpected CaskFlow plus-token icon URL: %q", got)
	}
	if got := CoverURL("software", "caskflow:1password@7", 0); got != "https://raw.githubusercontent.com/alielsokary/CaskFlow/icons/1password@7.png" {
		t.Fatalf("unexpected CaskFlow versioned-token icon URL: %q", got)
	}
	validHash := strings.Repeat("a1", 32)
	for _, ext := range []string{"ico", "png", "jpg", "jpeg"} {
		ref := "winget:" + validHash + "." + ext
		want := "https://cdn.winget.microsoft.com/icons/" + validHash + "." + ext
		if got := CoverURL("software", ref, 0); got != want {
			t.Fatalf("unexpected valid WinGet %s icon URL: got %q want %q", ext, got, want)
		}
	}
	if got := CoverURL("software", "wikidata:a/ab/Pixelweave_%282026%29.svg/250px-Pixelweave_%282026%29.svg.png", 0); got != "https://thumb.wikimedia.org/wikipedia/commons/thumb/a/ab/Pixelweave_%282026%29.svg/250px-Pixelweave_%282026%29.svg.png" {
		t.Fatalf("unexpected valid Wikimedia Commons icon URL: %q", got)
	}
	for _, bad := range []string{
		"",
		"wikidata:Q1",
		"wikidata:a/ab/Icon.svg",
		"wikidata:a/ab/Icon.svg/250px-Icon.svg.png?download",
		"wikidata:a/ab/../250px-Icon.svg.png",
		"wikidata:a/ab/Icon.svg/more/250px-Icon.svg.png",
		"wikidata:https://evil.example/a/ab/Icon.svg/250px-Icon.svg.png",
		"vlc", // legacy unprefixed selfh.st ref must be rejected
		"selfhst:vlc",
		"https://evil.example/icon.png",
		"https://cdn.jsdelivr.net/gh/selfhst/icons@main/png/vlc.png",
		"caskflow:../etc/passwd",
		"caskflow:foo..bar",
		"caskflow:VLC",
		"caskflow:-leading-dash",
		"caskflow:bad/slash",
		"caskflow:bad?query",
		"caskflow:" + strings.Repeat("a", 130),
		"winget:short.ico",
		"winget:" + strings.Repeat("A", 64) + ".ico",
		"winget:" + validHash + ".svg",
		"winget:" + validHash + ".exe",
		"winget:../" + validHash + ".ico",
		"winget:" + validHash,
	} {
		if got := CoverURL("software", bad, 0); got != "" {
			t.Fatalf("expected empty cover URL for untrusted icon ref %q, got %q", bad, got)
		}
	}
}

func TestSoftwareSecretReferencesAndProviderCalls(t *testing.T) {
	cfg := AIOConfig{
		TMDBSecret:         "tmdb_ref",
		IGDBClientIDSecret: "igdb_client_ref",
		IGDBSecret:         "igdb_ref",
		SoftwareNVDSecret:  "nvd_ref",
		MusicBrainzSecret:  "mb_ref",
	}
	refs := cfg.SecretReferences()
	for _, expected := range []string{"tmdb_ref", "igdb_client_ref", "igdb_ref", "nvd_ref", "mb_ref"} {
		if !slices.Contains(refs, expected) {
			t.Fatalf("%s missing from SecretReferences: %v", expected, refs)
		}
	}
	for _, phase := range []string{
		"software_nvd_meta",
		"software_nvd_dump",
		"software_nvd_incremental",
		"software_winget",
		"software_homebrew",
		"software_winget_icons",
		"software_caskflow_icons",
		"software_wikidata_icons",
	} {
		if !(ProviderCall{Phase: phase, HTTPStatus: 200, DurationMS: 12}).Valid() {
			t.Fatalf("expected provider call phase %q to be valid", phase)
		}
	}
}

func TestSoftwareSourceHintsCategoriesAndExclusions(t *testing.T) {
	mac := SoftwareSourceHints(map[string]any{
		"categories": []any{4000, 4030},
		"winget_id":  "VideoLAN.VLC",
		"vendor":     "VideoLAN",
		"os":         "macOS, Windows",
	})
	if mac.Kind != "mac" || mac.WinGetID != "VideoLAN.VLC" || mac.Vendor != "VideoLAN" || len(mac.Platforms) != 2 {
		t.Fatalf("unexpected mac software hints: %+v", mac)
	}

	android := SoftwareSourceHints(map[string]any{
		"categories": []any{4070},
	})
	if android.Kind != "android" {
		t.Fatalf("expected android kind for 4070, got %q", android.Kind)
	}

	// Category 4050 (PC-Games) MUST NEVER be treated as software.
	pcGame := SoftwareSourceHints(map[string]any{
		"categories": []any{4000, 4050},
	})
	if pcGame.Kind != "" {
		t.Fatalf("expected 4050 PC-Games to be excluded from software hints, got %q", pcGame.Kind)
	}

	// Books / Music / Video categories must also be excluded.
	for _, cat := range []int{1000, 2000, 3000, 3030, 5000, 7000, 7020} {
		h := SoftwareSourceHints(map[string]any{"categories": []any{cat}})
		if h.Kind != "" {
			t.Fatalf("expected category %d to be excluded from software hints, got %q", cat, h.Kind)
		}
	}
}
