package store

import (
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestVirusTotalVerdictsSurviveLongNamesAndExpire(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	week := 7 * 24 * time.Hour
	first, second := strings.Repeat("a", 64), strings.Repeat("b", 64)
	name := strings.Repeat("Ж", 200) + ".zip"
	folder := strings.Repeat("c", 40) + ":" + strings.Repeat("Ж", 300) + "/"
	report := model.VirusTotalReport{SHA256: first, Filename: name, Verdict: "clean", ScannedAt: time.Now()}
	if err := db.Connections.SaveVirusTotalCache(ctx, report, folder+"one.zip"); err != nil {
		t.Fatal(err)
	}
	report.SHA256, report.Verdict = second, "malicious"
	if err := db.Connections.SaveVirusTotalCache(ctx, report, folder+"two.zip"); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{"one.zip": first, "two.zip": second, "three.zip": ""} {
		found, err := db.Connections.LookupVirusTotalCacheByRelease(ctx, folder+file, week)
		if err != nil {
			t.Fatal(err)
		}
		if (found == nil) != (want == "") || found != nil && (found.SHA256 != want || !strings.HasPrefix(name, found.Filename) || len(found.Filename) != 254) {
			t.Fatalf("%s: %+v", file, found)
		}
	}

	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.virustotal_scan_cache SET scanned_at=now()-interval '8 days' WHERE sha256=$1`, first); err != nil {
		t.Fatal(err)
	}
	for _, hours := range []int{0, 168} {
		if _, err := db.pool.Exec(ctx, `UPDATE aiosources.virustotal_settings SET cache_hours=$1`, hours); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Retention.PruneHistory(ctx); err != nil {
			t.Fatal(err)
		}
		expired, err := db.Connections.LookupVirusTotalCacheBySHA256(ctx, first, 5*week)
		if err != nil || (expired == nil) != (hours == 168) {
			t.Fatalf("%d hours: expired verdict %+v %v", hours, expired, err)
		}
		if kept, err := db.Connections.LookupVirusTotalCacheBySHA256(ctx, second, week); err != nil || kept == nil {
			t.Fatalf("%d hours: recent verdict removed, %v", hours, err)
		}
	}
}
