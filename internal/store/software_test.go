package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/software"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/settings"
)

func TestSoftwareStagingMergeProjectionAndCandidateSearch(t *testing.T) {
	ctx, db := sharingDatabase(t)
	cfg, err := db.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sel := software.SelectionFromConfig(cfg)
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.sw_sync_state SET selection='legacy-selection',complete=TRUE WHERE singleton`); err != nil {
		t.Fatal(err)
	}
	gen, _, err := db.Metadata.Software.BeginSoftwareSync(ctx, sel, "")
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
	if err = db.Metadata.Software.SaveSoftwareSourceBatch(ctx, gen, entries, int64(len(entries)), 0, false); err != nil {
		t.Fatal(err)
	}
	caskFlowIcons := []software.IconEntry{
		{Provider: software.IconProviderCaskFlow, ExternalID: "vlc", IconRef: "caskflow:vlc", SourceHash: strings.Repeat("a", 40)},
	}
	if err = db.Metadata.Software.SaveSoftwareProviderIcons(ctx, software.IconProviderCaskFlow, gen, caskFlowIcons, 0); err != nil {
		t.Fatal(err)
	}
	wgHash := strings.Repeat("b", 64)
	winGetIcons := []software.IconEntry{
		{Provider: software.IconProviderWinGet, ExternalID: "7zip.7zip", IconRef: "winget:" + wgHash + ".ico", SourceHash: strings.Repeat("c", 64)},
		{Provider: software.IconProviderWinGet, ExternalID: "empty.pkg", IconRef: "", SourceHash: strings.Repeat("d", 64)},
	}
	if err = db.Metadata.Software.SaveSoftwareIconBatch(ctx, software.IconProviderWinGet, gen, winGetIcons, 2, 0); err != nil {
		t.Fatal(err)
	}
	wikidataIcon := software.IconEntry{
		Provider: software.IconProviderWikidata, ExternalID: "q1", IconRef: "wikidata:a/ab/Pixelweave_%282026%29.svg/250px-Pixelweave_%282026%29.svg.png",
		SourceHash: strings.Repeat("f", 64), Name: "Pixelweave", Aliases: []string{"Example Pixelweave"},
	}
	if err = db.Metadata.Software.SaveSoftwareIconBatch(ctx, software.IconProviderWikidata, gen, []software.IconEntry{wikidataIcon}, 1, 0); err != nil {
		t.Fatal(err)
	}
	hashes, err := db.Metadata.Software.LoadSoftwareIconHashes(ctx, software.IconProviderWinGet)
	if err != nil || len(hashes) != 2 || hashes["7zip.7zip"].IconRef != "winget:"+wgHash+".ico" || hashes["empty.pkg"].SourceHash != strings.Repeat("d", 64) {
		t.Fatalf("unexpected WinGet icon hashes %+v err=%v", hashes, err)
	}
	loadedEntries, loadedIcons, err := db.Metadata.Software.LoadSoftwareStaging(ctx, sel.IncludeNVD, sel.IncludeIcons)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(loadedIcons, func(icon software.IconEntry) bool { return reflect.DeepEqual(icon, wikidataIcon) }) {
		t.Fatalf("the Wikidata icon or its names were lost: %+v", loadedIcons)
	}
	merged, stats := software.MergeCatalog(loadedEntries, loadedIcons, sel)
	if len(merged) != 1 || stats.IconsMatched != 1 {
		t.Fatalf("unexpected merge output: len=%d stats=%+v", len(merged), stats)
	}
	if err = db.Metadata.Software.StageMergedSoftwareCatalog(ctx, gen, merged, stats); err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Software.ProjectSoftwareCatalog(ctx, gen, nil); err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Software.SaveSoftwareCursors(ctx, SoftwareCursors{
		NVDSnapshot:           "2026-11-20T05:00:00Z",
		NVDSnapshotAt:         &now,
		NVDChangesThrough:     &now,
		WinGetSyncedAt:        &now,
		HomebrewSyncedAt:      &now,
		WinGetIconsETag:       `"wg-icons-v1"`,
		WinGetIconsSyncedAt:   &now,
		CaskFlowIconsETag:     `"cf-icons-v1"`,
		CaskFlowIconsSyncedAt: &now,
		WikidataIconsSyncedAt: &now,
		FullImport:            true,
	}); err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Software.FinishSoftwareSync(ctx, gen, gen, sel); err != nil {
		t.Fatal(err)
	}

	st, err := db.Metadata.Software.SoftwareStatus(ctx)
	if err != nil || !st.Complete || st.Selection != sel.Key() || st.Works != 1 || st.NVDEntries != 1 || st.WinGetEntries != 1 || st.HomebrewEntries != 1 ||
		st.Icons != 1 || st.IconsIndexed != 3 || st.WinGetIconsIndexed != 1 || st.CaskFlowIconsIndexed != 1 || st.WikidataIconsIndexed != 1 ||
		st.WinGetIconsSyncedAt == nil || st.CaskFlowIconsSyncedAt == nil || st.WikidataIconsSyncedAt == nil || st.IconsSyncedAt == nil {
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

func TestManualSoftwareChoicesFollowTheirProduct(t *testing.T) {
	ctx, db := sharingDatabase(t)
	sel := software.SelectionFromConfig(settings.DefaultAIOConfig())
	nvd := software.SourceEntry{Source: "nvd", ExternalID: "cpe:2.3:a:example:pixelweave", Name: "Example Pixelweave", Vendor: "Example", VendorNorm: "example", ProductNorm: "pixelweave", LatestVersion: "1.0"}
	winget := software.SourceEntry{Source: "winget", ExternalID: "Example.Pixelweave", Name: "Pixelweave", Vendor: "Example", VendorNorm: "example", ProductNorm: "pixelweave", LatestVersion: "1.0"}
	publish := func(entries ...software.SourceEntry) {
		t.Helper()
		gen, _, err := db.Metadata.Software.BeginSoftwareSync(ctx, sel, "")
		if err != nil {
			t.Fatal(err)
		}
		merged, stats := software.MergeCatalog(entries, nil, sel)
		if err = db.Metadata.Software.StageMergedSoftwareCatalog(ctx, gen, merged, stats); err != nil {
			t.Fatal(err)
		}
		if err = db.Metadata.Software.ProjectSoftwareCatalog(ctx, gen, nil); err != nil {
			t.Fatal(err)
		}
		if err = db.Metadata.Software.FinishSoftwareSync(ctx, gen, gen, sel); err != nil {
			t.Fatal(err)
		}
	}
	var key string
	var works, revision int
	publish(nvd)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('alpha','chosen','{"title":"Opaque Synthetic Record"}');
INSERT INTO aiosources.aio_match_reviews(provider_id,source_id,fingerprint,evidence_fingerprint,media_type,tmdb_id,software_key) VALUES('alpha','chosen','fixture','fixture','software','','cpe:a:example:pixelweave')`); err != nil {
		t.Fatal(err)
	}
	followWork(t, ctx, db, "", "cpe:a:example:pixelweave")
	nvd.LatestVersion = "1.1"
	publish(nvd)
	if err := db.pool.QueryRow(ctx, `SELECT revision FROM aiosources.aio_works WHERE software_key='cpe:a:example:pixelweave'`).Scan(&revision); err != nil || revision != 1 {
		t.Fatalf("a new version number withdrew the matches: revision %d, %v", revision, err)
	}
	publish(nvd, winget)
	if err := db.pool.QueryRow(ctx, `SELECT software_key,(SELECT count(*) FROM aiosources.aio_works WHERE media_type='software') FROM aiosources.aio_match_reviews WHERE source_id='chosen'`).Scan(&key, &works); err != nil || key != "winget:example.pixelweave" || works != 1 {
		t.Fatalf("the manual choice stayed on %q with %d catalog entries: %v", key, works, err)
	}
	if got := followedWorks(t, ctx, db); !slices.Equal(got, []string{">winget:example.pixelweave"}) {
		t.Fatalf("alerts after the key changed: %q", got)
	}
	// A package that disappears keeps the entry that was chosen for it.
	publish()
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_works WHERE software_key='winget:example.pixelweave'`).Scan(&works); err != nil || works != 1 {
		t.Fatalf("the chosen entry was removed: %d %v", works, err)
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
	st, err := db.Metadata.Software.SoftwareStatus(ctx)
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

func TestSoftwareProjectionResumesFromSavedCursor(t *testing.T) {
	ctx, db := sharingDatabase(t)
	sel := software.SelectionFromConfig(settings.DefaultAIOConfig())
	gen, _, err := db.Metadata.Software.BeginSoftwareSync(ctx, sel, "")
	if err != nil {
		t.Fatal(err)
	}
	const totalItems = 550
	entries := make([]software.SourceEntry, 0, totalItems)
	for i := 1; i <= totalItems; i++ {
		entries = append(entries, software.SourceEntry{
			Source:        "winget",
			ExternalID:    fmt.Sprintf("Synthetic.App%04d", i),
			Part:          "a",
			Name:          fmt.Sprintf("Synthetic App %04d", i),
			Vendor:        "Synthetic",
			VendorNorm:    "synthetic",
			ProductNorm:   fmt.Sprintf("app %04d", i),
			LatestVersion: "1.0.0",
			Platforms:     []string{"windows"},
		})
	}
	merged, stats := software.MergeCatalog(entries, nil, sel)
	if err = db.Metadata.Software.StageMergedSoftwareCatalog(ctx, gen, merged, stats); err != nil {
		t.Fatal(err)
	}

	cancelCtx, cancel := context.WithCancel(ctx)
	var firstChunks []int64
	err = db.Metadata.Software.ProjectSoftwareCatalog(cancelCtx, gen, func(n int64) {
		firstChunks = append(firstChunks, n)
		cancel()
	})
	if !errors.Is(err, context.Canceled) || !slices.Equal(firstChunks, []int64{500}) {
		t.Fatalf("unexpected canceled software projection: chunks=%v err=%v", firstChunks, err)
	}
	st, err := db.Metadata.Software.SoftwareStatus(ctx)
	if err != nil || st.MergeGeneration != gen || st.ProjectAfter == "" {
		t.Fatalf("software projection cursor was not saved: %+v err=%v", st, err)
	}
	// Once the initial attempt retry clock passes, merge_generation > 0 alone
	// must keep software due even if complete=TRUE and last_sync is recent.
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.sw_sync_state SET complete=TRUE,needs_full_import=FALSE,last_sync=now(),checked_at=now(),retry_at=NULL,sync_failures=0 WHERE singleton`); err != nil {
		t.Fatal(err)
	}
	due, err := db.Metadata.Software.SoftwareDue(ctx, 60)
	if err != nil || !due {
		t.Fatalf("unfinished software projection must remain due: due=%v err=%v", due, err)
	}

	// Starting a new sync with unchanged sources preserves merge_generation and project_after.
	runGen, _, err := db.Metadata.Software.BeginSoftwareSync(ctx, sel, "")
	if err != nil {
		t.Fatal(err)
	}
	st, err = db.Metadata.Software.SoftwareStatus(ctx)
	if err != nil || st.MergeGeneration != gen || st.ProjectAfter == "" {
		t.Fatalf("BeginSoftwareSync dropped saved merge checkpoint: %+v err=%v", st, err)
	}

	var secondChunks []int64
	if err = db.Metadata.Software.ProjectSoftwareCatalog(ctx, st.MergeGeneration, func(n int64) {
		secondChunks = append(secondChunks, n)
	}); err != nil || !slices.Equal(secondChunks, []int64{50}) {
		t.Fatalf("unexpected resumed software projection: chunks=%v err=%v", secondChunks, err)
	}
	if err = db.Metadata.Software.FinishSoftwareSync(ctx, runGen, st.MergeGeneration, sel); err != nil {
		t.Fatal(err)
	}
	st, err = db.Metadata.Software.SoftwareStatus(ctx)
	if err != nil || !st.Complete || st.Works != totalItems || st.MergeGeneration != 0 || st.ProjectAfter != "" {
		t.Fatalf("unexpected software status after resumed projection: %+v err=%v", st, err)
	}
}
