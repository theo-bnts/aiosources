package aiosources

import (
	"context"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

// The scheduler reads only the next deadline. Status requests reuse the
// same decision with the running state reported in the response.
func (s *bookSync) BookStatus(ctx context.Context, c model.AIOConfig) (model.OpenLibraryStatus, error) {
	state, err := s.DB.Metadata.Books.OpenLibraryStatus(ctx)
	if err != nil {
		return state, err
	}

	state.Running = s.BookState()
	state.NextUpdate, err = s.nextBookUpdate(ctx, c, state.Running)
	return state, err
}

func (s *bookSync) nextBookUpdate(ctx context.Context, c model.AIOConfig, running bool) (*time.Time, error) {
	if !c.OpenLibraryEnabled || running {
		return nil, nil
	}
	next, err := s.DB.Metadata.Books.NextOpenLibraryUpdate(ctx, c.OpenLibraryMinutes)
	if err != nil {
		return nil, err
	}
	return &next, nil
}

func (s *gameSync) GameStatus(ctx context.Context, c model.AIOConfig) (model.GameStatus, error) {
	state, err := s.DB.Metadata.Games.GameStatus(ctx)
	if err != nil {
		return state, err
	}

	state.Running = s.GameState()
	state.NextUpdate, err = s.nextGameUpdate(ctx, c, state.Running, &state)
	return state, err
}

func (s *gameSync) nextGameUpdate(ctx context.Context, c model.AIOConfig, running bool, state *model.GameStatus) (*time.Time, error) {
	if !c.IGDBEnabled || running {
		return nil, nil
	}
	if state == nil {
		current, err := s.DB.Metadata.Games.GameStatus(ctx)
		if err != nil {
			return nil, err
		}
		state = &current
	}
	next := NextGameUpdate(*state, c.IGDBMinutes, time.Now())
	return &next, nil
}

func (s *softwareSync) SoftwareStatus(ctx context.Context, c model.AIOConfig) (model.SoftwareStatus, error) {
	state, err := s.DB.Metadata.Software.SoftwareStatus(ctx)
	if err != nil {
		return state, err
	}
	state.NVDKeyConfigured = c.SoftwareNVDSecret != ""
	state.Running = s.SoftwareState()
	state.NextUpdate, err = s.nextSoftwareUpdate(ctx, c, state.Running)
	return state, err
}

func (s *softwareSync) nextSoftwareUpdate(ctx context.Context, c model.AIOConfig, running bool) (*time.Time, error) {
	if !c.SoftwareEnabled || running {
		return nil, nil
	}
	next, err := s.DB.Metadata.Software.NextSoftwareUpdate(ctx, c.SoftwareMinutes)
	if err != nil {
		return nil, err
	}
	return &next, nil
}

func (s *musicSync) MusicStatus(ctx context.Context, c model.AIOConfig) (model.MusicStatus, error) {
	state, err := s.DB.Metadata.Music.MusicStatus(ctx)
	if err != nil {
		return state, err
	}
	state.LiveEnabled = c.MusicBrainzSecret != ""
	state.Running = s.MusicState()
	state.NextUpdate, err = s.nextMusicUpdate(ctx, c, state.Running)
	return state, err
}

func (s *musicSync) nextMusicUpdate(ctx context.Context, c model.AIOConfig, running bool) (*time.Time, error) {
	if !c.MusicBrainzEnabled || running {
		return nil, nil
	}
	next, err := s.DB.Metadata.Music.NextMusicUpdate(ctx, c.MusicBrainzMinutes, c.MusicBrainzSecret != "")
	if err != nil {
		return nil, err
	}
	return &next, nil
}
