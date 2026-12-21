package aiosources

import (
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestInformationSchedulesSkipDisabledOrRunningImports(t *testing.T) {
	s := newService()
	ctx := t.Context()
	for _, running := range []bool{false, true} {
		c := model.AIOConfig{OpenLibraryEnabled: running, IGDBEnabled: running, SoftwareEnabled: running, MusicBrainzEnabled: running}
		check := func(next *time.Time, err error) {
			t.Helper()
			if err != nil || next != nil {
				t.Errorf("running=%v: got deadline %v, error %v", running, next, err)
			}
		}
		check(s.Books.nextBookUpdate(ctx, c, running))
		check(s.Games.nextGameUpdate(ctx, c, running, nil))
		check(s.Software.nextSoftwareUpdate(ctx, c, running))
		check(s.Music.nextMusicUpdate(ctx, c, running))
	}
}

func TestGameScheduleReusesStatusIncludingRetry(t *testing.T) {
	s := newService()
	last := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	retry := last.Add(time.Hour)
	state := model.GameStatus{LastSync: &last, RetryAt: &retry}
	next, err := s.Games.nextGameUpdate(t.Context(), model.AIOConfig{IGDBEnabled: true, IGDBMinutes: 15}, false, &state)
	if err != nil || next == nil || !next.Equal(retry) {
		t.Fatalf("expected retry deadline %v, got %v, %v", retry, next, err)
	}
}
