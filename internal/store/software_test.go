package store

import (
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/software"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func TestSoftwareSelectionKeyChangesOnlyOnMeaningfulFilterChanges(t *testing.T) {
	base := model.AIOConfig{
		SoftwareIncludeNVD:     true,
		SoftwareExcludePlugins: true,
		SoftwareIncludeOS:      false,
		SoftwareIncludeIcons:   true,
		SoftwarePlatforms:      []string{"windows", "macos", "linux", "android", "ios"},
	}
	reordered := base
	reordered.SoftwarePlatforms = []string{"iOS", "LINUX", "windows", "Android", "macOS"}
	if SoftwareSelectionKey(base) != SoftwareSelectionKey(reordered) {
		t.Fatalf("reordered platforms produced different keys: %q vs %q", SoftwareSelectionKey(base), SoftwareSelectionKey(reordered))
	}

	noIcons := base
	noIcons.SoftwareIncludeIcons = false
	if SoftwareSelectionKey(base) == SoftwareSelectionKey(noIcons) {
		t.Fatal("toggling icons index kept the same selection key")
	}

	withOS := base
	withOS.SoftwareIncludeOS = true
	if SoftwareSelectionKey(base) == SoftwareSelectionKey(withOS) {
		t.Fatal("toggling operating systems kept the same selection key")
	}

	noNVD := base
	noNVD.SoftwareIncludeNVD = false
	if SoftwareSelectionKey(base) == SoftwareSelectionKey(noNVD) {
		t.Fatal("toggling NVD CPE catalog kept the same selection key")
	}
}

func TestSoftwareStagingMergeProjectionAndCandidateSearch(t *testing.T) {
	ctx, db := sharingDatabase(t)
	cfg, err := db.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sel := SoftwareSelection(cfg)
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.sw_sync_state SET selection='legacy-selection',complete=TRUE WHERE singleton`); err != nil {
		t.Fatal(err)
	}
	gen, err := db.BeginSoftwareSync(ctx, sel, "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	entries := []software.SourceEntry{
		{
			Source:        "winget",
			ExternalID:    "VideoLAN.VLC",
			Part:          "a",
			Name:          "VLC media player",
			Vendor:        "VideoLAN",
			VendorNorm:    "videolan",
			ProductNorm:   "vlc media player",
			Description:   "Free and open source multimedia player.",
			License:       "GPL-2.0",
			LatestVersion: "3.0.21",
			HomepageKey:   "host:videolan.org",
			Platforms:     []string{"windows"},
			Tags:          []string{"media", "video"},
			Aliases:       []string{"vlc"},
		},
		{
			Source:        "homebrew",
			ExternalID:    "vlc",
			Part:          "a",
			Name:          "VLC media player",
			ProductNorm:   "vlc media player",
			Description:   "Multimedia player",
			LatestVersion: "3.0.21",
			HomepageKey:   "host:videolan.org",
			Platforms:     []string{"macos"},
			Aliases:       []string{"VLC"},
		},
		{
			Source:         "nvd",
			ExternalID:     "cpe:2.3:a:videolan:vlc_media_player",
			Part:           "a",
			Name:           "VideoLAN VLC Media Player",
			Vendor:         "VideoLAN",
			VendorNorm:     "videolan",
			ProductNorm:    "vlc media player",
			LatestVersion:  "3.0.21",
			HomepageKey:    "host:videolan.org",
			Platforms:      []string{"linux", "windows"},
			LastModifiedAt: &now,
		},
	}
	if err = db.SaveSoftwareSourceBatch(ctx, gen, entries, int64(len(entries)), 0, false); err != nil {
		t.Fatal(err)
	}
	caskFlowIcons := []software.IconEntry{
		{Provider: software.IconProviderCaskFlow, ExternalID: "vlc", IconRef: "caskflow:vlc", SourceHash: strings.Repeat("a", 40)},
	}
	if err = db.SaveSoftwareProviderIcons(ctx, software.IconProviderCaskFlow, gen, caskFlowIcons, 0); err != nil {
		t.Fatal(err)
	}
	wgHash := strings.Repeat("b", 64)
	winGetIcons := []software.IconEntry{
		{Provider: software.IconProviderWinGet, ExternalID: "7zip.7zip", IconRef: "winget:" + wgHash + ".ico", SourceHash: strings.Repeat("c", 64)},
		{Provider: software.IconProviderWinGet, ExternalID: "empty.pkg", IconRef: "", SourceHash: strings.Repeat("d", 64)},
	}
	if err = db.SaveSoftwareIconBatch(ctx, gen, winGetIcons, 2, 0); err != nil {
		t.Fatal(err)
	}
	// Updating a WinGet entry whose newer manifest lacks an icon must preserve its prior icon_ref.
	if err = db.SaveSoftwareIconBatch(ctx, gen, []software.IconEntry{
		{Provider: software.IconProviderWinGet, ExternalID: "7zip.7zip", IconRef: "", SourceHash: strings.Repeat("e", 64)},
	}, 1, 0); err != nil {
		t.Fatal(err)
	}
	hashes, err := db.LoadSoftwareIconHashes(ctx, software.IconProviderWinGet)
	if err != nil || hashes["7zip.7zip"].IconRef != "winget:"+wgHash+".ico" || hashes["7zip.7zip"].SourceHash != strings.Repeat("e", 64) {
		t.Fatalf("expected prior WinGet icon to survive icon-less version bump, got %+v err=%v", hashes, err)
	}
	loadedEntries, loadedIcons, err := db.LoadSoftwareStaging(ctx, sel.IncludeNVD, sel.IncludeIcons)
	if err != nil {
		t.Fatal(err)
	}
	merged, stats := software.MergeCatalog(loadedEntries, loadedIcons, sel)
	if len(merged) != 1 || stats.IconsMatched != 1 {
		t.Fatalf("unexpected merge output: len=%d stats=%+v", len(merged), stats)
	}
	if err = db.ProjectSoftwareCatalog(ctx, gen, merged, stats.Filtered, nil); err != nil {
		t.Fatal(err)
	}
	if err = db.FinishSoftwareSync(ctx, gen, SoftwareSyncMeta{
		NVDSnapshot:           "2026-11-20T05:00:00Z",
		NVDSnapshotAt:         &now,
		NVDChangesThrough:     &now,
		WinGetSyncedAt:        &now,
		HomebrewSyncedAt:      &now,
		WinGetIconsETag:       `"wg-icons-v1"`,
		WinGetIconsSyncedAt:   &now,
		CaskFlowIconsETag:     `"cf-icons-v1"`,
		CaskFlowIconsSyncedAt: &now,
		FullImport:            true,
	}, sel); err != nil {
		t.Fatal(err)
	}

	st, err := db.SoftwareStatus(ctx)
	if err != nil || !st.Complete || st.Selection != sel.Key() || st.Works != 1 || st.NVDEntries != 1 || st.WinGetEntries != 1 || st.HomebrewEntries != 1 ||
		st.Icons != 1 || st.IconsIndexed != 2 || st.WinGetIconsIndexed != 1 || st.CaskFlowIconsIndexed != 1 ||
		st.WinGetIconsSyncedAt == nil || st.CaskFlowIconsSyncedAt == nil || st.IconsSyncedAt == nil {
		t.Fatalf("unexpected software status: %+v err=%v", st, err)
	}

	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	works, overflow, err := searchAIOCandidates(ctx, tx, model.AIOCandidateFilter{
		Type:      "software",
		Title:     "vlc media player",
		ExactOnly: true,
	})
	if err != nil || overflow || len(works) != 1 || works[0].SoftwareKey != "winget:videolan.vlc" || works[0].PosterPath != "caskflow:vlc" {
		t.Fatalf("software candidate search failed: works=%+v overflow=%v err=%v", works, overflow, err)
	}
	byCPE, _, err := searchAIOCandidates(ctx, tx, model.AIOCandidateFilter{
		Type:   "software",
		NVDCPE: "cpe:2.3:a:videolan:vlc_media_player",
	})
	if err != nil || len(byCPE) != 1 || byCPE[0].SoftwareKey != "winget:videolan.vlc" {
		t.Fatalf("software CPE candidate search failed: works=%+v err=%v", byCPE, err)
	}
}

func TestSoftwareIconsMigrationPurgesLegacyRefsAndEnforcesConstraints(t *testing.T) {
	ctx, db := releasedDatabase(t, 112)
	if err := db.migrateThrough(ctx, 116); err != nil {
		t.Fatalf("migrate to 116 failed: %v", err)
	}
	if _, err := db.pool.Exec(ctx, `
		INSERT INTO aiosources.sw_icons(reference,name,normalized,sw_seen) VALUES('vlc','VLC','vlc',1);
		INSERT INTO aiosources.sw_catalog(software_key,name,normalized,vendor,vendor_norm,part,icon_ref,sw_generation)
		 VALUES('winget:videolan.vlc','VLC media player','vlc media player','VideoLAN','videolan','a','vlc',1);
		INSERT INTO aiosources.aio_works(media_type,software_key,display_title,years,poster_path,software_normalized,software_data,sw_generation)
		 VALUES('software','winget:videolan.vlc','VLC media player','{}','vlc','vlc media player','{"vendor":"VideoLAN","icon_ref":"vlc","has_icon":true}',1);
		UPDATE aiosources.sw_sync_state SET complete=TRUE,works=1,icons=1,icons_indexed=1,icons_etag='"old"',icons_synced_at=now() WHERE singleton;
	`); err != nil {
		t.Fatalf("seed v116 software state failed: %v", err)
	}

	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate to latest (117) failed: %v", err)
	}

	var catalogRef, workPoster, vendor string
	var hasIconKey bool
	if err := db.pool.QueryRow(ctx, `SELECT icon_ref FROM aiosources.sw_catalog WHERE software_key='winget:videolan.vlc'`).Scan(&catalogRef); err != nil || catalogRef != "" {
		t.Fatalf("expected legacy sw_catalog.icon_ref to be cleared, got %q err=%v", catalogRef, err)
	}
	if err := db.pool.QueryRow(ctx, `SELECT poster_path,COALESCE(software_data->>'vendor',''),(software_data ? 'icon_ref' OR software_data ? 'has_icon') FROM aiosources.aio_works WHERE software_key='winget:videolan.vlc'`).Scan(&workPoster, &vendor, &hasIconKey); err != nil || workPoster != "" || vendor != "VideoLAN" || hasIconKey {
		t.Fatalf("unexpected migrated aio_works row: poster=%q vendor=%q hasIconKey=%v err=%v", workPoster, vendor, hasIconKey, err)
	}
	st, err := db.SoftwareStatus(ctx)
	if err != nil || !st.Complete || st.Icons != 0 || st.IconsIndexed != 0 || st.WinGetIconsIndexed != 0 || st.CaskFlowIconsIndexed != 0 || st.IconsETag != "" || st.IconsSyncedAt != nil {
		t.Fatalf("unexpected migrated sw_sync_state: %+v err=%v", st, err)
	}

	// Unprefixed legacy icon references and traversal paths must be rejected by CHECK constraints.
	for _, bad := range []string{"vlc", "selfhst:vlc", "caskflow:foo..bar", "winget:short.ico", "https://evil.example/a.png"} {
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.sw_icons(provider,external_id,icon_ref) VALUES('caskflow','bad',$1)`, bad); err == nil {
			t.Fatalf("sw_icons accepted invalid icon_ref %q", bad)
		}
		if _, err := db.pool.Exec(ctx, `UPDATE aiosources.sw_catalog SET icon_ref=$1 WHERE software_key='winget:videolan.vlc'`, bad); err == nil {
			t.Fatalf("sw_catalog accepted invalid icon_ref %q", bad)
		}
	}
}
