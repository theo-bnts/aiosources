// Package stremio defines addon manifests, streams and playback error responses.
package stremio

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/theo-bnts/aiosources/internal/buildinfo"
	"github.com/theo-bnts/aiosources/internal/model"
)

const Version = buildinfo.Release
const ManifestID = "org.aiosources.v2"

// Client image loaders may not reach a private Docker hostname or pass an
// instance's access gateway. Keep the public brand asset independent of both
// the instance origin and its installation credentials.
const LogoURL = "https://raw.githubusercontent.com/theo-bnts/aiosources/main/web/public/logo.png"
const BackgroundURL = "https://raw.githubusercontent.com/theo-bnts/aiosources/main/web/public/share-preview.png"

func Manifest() map[string]any {
	return map[string]any{
		"id":          ManifestID,
		"version":     Version,
		"name":        "AIOSources",
		"description": "Turn your online indexers into one self-hosted, offline-first local indexer for movies, series, games, software, music & books, with debrid and app connectors.",
		"logo":        LogoURL,
		"background":  BackgroundURL,
		"resources": []any{map[string]any{
			"name":       "stream",
			"types":      []string{"movie", "series", "anime"},
			"idPrefixes": []string{"tt", "imdb:", "tmdb:", "tvdb:", "mal:"},
		}},
		"types":         []string{"movie", "series", "anime"},
		"catalogs":      []any{},
		"behaviorHints": map[string]bool{"configurable": true},
	}
}

// PublicManifest returns the unconfigured discovery manifest for public Stremio
// directories (e.g. stremio-addons.net), signaling that visitors must configure
// their installation before streaming.
func PublicManifest() map[string]any {
	manifest := Manifest()
	manifest["behaviorHints"] = map[string]bool{
		"configurable":          true,
		"configurationRequired": true,
	}
	return manifest
}

func InstallationManifest(p model.StreamPreferences) map[string]any {
	manifest := Manifest()
	if len(p.Types) > 0 {
		manifest["types"] = p.Types
		manifest["resources"] = []any{map[string]any{"name": "stream", "types": p.Types, "idPrefixes": []string{"tt", "imdb:", "tmdb:", "tvdb:", "mal:"}}}
	}
	if len(p.Sources) > 0 || len(p.Services) > 0 || len(p.Types) > 0 || p.CachedOnly || p.SkipCacheCheck || p.HideErrors || !p.ResultPreferences.Empty() {
		data, _ := json.Marshal(p)
		hash := sha256.Sum256(data)
		manifest["id"] = ManifestID + "." + hex.EncodeToString(hash[:8])
	}
	return manifest
}
