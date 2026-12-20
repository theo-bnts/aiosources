package store

import (
	"maps"
	"slices"

	"github.com/theo-bnts/aiosources/internal/model"
)

func cloneAIOConfig(c model.AIOConfig) model.AIOConfig {
	c.SoftwarePlatforms = slices.Clone(c.SoftwarePlatforms)
	c.OpenLibraryLanguages = slices.Clone(c.OpenLibraryLanguages)
	c.MusicBrainzTypes = slices.Clone(c.MusicBrainzTypes)
	c.MusicBrainzLanguages = slices.Clone(c.MusicBrainzLanguages)
	c.Trackers = maps.Clone(c.Trackers)
	return c
}

func cloneStorageRetention(r model.StorageRetentionSettings) model.StorageRetentionSettings {
	r.Days = maps.Clone(r.Days)
	return r
}
