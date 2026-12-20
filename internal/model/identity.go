package model

import (
	"regexp"
	"strconv"
)

var infoHashPattern = regexp.MustCompile(`^[a-fA-F0-9]{40}$`)

func ValidInfoHash(value string) bool { return infoHashPattern.MatchString(value) }

// EpisodeKey is the storage key shared by metadata ingestion and identification.
func EpisodeKey(season, episode int) string {
	return strconv.Itoa(season) + ":" + strconv.Itoa(episode)
}
