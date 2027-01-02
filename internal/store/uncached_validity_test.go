package store

import (
	"fmt"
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
	window := model.AIOConfig{CacheMinutes: 4320, UncachedPercent: 1}.AvailabilityWindow(now)
	usable := int64(0)
	for i, test := range []struct {
		name string
		// How long ago each source published and first listed the release.
		published []time.Duration
		seen      time.Duration
		accepted  time.Duration
		checked   time.Duration
		usable    bool
	}{
		{name: "one percent of ten days", published: []time.Duration{10 * day}, seen: day, checked: 2 * time.Hour, usable: true},
		{name: "after one percent of ten days", published: []time.Duration{10 * day}, seen: day, checked: 3 * time.Hour},
		{name: "recent release", published: []time.Duration{time.Hour}, seen: time.Hour, checked: 5 * time.Minute},
		{name: "oldest source", published: []time.Duration{time.Hour, 10 * day}, seen: time.Hour, checked: 2 * time.Hour, usable: true},
		{name: "source without a date", seen: 10 * day, checked: 2 * time.Hour, usable: true},
		{name: "date announced in the future", published: []time.Duration{-day}, seen: 10 * day, checked: 2 * time.Hour, usable: true},
		{name: "cache validity", published: []time.Duration{10000 * day}, seen: day, checked: 73 * time.Hour},
		{name: "answer older than a download", published: []time.Duration{1000 * day}, seen: day, checked: 10 * time.Minute, accepted: 5 * time.Minute},
		{name: "answer during a download", published: []time.Duration{1000 * day}, seen: day, checked: 10 * time.Minute, accepted: 20 * time.Minute},
		{name: "answer long after a download", published: []time.Duration{1000 * day}, seen: day, checked: 2 * time.Hour, accepted: 10 * day, usable: true},
		{name: "answer received during the request", published: []time.Duration{0}, seen: 0, checked: -time.Millisecond, usable: true},
		{name: "unknown release", checked: time.Minute},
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
		// Only the database clock decides that an answer comes from the future.
		if _, err := db.pool.Exec(ctx, `SELECT pg_sleep(GREATEST(0,extract(epoch FROM $1::timestamptz-clock_timestamp())))`, miss.CheckedAt); err != nil {
			t.Fatal(err)
		}
		shared, err := db.Availability.SharedAvailability(ctx, "torbox", []string{hash}, window)
		if err != nil || (len(shared) == 1) != test.usable {
			t.Errorf("%s: shared answer usable %v, want %v, %v", test.name, len(shared) == 1, test.usable, err)
		}
		account, err := db.Availability.AIOAvailability(ctx, "torbox", "account", []string{hash}, window)
		if err != nil || (len(account) == 1) != test.usable {
			t.Errorf("%s: account answer usable %v, want %v, %v", test.name, len(account) == 1, test.usable, err)
		}
		kept, err := db.Availability.UsableMisses(ctx, "torbox", []model.AIOAvailability{miss}, window)
		if err != nil || kept[hash] != test.usable {
			t.Errorf("%s: unsaved answer usable %v, want %v, %v", test.name, kept[hash], test.usable, err)
		}
		if test.usable {
			usable++
		}
	}
	stats, err := db.Availability.SharedAvailabilityStats(ctx, window)
	if err != nil || len(stats) != 1 || stats[0].Uncached != usable {
		t.Errorf("statistics count %+v, want %d, %v", stats, usable, err)
	}
}
