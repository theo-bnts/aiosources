package store

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestUncachedAnswersFollowTheSameRuleEverywhere(t *testing.T) {
	ctx, db := sharingDatabase(t)
	generation, err := db.Availability.AIOCacheGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	day := 24 * time.Hour
	share := model.AIOConfig{CacheMinutes: 4320, UncachedMode: model.UncachedReleaseAge, UncachedPercent: 1, UncachedMinutes: 15}.AvailabilityWindow(now)
	fixed := model.AIOConfig{CacheMinutes: 4320, UncachedMode: model.UncachedFixed, UncachedPercent: 1, UncachedMinutes: 15}.AvailabilityWindow(now)
	for i, test := range []struct {
		name string
		// How long ago each source published and first listed the release.
		published []time.Duration
		seen      time.Duration
		accepted  time.Duration
		checked   time.Duration
		share     bool
		fixed     bool
	}{
		{name: "one percent of ten days", published: []time.Duration{10 * day}, seen: day, checked: 2 * time.Hour, share: true},
		{name: "after one percent of ten days", published: []time.Duration{10 * day}, seen: day, checked: 3 * time.Hour},
		{name: "recent release", published: []time.Duration{time.Hour}, seen: time.Hour, checked: 5 * time.Minute, fixed: true},
		{name: "oldest source", published: []time.Duration{time.Hour, 10 * day}, seen: time.Hour, checked: 2 * time.Hour, share: true},
		{name: "source without a date", seen: 10 * day, checked: 2 * time.Hour, share: true},
		{name: "date announced in the future", published: []time.Duration{-day}, seen: 10 * day, checked: 2 * time.Hour, share: true},
		{name: "cache validity", published: []time.Duration{10000 * day}, seen: day, checked: 73 * time.Hour},
		{name: "answer older than a download", published: []time.Duration{1000 * day}, seen: day, checked: 10 * time.Minute, accepted: 5 * time.Minute},
		{name: "answer during a download", published: []time.Duration{1000 * day}, seen: day, checked: 10 * time.Minute, accepted: 20 * time.Minute, fixed: true},
		{name: "answer long after a download", published: []time.Duration{1000 * day}, seen: day, checked: 2 * time.Hour, accepted: 10 * day, share: true},
		{name: "answer received during the request", published: []time.Duration{0}, seen: 0, checked: -time.Millisecond, share: true, fixed: true},
		{name: "unknown release", checked: time.Minute, fixed: true},
	} {
		hash := fmt.Sprintf("%040x", i+1)
		dates := []any{nil}
		if len(test.published) > 0 {
			dates = nil
			for _, age := range test.published {
				dates = append(dates, now.Add(-age).UTC().Format(time.RFC3339Nano))
			}
		}
		for source, date := range dates {
			if test.name == "unknown release" {
				break
			}
			if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields,first_seen_at) VALUES('source',$1,jsonb_strip_nulls(jsonb_build_object('title','Example','info_hash',$2::text,'published_at',$3::text)),$4)`, fmt.Sprint(i, "-", source), hash, date, now.Add(-test.seen)); err != nil {
				t.Fatal(err)
			}
		}
		if test.accepted > 0 {
			if err := db.Availability.AcceptRelease(ctx, "torbox", hash, now.Add(-test.accepted)); err != nil {
				t.Fatal(err)
			}
		}
		miss := model.AIOAvailability{Generation: generation, Shareable: true, Hash: hash, CheckedAt: now.Add(-test.checked)}
		if err := db.Availability.SaveAIOAvailability(ctx, "torbox", "account", miss); err != nil {
			t.Fatal(err)
		}
		if err := db.Availability.SaveAIOResource(ctx, model.AIOResource{Generation: generation, Service: "torbox", Account: "account", Key: hash, Hashes: []string{hash}, CheckedAt: now, LastAttempt: now}); err != nil {
			t.Fatal(err)
		}
		// Only the database clock decides that an answer comes from the future.
		if _, err := db.pool.Exec(ctx, `SELECT pg_sleep(GREATEST(0,extract(epoch FROM $1::timestamptz-clock_timestamp())))`, miss.CheckedAt); err != nil {
			t.Fatal(err)
		}
		for mode, window := range map[string]model.AvailabilityWindow{"share": share, "fixed": fixed} {
			want := map[string]bool{"share": test.share, "fixed": test.fixed}[mode]
			shared, err := db.Availability.SharedAvailability(ctx, "torbox", []string{hash}, window)
			if err != nil || (len(shared) == 1) != want {
				t.Errorf("%s, %s: shared answer usable %v, want %v, %v", test.name, mode, len(shared) == 1, want, err)
			}
			account, err := db.Availability.AIOAvailability(ctx, "torbox", "account", []string{hash}, window)
			if err != nil || (len(account) == 1) != want {
				t.Errorf("%s, %s: account answer usable %v, want %v, %v", test.name, mode, len(account) == 1, want, err)
			}
			kept, err := db.Availability.UsableMisses(ctx, "torbox", []model.AIOAvailability{miss}, window)
			if err != nil || kept[hash] != want {
				t.Errorf("%s, %s: unsaved answer usable %v, want %v, %v", test.name, mode, kept[hash], want, err)
			}
			waiting, err := db.Availability.AIOResources(ctx, "torbox", "account", window, 100, func(model.AIOResource) bool { return true })
			if listed := slices.ContainsFunc(waiting, func(r model.AIOResource) bool { return r.Key == hash }); err != nil || listed == want {
				t.Errorf("%s, %s: resource to recheck %v, want %v, %v", test.name, mode, listed, !want, err)
			}
		}
	}
	for mode, window := range map[string]model.AvailabilityWindow{"share": share, "fixed": fixed} {
		stats, err := db.Availability.SharedAvailabilityStats(ctx, window)
		if want := map[string]int64{"share": 6, "fixed": 4}[mode]; err != nil || len(stats) != 1 || stats[0].Uncached != want {
			t.Errorf("%s: statistics count %+v, want %d, %v", mode, stats, want, err)
		}
	}
}
