package settings

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/software"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func DefaultAIOConfig() model.AIOConfig {
	return model.AIOConfig{
		Revision:                 1,
		IGDBMinutes:              15,
		IGDBRequestsPerSecond:    3,
		IGDBReconcileDays:        7,
		SoftwareMinutes:          360,
		SoftwareIncludeNVD:       true,
		SoftwareExcludePlugins:   true,
		SoftwareIncludeOS:        false,
		SoftwareIncludeIcons:     true,
		SoftwarePlatforms:        slices.Clone(software.DefaultPlatforms),
		OpenLibraryMinutes:       15,
		OpenLibraryRelevantOnly:  true,
		OpenLibraryLanguages:     []string{},
		MusicBrainzMinutes:       60,
		MusicBrainzOfficialOnly:  true,
		MusicBrainzExcludeSpoken: true,
		MusicBrainzIncludeCovers: true,
		MusicBrainzTypes:         slices.Clone(music.DefaultPrimaryTypes),
		MusicBrainzLanguages:     []string{},
		AutoSync:                 true,
		AutoMatch:                true,
		AutoSeeders:              false,
		AutoCache:                true,
		SyncMinutes:              15,
		MatchSeconds:             30,
		TMDBRequestsPerSecond:    35,
		CacheMinutes:             4320,
		UncachedMode:             model.UncachedReleaseAge,
		UncachedPercent:          1,
		UncachedMinutes:          15,
		ResponseSeconds:          20,
		Trackers:                 map[string]model.AIOTracker{},
	}
}

// A query already holding a transaction must read configuration through that
// transaction instead of waiting for another connection from the same pool.
func ReadAIOConfig(ctx context.Context, reader postgres.RowQuerier) (model.AIOConfig, error) {
	c := DefaultAIOConfig()
	var v string
	err := reader.QueryRow(ctx, "SELECT value FROM aiosources.settings WHERE key=$1", "aiosources.config.v2").Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return c, postgres.Wrap("read application setting", err)
	}
	if err = json.Unmarshal([]byte(v), &c); err != nil {
		return c, errors.New("invalid AIOSources configuration")
	}
	if c.Trackers == nil {
		c.Trackers = map[string]model.AIOTracker{}
	}
	if c.OpenLibraryLanguages == nil {
		c.OpenLibraryLanguages = []string{}
	}
	if len(c.MusicBrainzTypes) == 0 {
		c.MusicBrainzTypes = slices.Clone(music.DefaultPrimaryTypes)
	}
	if c.MusicBrainzLanguages == nil {
		c.MusicBrainzLanguages = []string{}
	}
	if len(c.SoftwarePlatforms) == 0 {
		c.SoftwarePlatforms = slices.Clone(software.DefaultPlatforms)
	}
	return c, nil
}
