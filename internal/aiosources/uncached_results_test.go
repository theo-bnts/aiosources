package aiosources

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
)

// oldRelease publishes one release ten days old and makes uncached results last
// one percent of that age, which is 2 hours and 24 minutes.
func oldRelease(t *testing.T, ctx context.Context, s *Service, conn *pgx.Conn, hash string, services ...string) model.AIOConfig {
	t.Helper()
	seedMovie(t, ctx, s, conn, "source", "one", hash)
	if _, err := conn.Exec(ctx, `UPDATE aiosources.torrents SET first_seen_at=now()-interval '10 days'`); err != nil {
		t.Fatal(err)
	}
	c := configureDebrid(t, ctx, s, services...)
	c.UncachedPercent = 1
	if err := s.DB.SetAIOConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	return c
}

// ageAnswers makes every saved and remembered answer older.
func ageAnswers(t *testing.T, ctx context.Context, s *Service, conn *pgx.Conn, by time.Duration) {
	t.Helper()
	for _, statement := range []string{
		`UPDATE aiosources.aio_availability SET checked_at=checked_at-$1::interval`,
		`UPDATE aiosources.aio_shared_availability SET checked_at=checked_at-$1::interval`,
		`UPDATE aiosources.aio_resources SET checked_at=checked_at-$1::interval,last_attempt=last_attempt-$1::interval`,
	} {
		if _, err := conn.Exec(ctx, statement, by); err != nil {
			t.Fatal(err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for identity, item := range s.Debrid.recentVisitorMisses {
		item.CheckedAt = item.CheckedAt.Add(-by)
		s.Debrid.recentVisitorMisses[identity] = item
	}
}

func forEveryServiceAndAudience(t *testing.T, run func(t *testing.T, service string, visitor *PublicInstallation)) {
	for _, service := range []string{"alldebrid", "torbox"} {
		t.Run(service+" administrator", func(t *testing.T) { run(t, service, nil) })
		t.Run(service+" visitor", func(t *testing.T) {
			run(t, service, &PublicInstallation{Services: map[string]string{service: "visitor-key"}})
		})
	}
}

func TestUncachedResultsOfAnOldReleaseLastForAShareOfItsAge(t *testing.T) {
	forEveryServiceAndAudience(t, func(t *testing.T, service string, visitor *PublicInstallation) {
		ctx, s, conn := testService(t)
		hash := strings.Repeat("a", 40)
		c := oldRelease(t, ctx, s, conn, hash, service)
		account := newAllDebridAccount()
		var calls atomic.Int32
		var cached atomic.Bool
		s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if !account.serve(w, r) {
				serveTorBoxCache(w, r, cached.Load())
			}
		})
		check := func() (model.AIOAvailability, int32) {
			t.Helper()
			before := calls.Load()
			states, codes, err := checkMovies(t, ctx, s, c, []string{hash}, visitor, 1)
			waitForAllFlights(t, s)
			observed, known := states[service][hash]
			if err != nil || len(codes) != 0 || !known {
				t.Fatal("the release has no answer", states, codes, err)
			}
			return observed, calls.Load() - before
		}
		if observed, asked := check(); observed.Cached || asked == 0 {
			t.Fatal("unexpected first answer", observed, asked)
		}
		ageAnswers(t, ctx, s, conn, 2*time.Hour)
		if observed, asked := check(); observed.Cached || asked != 0 {
			t.Fatal("an old release was asked again too early", observed, asked)
		}
		ageAnswers(t, ctx, s, conn, 30*time.Minute)
		cached.Store(true)
		account.ready = true
		if observed, asked := check(); !observed.Cached || asked == 0 {
			t.Fatal("an expired answer was kept", observed, asked)
		}
		eventually(t, "the temporary magnets are removed", func() bool {
			jobs, err := s.DB.Availability.AIOCleanup(ctx, fingerprint("synthetic-key"))
			return err == nil && len(jobs) == 0 && account.left() == 0
		})
	})
}

func TestAcceptedDownloadEndsTheUncachedResultOfAnOldRelease(t *testing.T) {
	forEveryServiceAndAudience(t, func(t *testing.T, service string, visitor *PublicInstallation) {
		ctx, s, conn := testService(t)
		hash := strings.Repeat("a", 40)
		c := oldRelease(t, ctx, s, conn, hash, service)
		account := newAllDebridAccount()
		var finished atomic.Bool
		s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
			if account.serve(w, r) {
				return
			}
			switch r.URL.Path {
			case "/torrents/createtorrent":
				fmt.Fprintf(w, `{"success":true,"data":{"torrent_id":7,"hash":%q}}`, hash)
			case "/torrents/mylist":
				fmt.Fprintf(w, `{"success":true,"data":{"id":7,"hash":%q,"download_finished":false,"download_present":false,"files":[]}}`, hash)
			default:
				serveTorBoxCache(w, r, finished.Load())
			}
		})
		check := func() model.AIOAvailability {
			t.Helper()
			states, _, err := checkMovies(t, ctx, s, c, []string{hash}, visitor, 1)
			waitForAllFlights(t, s)
			if _, known := states[service][hash]; err != nil || !known {
				t.Fatal("the release has no answer", states, err)
			}
			return states[service][hash]
		}
		if check().Cached {
			t.Fatal("unexpected first answer")
		}
		ageAnswers(t, ctx, s, conn, time.Minute)
		preferences := model.StreamPreferences{Mode: "all"}
		var err error
		if visitor == nil {
			_, err = s.Player.PlaybackWithPreferences(ctx, service, "source", "one", "movie", "tt1234567", preferences)
		} else {
			visitor.Preferences = preferences
			_, err = s.Player.PublicPlayback(ctx, service, "source", "one", "movie", "tt1234567", visitor)
		}
		if !errors.Is(err, debrid.ErrPending) {
			t.Fatal("the service did not accept the download", err)
		}
		// This check happens while the service still downloads the release.
		if check().Cached {
			t.Fatal("a running download was shown as cached")
		}
		if _, err := conn.Exec(ctx, `UPDATE aiosources.aio_accepted_releases SET accepted_at=accepted_at-interval '10 minutes'`); err != nil {
			t.Fatal(err)
		}
		ageAnswers(t, ctx, s, conn, 9*time.Minute)
		finished.Store(true)
		account.ready = true
		if !check().Cached {
			t.Fatal("the finished download is still shown as not cached")
		}
	})
}

func TestRetryDelayOnlyPacesAlertsAndMissingAnswers(t *testing.T) {
	ctx, s, _ := testService(t)
	c := configureDebrid(t, ctx, s, "torbox")
	c.UncachedPercent = 1
	hashes := syntheticHashes(4)
	expired, usable, cached, unanswered := hashes[0], hashes[1], hashes[2], hashes[3]
	generation, err := s.DB.Availability.AIOCacheGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	account, now := fingerprint("synthetic-key"), time.Now()
	// One percent of eight hours is about 5 minutes.
	for _, hash := range hashes {
		if err := s.DB.Availability.AcceptRelease(ctx, "torbox", hash, now.Add(-8*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	resource := model.AIOResource{Generation: generation, Service: "torbox", Account: account, Key: "movie:example", Hashes: hashes, CheckedAt: now.Add(-time.Hour), LastAttempt: now.Add(-11 * time.Minute), Retry: 4}
	if err := s.DB.Availability.SaveAIOResource(ctx, resource); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.Availability.SaveAIOAvailabilityBatch(ctx, "torbox", account, []model.AIOAvailability{
		{Generation: generation, Hash: expired, CheckedAt: now.Add(-10 * time.Minute)},
		{Generation: generation, Hash: usable, CheckedAt: now.Add(-time.Minute)},
		{Generation: generation, Hash: cached, Cached: true, CheckedAt: now.Add(-10 * time.Minute)},
	}); err != nil {
		t.Fatal(err)
	}
	var asked atomic.Value
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
		asked.Store(r.URL.Query().Get("hash"))
		serveTorBoxCache(w, r, false)
	})
	check := func(trigger string) string {
		t.Helper()
		asked.Store("")
		if err := s.Debrid.checkResourceTriggered(ctx, "torbox", "synthetic-key", resource.Key, hashes, c, trigger); err != nil {
			t.Fatal(err)
		}
		return asked.Load().(string)
	}
	if got := check("automatic"); got != "" {
		t.Fatal("an alert ignored the retry delay", got)
	}
	if got := check("playback"); got != expired {
		t.Fatal("a person must only renew the expired answer", got)
	}
	saved, _, err := s.DB.Availability.AIOResource(ctx, "torbox", account, resource.Key)
	if err != nil || saved.Retry != resource.Retry {
		t.Fatal("renewing an answer lengthened the retry delay", saved.Retry, err)
	}
	saved.Generation, saved.LastAttempt = generation, now.Add(-49*time.Hour)
	if err := s.DB.Availability.SaveAIOResource(ctx, saved); err != nil {
		t.Fatal(err)
	}
	if got := check("automatic"); got != unanswered {
		t.Fatal("a due check must only ask for what has no usable answer", got)
	}
}

func TestAvailabilityValiditySettingsAreChecked(t *testing.T) {
	ctx, s, _ := testService(t)
	for name, change := range map[string]func(*model.AIOConfig){
		"refresh too low":  func(c *model.AIOConfig) { c.RefreshPercent = 0 },
		"refresh too high": func(c *model.AIOConfig) { c.RefreshPercent = 101 },
		"percent too low":  func(c *model.AIOConfig) { c.UncachedPercent = 0 },
		"percent too high": func(c *model.AIOConfig) { c.UncachedPercent = 101 },
	} {
		c, err := s.DB.AIOConfig(ctx)
		if err != nil || c.RefreshPercent != 50 || c.UncachedPercent != 1 {
			t.Fatal("unexpected defaults", c.RefreshPercent, c.UncachedPercent, err)
		}
		change(&c)
		if err := s.SaveConfig(ctx, c); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s was accepted: %v", name, err)
		}
	}
}
