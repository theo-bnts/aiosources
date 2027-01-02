package aiosources

import (
	"context"
	"regexp"
	"strings"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/providers"
	"github.com/theo-bnts/aiosources/internal/software"
)

var secretRefRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

func (s *Service) SaveConfig(ctx context.Context, c model.AIOConfig) error {
	languages, valid := books.ImportLanguages(c.OpenLibraryLanguages)
	if !valid {
		return model.ErrInvalid
	}
	c.OpenLibraryLanguages = languages
	musicTypes, valid := music.ImportTypes(c.MusicBrainzTypes)
	if !valid {
		return model.ErrInvalid
	}
	c.MusicBrainzTypes = musicTypes
	musicLanguages, valid := music.ImportLanguages(c.MusicBrainzLanguages)
	if !valid {
		return model.ErrInvalid
	}
	c.MusicBrainzLanguages = musicLanguages
	softwarePlatforms, valid := software.ImportPlatforms(c.SoftwarePlatforms)
	if !valid {
		return model.ErrInvalid
	}
	c.SoftwarePlatforms = softwarePlatforms
	current, err := s.DB.AIOConfig(ctx)
	if err != nil {
		return err
	}
	if books.SelectionFromConfig(current).Key() != books.SelectionFromConfig(c).Key() {
		release, locked, err := s.DB.AIOLock(ctx, "openlibrary")
		if err != nil {
			return err
		}
		if !locked {
			return model.ErrBusy
		}
		defer release()
	}
	if software.SelectionFromConfig(current).Key() != software.SelectionFromConfig(c).Key() {
		release, locked, err := s.DB.AIOLock(ctx, "software")
		if err != nil {
			return err
		}
		if !locked {
			return model.ErrBusy
		}
		defer release()
	}
	if music.SelectionFromConfig(current).Key() != music.SelectionFromConfig(c).Key() {
		release, locked, err := s.DB.AIOLock(ctx, "musicbrainz")
		if err != nil {
			return err
		}
		if !locked {
			return model.ErrBusy
		}
		defer release()
	}
	if c.SoftwareMinutes < 15 || c.SoftwareMinutes > 1440 {
		return model.ErrInvalid
	}
	if c.MusicBrainzMinutes < 15 || c.MusicBrainzMinutes > 1440 {
		return model.ErrInvalid
	}
	if c.IGDBClientIDSecret != "" && c.IGDBClientID != "" {
		return model.ErrInvalid
	}
	if c.IGDBClientID != "" {
		if err := validateIGDBClientID(strings.TrimSpace(c.IGDBClientID)); err != nil {
			return err
		}
	}
	hasIGDBClientID := c.IGDBClientIDSecret != "" || strings.TrimSpace(c.IGDBClientID) != ""
	if c.IGDBMinutes < 5 || c.IGDBMinutes > 1440 || c.IGDBRequestsPerSecond < 1 || c.IGDBRequestsPerSecond > 4 || c.IGDBReconcileDays < 1 || c.IGDBReconcileDays > 30 {
		return model.ErrInvalid
	}
	if c.IGDBEnabled && (!hasIGDBClientID || c.IGDBSecret == "") {
		return model.NewValidationError("Automatic game updates need a Twitch client ID and client secret.")
	}
	if c.OpenLibraryMinutes < 5 || c.OpenLibraryMinutes > 1440 || c.SyncMinutes < 5 || c.SyncMinutes > 1440 || c.MatchSeconds < 5 || c.MatchSeconds > 86400 || c.TMDBRequestsPerSecond < 1 || c.TMDBRequestsPerSecond > 40 || c.CacheMinutes < 5 || c.CacheMinutes > 43200 || c.UncachedPercent < 1 || c.UncachedPercent > 100 || c.UncachedMinutes < 1 || c.UncachedMinutes > 43200 || c.ResponseSeconds < 2 || c.ResponseSeconds > 60 || len(c.Trackers) > 200 {
		return model.ErrInvalid
	}
	if c.UncachedMode != model.UncachedReleaseAge && c.UncachedMode != model.UncachedFixed {
		return model.ErrInvalid
	}
	refs := c.SecretReferences()
	for id, t := range c.Trackers {
		if !providers.ValidID(id) {
			return model.ErrInvalid
		}
		if (t.Announce == "") != (t.PasskeySecret == "") {
			return model.ErrInvalid
		}
		if t.AnnounceSecret != "" && t.Announce != "" {
			return model.ErrInvalid
		}
		refs = append(refs, t.AnnounceSecret, t.PasskeySecret)
	}
	for _, name := range refs {
		if name == "" {
			continue
		}
		if !secretRefRE.MatchString(name) {
			return model.ErrInvalid
		}
		if _, err := s.Vault.Resolve(ctx, name); err != nil {
			return err
		}
	}
	if err := s.saveTrackerSecrets(ctx, c); err != nil {
		return err
	}
	if !c.AutoCache {
		s.mu.Lock()
		for _, f := range s.Debrid.flights {
			if f.automatic {
				f.cancel()
			}
		}
		s.mu.Unlock()
	}
	s.wakeAutomation()
	return nil
}

func (s *serviceRuntime) key(ctx context.Context, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	v, err := s.Vault.Resolve(ctx, name)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(v), nil
}
