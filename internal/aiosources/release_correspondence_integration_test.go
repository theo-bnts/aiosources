package aiosources

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestCrossSourceCorrespondencePropagationAndUnlinkLifecycle(t *testing.T) {
	ctx, s, conn := testService(t)
	publicSources(t, ctx, s, "source_a", "source_b")

	w := model.AIOWork{
		Type:         "movie",
		TMDB:         "555",
		IMDb:         "tt5550001",
		DisplayTitle: "Example Film",
		Titles:       []string{"Example Film"},
		Years:        []int{2024},
	}
	if err := s.DB.Metadata.Videos.SaveAIOWork(ctx, w, []string{"example film"}); err != nil {
		t.Fatal(err)
	}

	exactSize := int64(8_431_912_347)
	insert := func(provider, sourceID string, fields map[string]any) {
		t.Helper()
		b, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES($1,$2,$3)`, provider, sourceID, b); err != nil {
			t.Fatal(err)
		}
	}

	// Source A has only a blind MULTI title (no concrete language).
	insert("source_a", "a1", map[string]any{
		"title":     "Example.Film.2024.MULTI.1080p.BluRay.x264-EXGRP",
		"info_hash": strings.Repeat("1", 40),
		"size":      exactSize,
		"tmdb_id":   "555",
	})
	// Source B has the exact same non-rounded byte size and explicit French + English audio + French subtitles.
	insert("source_b", "b1", map[string]any{
		"title":     "Example.Film.2024.MULTI.VFF.1080p.BluRay.x264-EXGRP",
		"info_hash": strings.Repeat("2", 40),
		"size":      exactSize,
		"tmdb_id":   "555",
		"languages": []string{"MULTI", "Français (VFF/TrueFrench)", "ANGLAIS"},
		"sublangs":  []string{"fr"},
	})
	// Source C has a different non-multi language (German) on a conflicting rounded size -> must NOT link.
	insert("source_c", "c1", map[string]any{
		"title":     "Example.Film.2024.GERMAN.1080p.BluRay.x264-OTHER",
		"info_hash": strings.Repeat("3", 40),
		"size":      int64(4_509_715_661),
		"tmdb_id":   "555",
	})

	if err := s.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}

	// Verify status counts reflect the new cross-source correspondence group.
	status, err := s.DB.AIOStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.CorrespondenceGroups != 1 || status.CorrespondenceMembers != 2 || status.CorrespondenceEnriched != 1 || status.CorrespondencesPending != 0 {
		t.Fatalf("unexpected correspondence status: %+v", status)
	}

	// Verify Stremio streams for strict French filter now include source_a via cross-source propagation.
	token, err := testPrivateInstallation(t, ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	setTestInstallationPreferences(t, ctx, s, token, model.StreamPreferences{Language: "fr", Mode: "preferred"})
	streams, err := s.Player.Streams(ctx, "http://localhost", token, "movie", "tt5550001")
	if err != nil {
		t.Fatal(err)
	}
	if len(streams) != 2 {
		t.Fatalf("expected 2 French streams (source_a enriched + source_b), got %d: %+v", len(streams), streams)
	}
	for _, st := range streams {
		text := st.Name + "\n" + st.Title
		if !strings.Contains(text, "🇫🇷") && !strings.Contains(text, "French") {
			t.Fatalf("stream missing propagated language label: name=%q title=%q", st.Name, st.Title)
		}
	}

	// Inspect persisted correspondence group and verify unlink dissolves propagation cleanly.
	list, err := s.DB.ListReleaseCorrespondences(ctx, model.ReleaseCorrespondenceOptions{
		ListOptions:  model.ListOptions{Limit: 10},
		EnrichedOnly: true,
	})
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("list correspondences: items=%d err=%v", len(list.Items), err)
	}
	group := list.Items[0]
	if group.MatchRule != model.CorrespondenceRuleExactSize || !slices.Equal(group.PropagatedAudio, []string{"en", "fr", "multi"}) {
		t.Fatalf("unexpected group: %+v", group)
	}

	detail, err := s.DB.ReleaseCorrespondenceDetail(ctx, group.ID, "en")
	if err != nil || len(detail.Members) != 2 {
		t.Fatalf("detail: members=%d err=%v", len(detail.Members), err)
	}
	var occA string
	for _, m := range detail.Members {
		if m.ProviderID == "source_a" {
			occA = m.OccurrenceID
		}
	}
	if occA == "" {
		t.Fatal("missing source_a occurrence in correspondence detail")
	}

	nextID, err := s.Identification.UnlinkCorrespondenceMember(ctx, group.ID, occA)
	if err != nil {
		t.Fatal(err)
	}
	if nextID != 0 {
		t.Fatalf("expected 2-member group to dissolve after unlink, got group_id=%d", nextID)
	}

	// After unlinking source_a, strict French Stremio filter only returns source_b.
	afterStreams, err := s.Player.Streams(ctx, "http://localhost", token, "movie", "tt5550001")
	if err != nil {
		t.Fatal(err)
	}
	if len(afterStreams) != 1 {
		t.Fatalf("expected only 1 French stream after unlinking source_a, got %d", len(afterStreams))
	}

	// Recomputing correspondences must respect the persisted manual exclusion.
	if err := s.DB.QueueAllReleaseCorrespondences(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}
	afterRecompute, err := s.DB.AIOStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if afterRecompute.CorrespondenceGroups != 0 {
		t.Fatalf("manual exclusion was not respected on recompute: %+v", afterRecompute)
	}
}

// correspondenceFixture publishes one torrent per source with the same content.
func correspondenceFixture(t *testing.T, ctx context.Context, s *Service, conn *pgx.Conn, sources ...string) (occurrences map[string]string) {
	t.Helper()
	publicSources(t, ctx, s, sources...)
	for _, id := range []string{"101", "102"} {
		if err := s.DB.Metadata.Videos.SaveAIOWork(ctx, model.AIOWork{Type: "movie", TMDB: id, DisplayTitle: "Example Film", Titles: []string{"Example Film"}, Years: []int{2024}}, []string{"example film"}); err != nil {
			t.Fatal(err)
		}
	}
	occurrences = map[string]string{}
	for _, source := range sources {
		var occurrence string
		if err := conn.QueryRow(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields)
 VALUES($1,'item',jsonb_build_object('title','Example.Film.2024.1080p.BluRay.x264-EXGRP','info_hash',repeat('1',40),'size',8431912347,'tmdb_id','101')) RETURNING occurrence_id`, source).Scan(&occurrence); err != nil {
			t.Fatal(err)
		}
		occurrences[source] = occurrence
	}
	if err := s.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}
	return occurrences
}

// correspondenceGroups describes every group by its title, sources and count.
func correspondenceGroups(t *testing.T, ctx context.Context, conn *pgx.Conn) []string {
	t.Helper()
	rows, err := conn.Query(ctx, `SELECT concat_ws(' ',COALESCE(w.tmdb_id,g.scope),(SELECT string_agg(m.provider_id,',' ORDER BY m.provider_id) FROM aiosources.aio_release_group_members m WHERE m.group_id=g.id),g.member_count)
 FROM aiosources.aio_release_groups g LEFT JOIN aiosources.aio_works w ON w.id=g.work_id ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	groups, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return groups
}

func TestUnlinkedTorrentStaysApartUntilItIsRestored(t *testing.T) {
	ctx, s, conn := testService(t)
	occurrences := correspondenceFixture(t, ctx, s, conn, "source_a", "source_b")
	if got := correspondenceGroups(t, ctx, conn); !slices.Equal(got, []string{"101 source_a,source_b 2"}) {
		t.Fatalf("fixture: %q", got)
	}
	var group int64
	if err := conn.QueryRow(ctx, `SELECT id FROM aiosources.aio_release_groups`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Identification.UnlinkCorrespondenceMember(ctx, group, occurrences["source_a"]); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueueAllReleaseCorrespondences(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}
	if got := correspondenceGroups(t, ctx, conn); len(got) != 0 {
		t.Fatalf("one unlink did not hold: %q", got)
	}
	excluded, err := s.DB.ListReleaseCorrespondenceExclusions(ctx, model.ListOptions{ProviderID: "source_a", Query: "example.film"})
	if err != nil || excluded.Total != 1 || len(excluded.Items) != 1 || excluded.Items[0].OccurrenceID != occurrences["source_a"] {
		t.Fatalf("the unlinked torrent cannot be found: %+v %v", excluded, err)
	}
	if restored, err := s.Identification.RestoreCorrespondence(ctx, occurrences["source_a"]); err != nil || restored == 0 {
		t.Fatalf("restore: group %d, %v", restored, err)
	}
	if got := correspondenceGroups(t, ctx, conn); !slices.Equal(got, []string{"101 source_a,source_b 2"}) {
		t.Fatalf("restored groups: %q", got)
	}
	if _, err := s.Identification.RestoreCorrespondence(ctx, occurrences["source_a"]); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("restoring a linked torrent: %v", err)
	}
}

func TestReidentifiedTorrentJoinsItsNewCorrespondence(t *testing.T) {
	ctx, s, conn := testService(t)
	correspondenceFixture(t, ctx, s, conn, "source_a", "source_b", "source_c", "source_d", "source_e")
	move := func(title string, sources ...string) {
		t.Helper()
		if _, err := conn.Exec(ctx, `UPDATE aiosources.torrents SET fields=fields||jsonb_build_object('tmdb_id',$1::text) WHERE provider_id=ANY($2::text[])`, title, sources); err != nil {
			t.Fatal(err)
		}
		if err := s.Identification.Match(ctx); err != nil {
			t.Fatal(err)
		}
	}
	move("102", "source_d", "source_e")
	for _, step := range []struct {
		title string
		want  []string
	}{
		{"102", []string{"101 source_a,source_b 2", "102 source_c,source_d,source_e 3"}},
		{"101", []string{"101 source_a,source_b,source_c 3", "102 source_d,source_e 2"}},
	} {
		move(step.title, "source_c")
		if got := correspondenceGroups(t, ctx, conn); !slices.Equal(got, step.want) {
			t.Errorf("after the move to %s: got %q, want %q", step.title, got, step.want)
		}
	}
}
