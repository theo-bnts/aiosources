package music

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func buildTarBZ2(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		body := files[name]
		hdr := &tar.Header{
			Name: name,
			Mode: 0644,
			Size: int64(len(body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	bzipPath, err := exec.LookPath("bzip2")
	if err != nil {
		t.Skip("bzip2 binary not available for archive compression test")
	}
	cmd := exec.Command(bzipPath, "-c")
	cmd.Stdin = &tarBuf
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("bzip2 compress test archive: %v", err)
	}
	return out.Bytes()
}

func TestIdentifiersAndExternalURLs(t *testing.T) {
	id := "ABCDEFAB-1234-4567-89AB-ABCDEFABCDEF"
	if got := MBID(id); got != "abcdefab-1234-4567-89ab-abcdefabcdef" {
		t.Fatalf("MBID(%q) = %q", id, got)
	}
	if got := MBID("https://musicbrainz.org/release-group/abcdefab-1234-4567-89ab-abcdefabcdef"); got != "abcdefab-1234-4567-89ab-abcdefabcdef" {
		t.Fatalf("MBID URL = %q", got)
	}
	if got := MBID("https://evil.example/release-group/abcdefab-1234-4567-89ab-abcdefabcdef"); got != "" {
		t.Fatalf("unexpected untrusted host MBID = %q", got)
	}
	if got := Barcode("0 1234-567890-1-2"); got != "0123456789012" {
		t.Fatalf("Barcode = %q", got)
	}
	if got := Barcode("123"); got != "" {
		t.Fatalf("short barcode accepted: %q", got)
	}
	if kind, did := DiscogsURL("https://www.discogs.com/master/990000042-Synthetic-Duo-Neon-Horizon"); kind != "master" || did != "990000042" {
		t.Fatalf("DiscogsURL master = (%q, %q)", kind, did)
	}
	if kind, did := DiscogsURL("https://www.discogs.com/fr/release/123456-Album"); kind != "release" || did != "123456" {
		t.Fatalf("DiscogsURL localized release = (%q, %q)", kind, did)
	}
	if kind, did := DiscogsURL("https://site.example/master/12345"); kind != "" || did != "" {
		t.Fatalf("non-discogs URL accepted: (%q, %q)", kind, did)
	}
	if got := DiscogsID("m990000042"); got != "master:990000042" {
		t.Fatalf("DiscogsID m-prefix = %q", got)
	}
	if got := WikidataURL("https://www.wikidata.org/wiki/Q990000042"); got != "Q990000042" {
		t.Fatalf("WikidataURL = %q", got)
	}
	if got := WikidataID("q990000042"); got != "Q990000042" {
		t.Fatalf("WikidataID = %q", got)
	}
	if got := CatalogNumber("TEST CD 123"); got != "testcd123" {
		t.Fatalf("CatalogNumber = %q", got)
	}
	if snap, ok := ExportSnapshot("20261114-002230/"); !ok || snap != "20261114-002230" {
		t.Fatalf("ExportSnapshot = (%q, %v)", snap, ok)
	}
	if _, ok := ExportSnapshot("../etc/passwd"); ok {
		t.Fatal("accepted path traversal snapshot")
	}
}

func TestStreamCoreAndCoverArtDumpArchives(t *testing.T) {
	core := buildTarBZ2(t, map[string]string{
		"TIMESTAMP":                           "2026-11-14 00:22:30.000000+00\n",
		"REPLICATION_SEQUENCE":                "182450\n",
		"SCHEMA_SEQUENCE":                     "31\n",
		"mbdump/release_group_primary_type":   "1\tAlbum\n2\tSingle\n",
		"mbdump/release_group_secondary_type": "1\tCompilation\n11\tAudiobook\n",
		"mbdump/release_status":               "1\tOfficial\n3\tBootleg\n",
		"mbdump/medium_format":                "1\tCD\n12\tDigital Media\n",
		"mbdump/language":                     "120\teng\teng\ten\tEnglish\t2\teng\n",
		"mbdump/artist":                       "10\taaaaaaaa-1111-4111-8111-111111111111\tSynthetic Duo\tSynthetic Duo\n",
		"mbdump/artist_alias":                 "1\t10\tシンセティック・デュオ\tja\n",
		"mbdump/artist_credit":                "20\tSynthetic Duo\t1\t10\t2020-01-01\t0\taaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa\n",
		"mbdump/artist_credit_name":           "20\t0\t10\tSynthetic Duo\t\n",
		"mbdump/release_group":                "30\tbbbbbbbb-2222-4222-8222-222222222222\tNeon Horizon\t20\t1\n",
		"mbdump/release":                      "40\t11111111-1111-1111-1111-111111111111\tNeon Horizon\t20\t30\t1\t\\N\t120\t28\t123456789012\n",
		"mbdump/release_country":              "40\t73\t2001\t3\t12\n",
		"mbdump/label":                        "50\t22222222-2222-2222-2222-222222222222\tOrbit Records\n",
		"mbdump/release_label":                "60\t40\t50\tCDX0042\n",
		"mbdump/medium":                       "70\t40\t1\t1\t\t0\t2020-01-01\t14\n",
		"mbdump/url":                          "80\t33333333-3333-3333-3333-333333333333\thttps://www.discogs.com/master/990000042\n81\t44444444-4444-4444-4444-444444444444\thttps://www.wikidata.org/wiki/Q990000043\n82\t55555555-5555-5555-5555-555555555555\thttps://unrelated.example/page\n",
		"mbdump/l_release_group_url":          "90\t1\t30\t80\n91\t2\t30\t81\n",
		"mbdump/release_group_gid_redirect":   "99999999-9999-9999-9999-999999999999\t30\n",
		"mbdump/track":                        "999999\tignored-track-data\n",
	})

	counts := map[string]int{}
	header, err := StreamDumpArchive(context.Background(), bytes.NewReader(core), WatchedCoreTables, 100, DumpResume{}, func(b DumpTableBatch) error {
		counts[b.Table] += b.Len()
		if b.Table == "track" {
			t.Fatal("heavy track table must be skipped")
		}
		if b.Table == "url" && len(b.URLs) != 2 {
			t.Fatalf("expected only Discogs + Wikidata URLs, got %d", len(b.URLs))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("StreamDumpArchive core failed: %v", err)
	}
	if header.ReplicationSequence != 182450 || header.SchemaSequence != 31 {
		t.Fatalf("unexpected header: %+v", header)
	}
	for _, table := range []string{"artist", "release_group", "release", "release_country", "label", "release_label", "medium", "url", "l_release_group_url", "release_group_gid_redirect"} {
		if counts[table] == 0 {
			t.Fatalf("expected decoded rows for %s", table)
		}
	}

	covers := buildTarBZ2(t, map[string]string{
		"SCHEMA_SEQUENCE":                "31\n",
		"mbdump/cover_art":               "123456789\t40\t\t7\t2\t2026-11-14 08:00:00+00\t0\timage/jpeg\t1024\t\\N\t\\N\t\\N\n",
		"mbdump/cover_art_type":          "123456789\t1\n123456789\t2\n",
		"mbdump/release_group_cover_art": "30\t40\n",
	})
	coverCounts := map[string]int{}
	_, err = StreamDumpArchive(context.Background(), bytes.NewReader(covers), WatchedCoverTables, 100, DumpResume{}, func(b DumpTableBatch) error {
		coverCounts[b.Table] += b.Len()
		for _, cover := range b.CoverArts {
			if cover.Ordering != 2 {
				t.Errorf("read the cover position from another column: %+v", cover)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("StreamDumpArchive covers failed: %v", err)
	}
	if coverCounts["cover_art"] != 1 || coverCounts["cover_art_type"] != 1 || coverCounts["release_group_cover_art"] != 1 {
		t.Fatalf("unexpected cover counts: %+v", coverCounts)
	}
}

func TestStreamDumpArchiveRejectsUnsupportedSchema(t *testing.T) {
	future := buildTarBZ2(t, map[string]string{
		"SCHEMA_SEQUENCE": "99\n",
		"mbdump/artist":   "1\taaaaaaaa-1111-4111-8111-111111111111\tTest\tTest\n",
	})
	_, err := StreamDumpArchive(context.Background(), bytes.NewReader(future), WatchedCoreTables, 100, DumpResume{}, func(DumpTableBatch) error {
		t.Fatal("must not emit rows for unsupported schema")
		return nil
	})
	if !errors.Is(err, ErrUnsupportedSchema) {
		t.Fatalf("expected ErrUnsupportedSchema, got %v", err)
	}
}

func TestStreamDumpArchiveResumesFromTableAndLine(t *testing.T) {
	core := buildTarBZ2(t, map[string]string{
		"SCHEMA_SEQUENCE":      "31\n",
		"REPLICATION_SEQUENCE": "182450\n",
		"mbdump/artist": strings.Join([]string{
			"10\taaaaaaaa-1111-4111-8111-111111111110\tArtist Zero\tZero",
			"11\taaaaaaaa-1111-4111-8111-111111111111\tArtist One\tOne",
			"12\taaaaaaaa-1111-4111-8111-111111111112\tArtist Two\tTwo",
		}, "\n") + "\n",
		"mbdump/release_group": strings.Join([]string{
			"30\tbbbbbbbb-2222-4222-8222-222222222230\tAlbum 1\t20\t1",
			"31\tbbbbbbbb-2222-4222-8222-222222222231\tAlbum 2\t20\t1",
			"32\tbbbbbbbb-2222-4222-8222-222222222232\tAlbum 3\t20\t1",
		}, "\n") + "\n",
		"mbdump/release": "40\t11111111-1111-1111-1111-111111111111\tAlbum 1\t20\t30\t1\n",
	})

	stopErr := errors.New("simulated interruption")
	var resume DumpResume
	seenArtistIDs := []int{}
	seenRGIDs := []int{}
	seenReleaseIDs := []int{}

	record := func(b DumpTableBatch) {
		for _, a := range b.Artists {
			seenArtistIDs = append(seenArtistIDs, a.ID)
		}
		for _, rg := range b.ReleaseGroups {
			seenRGIDs = append(seenRGIDs, rg.ID)
		}
		for _, r := range b.Releases {
			seenReleaseIDs = append(seenReleaseIDs, r.ID)
		}
		if b.TableDone {
			resume.TablesDone = append(resume.TablesDone, b.Table)
			resume.Table = ""
			resume.Line = 0
		} else {
			resume.Table = b.Table
			resume.Line = b.EndLine
		}
	}

	// First pass stops right after the first partial batch (line 2 of a 3-line table).
	_, err := StreamDumpArchive(context.Background(), bytes.NewReader(core), WatchedCoreTables, 2, DumpResume{}, func(b DumpTableBatch) error {
		record(b)
		if !b.TableDone {
			return stopErr
		}
		return nil
	})
	if !errors.Is(err, stopErr) {
		t.Fatalf("expected simulated interruption, got %v", err)
	}
	if resume.Table == "" || resume.Line != 2 {
		t.Fatalf("expected mid-table resume cursor at line 2, got %+v", resume)
	}

	// Second pass must skip completed tables and lines <= 2 without emitting duplicates.
	doneSet := map[string]bool{}
	for _, tbl := range resume.TablesDone {
		doneSet[tbl] = true
	}
	header, err := StreamDumpArchive(context.Background(), bytes.NewReader(core), WatchedCoreTables, 2, resume, func(b DumpTableBatch) error {
		if doneSet[b.Table] {
			t.Fatalf("already-completed table %q was emitted again", b.Table)
		}
		record(b)
		return nil
	})
	if err != nil || header.ReplicationSequence != 182450 {
		t.Fatalf("resumed stream failed: header=%+v err=%v", header, err)
	}
	if len(seenArtistIDs) != 3 || len(seenRGIDs) != 3 || len(seenReleaseIDs) != 1 {
		t.Fatalf("resumed stream duplicated or missed rows: artists=%v rgs=%v releases=%v", seenArtistIDs, seenRGIDs, seenReleaseIDs)
	}
}

func TestParseReplicationPacketFiltersWatchedAndCoverTables(t *testing.T) {
	pending := strings.Join([]string{
		`1` + "\t" + `"musicbrainz"."release_group"` + "\t" + `i` + "\t" + `100` + "\t" + `\N` + "\t" + `{"id":30,"gid":"bbbbbbbb-2222-4222-8222-222222222222","name":"Neon Horizon","artist_credit":20,"type":1}` + "\t" + `0`,
		`2` + "\t" + `"musicbrainz"."track"` + "\t" + `i` + "\t" + `100` + "\t" + `\N` + "\t" + `{"id":999,"name":"Cerulean Loops"}` + "\t" + `0`,
		`3` + "\t" + `"cover_art_archive"."cover_art"` + "\t" + `i` + "\t" + `101` + "\t" + `\N` + "\t" + `{"id":123456,"release":40,"ordering":1}` + "\t" + `0`,
		`4` + "\t" + `"cover_art_archive"."cover_art_type"` + "\t" + `i` + "\t" + `101` + "\t" + `\N` + "\t" + `{"id":123456,"type_id":1}` + "\t" + `0`,
	}, "\n") + "\n"

	archive := buildTarBZ2(t, map[string]string{
		"TIMESTAMP":                     "2026-11-21 12:00:00+00\n",
		"REPLICATION_SEQUENCE":          "182451\n",
		"SCHEMA_SEQUENCE":               "31\n",
		"DBMIRROR_VERSION":              "2\n",
		"mbdump/dbmirror2.pending_data": pending,
	})

	pkt, err := ParseReplicationPacket(context.Background(), bytes.NewReader(archive), true)
	if err != nil {
		t.Fatalf("ParseReplicationPacket failed: %v", err)
	}
	if pkt.ReplicationSequence != 182451 || pkt.SchemaSequence != 31 {
		t.Fatalf("unexpected packet header: %+v", pkt.DumpHeader)
	}
	if len(pkt.Changes) != 3 {
		t.Fatalf("expected 3 watched changes (skipping track), got %d", len(pkt.Changes))
	}
	if pkt.Changes[0].Table != "release_group" || pkt.Changes[1].Schema != "cover_art_archive" {
		t.Fatalf("unexpected changes: %+v", pkt.Changes)
	}

	// Without covers enabled, cover_art_archive mutations are skipped.
	pktNoCovers, err := ParseReplicationPacket(context.Background(), bytes.NewReader(archive), false)
	if err != nil {
		t.Fatalf("ParseReplicationPacket(no covers) failed: %v", err)
	}
	if len(pktNoCovers.Changes) != 1 {
		t.Fatalf("expected 1 change without covers, got %d", len(pktNoCovers.Changes))
	}
}

func TestMusicArchivesRejectIncompleteData(t *testing.T) {
	ctx := context.Background()
	core := map[string]string{
		"SCHEMA_SEQUENCE":            "31\n",
		"REPLICATION_SEQUENCE":       "\n",
		"mbdump/replication_control": "1\t31\t100\t2026-11-21 12:00:00+00\n",
		"mbdump/release_group":       "30\tbbbbbbbb-2222-4222-8222-222222222222\tNeon Horizon\t20\t1\n",
		"mbdump/release":             "40\t11111111-1111-1111-1111-111111111111\tNeon Horizon\t20\t30\t1\n",
	}
	acceptBatch := func(DumpTableBatch) error { return nil }
	archive := buildTarBZ2(t, core)
	header, err := StreamDumpArchive(ctx, bytes.NewReader(archive), WatchedCoreTables, 100, DumpResume{}, acceptBatch)
	if err != nil || header.ReplicationSequence != 100 {
		t.Fatalf("dump replication control was not restored: %+v, %v", header, err)
	}
	if _, err := StreamDumpArchive(ctx, bytes.NewReader(archive[:len(archive)-4]), WatchedCoreTables, 100, DumpResume{}, acceptBatch); err == nil {
		t.Fatal("truncated bzip2 footer was accepted")
	}
	delete(core, "mbdump/release")
	if _, err := StreamDumpArchive(ctx, bytes.NewReader(buildTarBZ2(t, core)), WatchedCoreTables, 100, DumpResume{}, acceptBatch); err == nil {
		t.Fatal("a dump missing releases was accepted")
	}
	packet := map[string]string{"SCHEMA_SEQUENCE": "31\n", "REPLICATION_SEQUENCE": "101\n"}
	missing := buildTarBZ2(t, packet)
	if _, err := ParseReplicationPacket(ctx, bytes.NewReader(missing), false); !errors.Is(err, ErrIncompleteReplication) {
		t.Fatalf("a complete archive missing pending data must trigger export recovery: %v", err)
	}
	if _, err := ParseReplicationPacket(ctx, bytes.NewReader(missing[:len(missing)-4]), false); err == nil || errors.Is(err, ErrIncompleteReplication) {
		t.Fatalf("a truncated transfer should be retried as a transfer failure: %v", err)
	}
	packet["mbdump/dbmirror2.pending_data"] = "1\tmusicbrainz.release\ti\t101\t\\N\tinvalid-json\n"
	if _, err := ParseReplicationPacket(ctx, bytes.NewReader(buildTarBZ2(t, packet)), false); !errors.Is(err, ErrIncompleteReplication) {
		t.Fatalf("a packet with an unreadable release change must trigger recovery: %v", err)
	}
	packet["mbdump/dbmirror2.pending_data"] = ""
	if _, err := ParseReplicationPacket(ctx, bytes.NewReader(buildTarBZ2(t, packet)), false); err != nil {
		t.Fatalf("a valid packet with no changes failed: %v", err)
	}
}

func TestParseRecordMusicAndExclusions(t *testing.T) {
	flac := ParseRecord(model.AIORecord{
		Title: "Synthetic Duo - Neon Horizon (2001) [FLAC 24bit-96kHz]",
	})
	if flac.Kind != "lossless" || flac.Artist != "Synthetic Duo" || flac.Title != "Neon Horizon" || !slices.Equal(flac.Years, []int{2001}) {
		t.Fatalf("unexpected lossless parse: %+v", flac)
	}

	mp3 := ParseRecord(model.AIORecord{
		Title:      "VA - Example Coast Sessions (2020) [MP3 320]",
		MusicHints: model.MusicHints{Categories: []int{3010}},
	})
	if mp3.Kind != "mp3" || mp3.Artist != "Various Artists" || mp3.Title != "Example Coast Sessions" || !slices.Equal(mp3.Years, []int{2020}) {
		t.Fatalf("unexpected mp3 parse: %+v", mp3)
	}

	discog := ParseRecord(model.AIORecord{
		Title: "Synthetic Duo - Complete Discography (1997-2023) [FLAC]",
	})
	if !discog.Collection {
		t.Fatalf("expected collection flag for discography: %+v", discog)
	}

	// Audiobooks (category 3030 or audiobook keyword) must remain owned by Books.
	audiobook := ParseRecord(model.AIORecord{
		Title:      "Morgan Vale - Zelo (Audiobook) [MP3]",
		MusicHints: model.MusicHints{Categories: []int{3030}},
	})
	if audiobook.Kind != "" {
		t.Fatalf("audiobook must not be classified as music: %+v", audiobook)
	}

	// Video releases with FLAC audio tracks must not be classified as music.
	video := ParseRecord(model.AIORecord{
		Title: "Cloudharbor.6060.2003.1080p.BluRay.x264.FLAC-GROUP",
	})
	if video.Kind != "" {
		t.Fatalf("video release must not be classified as music: %+v", video)
	}
}

func TestFormatWordsOfAnArtistDoNotSetTheQuality(t *testing.T) {
	for title, want := range map[string]string{
		"The Grey Ape - Paper Lanterns (2019) [MP3 320]":             "mp3",
		"Jane Example - Paper Lanterns (Ape Remix) (2019) [MP3 320]": "mp3",
		"Jane Example - Paper Lanterns (2019) [APE]":                 "lossless",
		"Jane Example - Paper Lanterns [2019, APE, CUE]":             "lossless",
		"Jane Example - Paper Lanterns (2019) APE+CUE":               "lossless",
		"Jane Example - Paper Lanterns (2019) (WV)":                  "lossless",
		"Jane Example - Paper Lanterns (2019) [V0]":                  "mp3",
		"Jane Example - Paper Lanterns v2.5.1":                       "music",
	} {
		if got := ParseRecord(musicRecord(title)); got.Kind != want {
			t.Errorf("%s: quality %q, want %q", title, got.Kind, want)
		}
	}
}
