package model

import (
	"regexp"
	"strconv"
	"strings"
)

var tmdbPoster = regexp.MustCompile(`^/[A-Za-z0-9_-]{1,128}\.(?:jpg|png|webp)$`)
var igdbImage = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var wingetSoftwareIcon = regexp.MustCompile(`^winget:([0-9a-f]{64}\.(?:ico|png|jpe?g))$`)
var caskflowSoftwareIcon = regexp.MustCompile(`^caskflow:([a-z0-9][a-z0-9@+._-]{0,127})$`)
var wikidataSoftwareIcon = regexp.MustCompile(`^wikidata:([0-9a-f]/[0-9a-f]{2}/[^/?#\s]+/250px-[^/?#\s]+)$`)
var musicBrainzImage = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Construct image URLs from validated provider identifiers, never raw remote
// URLs. Browsers fetch these directly; the instance stores no image bytes.
func CoverURL(kind, poster string, cover int64) string {
	if kind == "software" {
		if m := caskflowSoftwareIcon.FindStringSubmatch(poster); m != nil && !strings.Contains(m[1], "..") {
			return "https://raw.githubusercontent.com/alielsokary/CaskFlow/icons/" + m[1] + ".png"
		}
		if m := wingetSoftwareIcon.FindStringSubmatch(poster); m != nil {
			return "https://cdn.winget.microsoft.com/icons/" + m[1]
		}
		if m := wikidataSoftwareIcon.FindStringSubmatch(poster); m != nil && !strings.Contains(m[1], "..") {
			return "https://thumb.wikimedia.org/wikipedia/commons/thumb/" + m[1]
		}
		return ""
	}
	if kind == "music" && musicBrainzImage.MatchString(poster) {
		return "https://coverartarchive.org/release-group/" + poster + "/front-500"
	}
	if kind == "game" && igdbImage.MatchString(poster) {
		return "https://images.igdb.com/igdb/image/upload/t_cover_big/" + poster + ".jpg"
	}
	if kind == "book" {
		if cover > 0 {
			return "https://covers.openlibrary.org/b/id/" + strconv.FormatInt(cover, 10) + "-M.jpg?default=false"
		}
		return ""
	}
	if (kind == "movie" || kind == "tv") && tmdbPoster.MatchString(poster) {
		return "https://image.tmdb.org/t/p/w342" + poster
	}
	return ""
}
