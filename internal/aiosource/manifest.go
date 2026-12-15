package aiosource

import "github.com/theo-bnts/aiosources/internal/buildinfo"

const Version = buildinfo.Release

// Client image loaders may not reach a private Docker hostname or pass an
// instance's access gateway. Keep the public brand asset independent of both
// the instance origin and its installation credentials.
const LogoURL = "https://raw.githubusercontent.com/theo-bnts/aiosources/main/web/public/logo.png"
const BackgroundURL = "https://raw.githubusercontent.com/theo-bnts/aiosources/main/web/public/share-preview.png"

func Manifest() map[string]any {
	return map[string]any{
		"id":          "org.aiosource.v2",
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
