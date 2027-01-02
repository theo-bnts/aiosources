package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/software"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func TestTorrentsOccurrenceIDNonUniqueAllowsKeyShare(t *testing.T) {
	ctx, db := sharingDatabase(t)
	var indisunique bool
	if err := db.pool.QueryRow(ctx, `SELECT i.indisunique
FROM pg_index i
JOIN pg_class c ON c.oid=i.indexrelid
WHERE c.relnamespace='aiosources'::regnamespace AND c.relname='torrents_occurrence_id'`).Scan(&indisunique); err != nil {
		t.Fatal(err)
	}
	if indisunique {
		t.Fatal("torrents_occurrence_id must be non-unique to avoid HEAP_KEYS_UPDATED lock escalation")
	}

	if _, err := db.pool.Exec(ctx, `
INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
 ('p1','1','{"title":"Movie A"}'),
 ('p1','2','{"title":"Movie B"}');
INSERT INTO aiosources.aio_release_groups(scope,scope_key,match_rule,match_key,confidence,canonical_title,member_count,provider_count)
VALUES ('hash',repeat('a',40),'exact_info_hash','k1','exact','Movie',2,2);`); err != nil {
		t.Fatal(err)
	}

	tx1, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx1.Rollback(context.Background()) }()
	if _, err := tx1.Exec(ctx, `UPDATE aiosources.torrents SET collection_verified_at=now() WHERE provider_id='p1' AND source_id='1'`); err != nil {
		t.Fatal(err)
	}

	tx2, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx2.Rollback(context.Background()) }()
	if _, err := tx2.Exec(ctx, `SET LOCAL lock_timeout='500ms'`); err != nil {
		t.Fatal(err)
	}
	var locked int
	if err := tx2.QueryRow(ctx, `SELECT 1 FROM aiosources.torrents WHERE provider_id='p1' AND source_id='1' FOR KEY SHARE`).Scan(&locked); err != nil {
		t.Fatalf("FOR KEY SHARE blocked by non-key UPDATE on torrents: %v", err)
	}
	if _, err := tx2.Exec(ctx, `INSERT INTO aiosources.aio_release_group_members(group_id,provider_id,source_id,fingerprint,match_rule)
VALUES (1,'p1','1',md5('{"title": "Movie A"}'),'exact_info_hash') ON CONFLICT(provider_id,source_id) DO NOTHING`); err != nil {
		t.Fatalf("FK insert into aio_release_group_members blocked by non-key UPDATE on torrents: %v", err)
	}
	if err := tx2.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := tx1.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func testCorrespondenceBuilder(scope, scopeKey string, workID *int64, records []model.AIORecord, _ map[string]map[string]bool) []model.ComputedReleaseGroup {
	if len(records) < 2 {
		return nil
	}
	providers := map[string]bool{}
	members := make([]model.ComputedReleaseMember, 0, len(records))
	for _, r := range records {
		providers[r.Provider] = true
		members = append(members, model.ComputedReleaseMember{
			ProviderID:           r.Provider,
			SourceID:             r.SourceID,
			Fingerprint:          r.Fingerprint,
			MatchRule:            model.CorrespondenceRuleInfoHash,
			OwnAudio:             []string{},
			OwnSubtitles:         []string{},
			ContributedAudio:     []string{},
			ContributedSubtitles: []string{},
		})
	}
	if len(providers) < 2 {
		return nil
	}
	return []model.ComputedReleaseGroup{{
		Scope:               scope,
		ScopeKey:            scopeKey,
		WorkID:              workID,
		MatchRule:           model.CorrespondenceRuleInfoHash,
		MatchKey:            "hash:" + scope + ":" + scopeKey,
		Confidence:          "exact",
		CanonicalTitle:      records[0].Title,
		MemberCount:         len(members),
		ProviderCount:       len(providers),
		PropagatedAudio:     []string{},
		PropagatedSubtitles: []string{},
		Members:             members,
	}}
}

func TestConcurrentFinishSavePageAndCorrespondences(t *testing.T) {
	ctx, db := sharingDatabase(t)
	hashes := []string{
		"1111111111111111111111111111111111111111",
		"2222222222222222222222222222222222222222",
		"3333333333333333333333333333333333333333",
		"4444444444444444444444444444444444444444",
	}
	var workID int64
	if err := db.pool.QueryRow(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,display_title,years)
VALUES ('movie','9001','Shared Film',ARRAY[2026]) RETURNING id`).Scan(&workID); err != nil {
		t.Fatal(err)
	}
	for _, provider := range []string{"p1", "p2"} {
		for i, h := range hashes {
			sid := fmt.Sprintf("item-%d", i)
			fields := fmt.Sprintf(`{"title":"Shared Film %d","info_hash":%q}`, i, h)
			if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES ($1,$2,$3::jsonb)`, provider, sid, fields); err != nil {
				t.Fatal(err)
			}
			if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
SELECT provider_id,source_id,fields_fingerprint,$3,1,'matched','exact' FROM aiosources.torrents WHERE provider_id=$1 AND source_id=$2`, provider, sid, workID); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.collection_state(provider_id,initialized_at) VALUES ($1,now()-interval '1 day')`, provider); err != nil {
			t.Fatal(err)
		}
	}
	// Seed initial hash-scoped groups that work-scoped recomputation will displace.
	for _, h := range hashes {
		var gid int64
		if err := db.pool.QueryRow(ctx, `INSERT INTO aiosources.aio_release_groups(scope,scope_key,match_rule,match_key,confidence,canonical_title,member_count,provider_count)
VALUES ('hash',$1,'exact_info_hash','hash:hash:'||$1,'exact','Shared Film',2,2) RETURNING id`, h).Scan(&gid); err != nil {
			t.Fatal(err)
		}
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_release_group_members(group_id,provider_id,source_id,fingerprint,match_rule)
SELECT $1,provider_id,source_id,fields_fingerprint,'exact_info_hash'
FROM aiosources.torrents WHERE search_info_hash=$2`, gid, h); err != nil {
			t.Fatal(err)
		}
	}

	makeProvider := func(id string) model.Provider {
		return model.Provider{
			Version: 1, ID: id, Name: id, Adapter: "http_json", URL: "https://source.example/" + id, Enabled: true,
			Auth: model.Auth{Type: "none"}, HTTP: model.HTTPConfig{Method: "GET", ItemsPath: "/items"},
			Mapping: model.Mapping{ID: "/id", Fields: map[string]string{"title": "/title", "info_hash": "/info_hash", "resolution": "/resolution"}},
			Output:  model.Output{Fields: []string{"title", "info_hash", "resolution"}},
		}
	}

	if err := db.Runs.InitializeCollectionSettings(ctx, 4); err != nil {
		t.Fatal(err)
	}
	p1 := makeProvider("p1")
	p2 := makeProvider("p2")
	const p1Target = 8
	const p2Target = 6
	var p1Queued, p2Queued, p1Done, p2Done atomic.Int32
	if _, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: p1.ID, Config: p1, Mode: model.ModeIncremental}); err != nil {
		t.Fatal(err)
	}
	p1Queued.Store(1)
	if _, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: p2.ID, Config: p2, Mode: model.ModeFull}); err != nil {
		t.Fatal(err)
	}
	p2Queued.Store(1)

	var wg sync.WaitGroup
	errs := make(chan error, 64)

	// Correspondence batch worker repeatedly re-queues and recomputes work + hash scopes.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 12 {
			if err := db.QueueAllReleaseCorrespondences(ctx); err != nil {
				errs <- fmt.Errorf("queue correspondences %d: %w", i, err)
				return
			}
			scopes, err := db.ClaimCorrespondenceScopes(ctx, 50)
			if err != nil {
				errs <- fmt.Errorf("claim correspondences %d: %w", i, err)
				return
			}
			if _, _, _, err := db.ProcessCorrespondenceBatch(ctx, scopes, testCorrespondenceBuilder); err != nil {
				errs <- fmt.Errorf("process correspondences %d: %w", i, err)
				return
			}
		}
	}()

	// Two workers claim whichever provider run is available without cancelling
	// each other's runs, guaranteeing every p1 incremental and p2 full run executes.
	for workerIdx := range 2 {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for p1Done.Load() < p1Target || p2Done.Load() < p2Target {
				run, err := db.ClaimNext(ctx)
				if err != nil {
					errs <- fmt.Errorf("worker %d claim: %w", w, err)
					return
				}
				if run == nil {
					time.Sleep(5 * time.Millisecond)
					continue
				}
				var page model.Page
				var next func() error
				if run.ProviderID == p1.ID {
					iter := int(p1Done.Load())
					// Even iterations only change a detail, which keeps the matches and
					// updates the members of the groups that are being recomputed.
					items := make([]model.Record, 0, len(hashes))
					for idx := len(hashes) - 1; idx >= 0; idx-- {
						items = append(items, model.Record{
							SourceID: fmt.Sprintf("item-%d", idx),
							Fields: map[string]any{
								"title":      fmt.Sprintf("Shared Film %d v%d", idx, iter/2),
								"info_hash":  hashes[idx],
								"resolution": fmt.Sprintf("%d-%d", iter, w),
							},
						})
					}
					page = model.Page{Items: items, ContentType: "application/json", Next: json.RawMessage(`{"p":1}`), Done: true}
					next = func() error {
						done := p1Done.Add(1)
						if p1Queued.Load() < p1Target {
							if _, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: p1.ID, Config: p1, Mode: model.ModeIncremental}); err != nil {
								return fmt.Errorf("create inc %d: %w", done, err)
							}
							p1Queued.Add(1)
						}
						return nil
					}
				} else {
					iter := int(p2Done.Load())
					// Alternate dropping item-3 to exercise publishStaged DELETE + trigger against correspondences.
					limit := len(hashes)
					if iter%2 == 1 {
						limit = len(hashes) - 1
					}
					items := make([]model.Record, 0, limit)
					for idx := limit - 1; idx >= 0; idx-- {
						items = append(items, model.Record{
							SourceID: fmt.Sprintf("item-%d", idx),
							Fields: map[string]any{
								"title":     fmt.Sprintf("Shared Film %d full-%d-%d", idx, iter, w),
								"info_hash": hashes[idx],
							},
						})
					}
					page = model.Page{Items: items, ContentType: "application/json", Next: json.RawMessage(`{"p":1}`), Done: true}
					next = func() error {
						done := p2Done.Add(1)
						if p2Queued.Load() < p2Target {
							if _, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: p2.ID, Config: p2, Mode: model.ModeFull}); err != nil {
								return fmt.Errorf("create full %d: %w", done, err)
							}
							p2Queued.Add(1)
						}
						return nil
					}
				}
				if _, err := db.SavePage(ctx, *run, page, fmt.Sprintf("%s-%s", run.ProviderID, run.ID)); err != nil {
					_, _ = db.FinishRun(ctx, run.ID, model.StatusFailed, "save failed", "")
					errs <- fmt.Errorf("save %s %s: %w", run.ProviderID, run.ID, err)
					return
				}
				if _, err := db.FinishRun(ctx, run.ID, model.StatusSucceeded, "", ""); err != nil {
					errs <- fmt.Errorf("finish %s %s: %w", run.ProviderID, run.ID, err)
					return
				}
				if err := next(); err != nil {
					errs <- err
					return
				}
			}
		}(workerIdx)
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if p1Done.Load() != p1Target || p2Done.Load() != p2Target {
		t.Fatalf("expected all concurrent runs to succeed: p1=%d/%d p2=%d/%d", p1Done.Load(), p1Target, p2Done.Load(), p2Target)
	}
}

func TestConcurrentMatchAIOBatchOverlappingScopes(t *testing.T) {
	ctx, db := sharingDatabase(t)
	var workID int64
	if err := db.pool.QueryRow(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,display_title,years)
VALUES ('movie','9002','Overlapping Film',ARRAY[2026]) RETURNING id`).Scan(&workID); err != nil {
		t.Fatal(err)
	}
	hashes := []string{
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	}
	for _, provider := range []string{"pa", "pb"} {
		for i, h := range hashes {
			sid := fmt.Sprintf("m-%d", i)
			fields := fmt.Sprintf(`{"title":"Overlapping Film %d","info_hash":%q}`, i, h)
			if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES ($1,$2,$3::jsonb)`, provider, sid, fields); err != nil {
				t.Fatal(err)
			}
		}
	}
	work := model.AIOWork{ID: workID, Type: "movie", TMDB: "9002", Revision: 1, DisplayTitle: "Overlapping Film"}
	decide := func(r model.AIORecord, _ model.CandidateSearch) (model.AIOMatchResult, error) {
		w := work
		if r.SourceID == "m-1" {
			return model.AIOMatchResult{Record: r, Status: "unmatched", Reason: "none"}, nil
		}
		return model.AIOMatchResult{Record: r, Status: "matched", Reason: "exact", Work: &w}, nil
	}

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for iter := range 10 {
		for _, provider := range []string{"pa", "pb"} {
			wg.Add(1)
			go func(p string, n int) {
				defer wg.Done()
				if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_match_queue(provider_id,source_id)
SELECT provider_id,source_id FROM aiosources.torrents WHERE provider_id=$1 ORDER BY provider_id,source_id
ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`, p); err != nil {
					errs <- fmt.Errorf("requeue %s %d: %w", p, n, err)
					return
				}
				picks, err := db.AIOMatchBatch(ctx, 10)
				if err != nil {
					errs <- fmt.Errorf("pick %s %d: %w", p, n, err)
					return
				}
				filtered := picks[:0]
				for _, pick := range picks {
					if pick.Provider == p {
						filtered = append(filtered, pick)
					}
				}
				if len(filtered) == 0 {
					return
				}
				if _, err := db.MatchAIOBatch(ctx, filtered, decide); err != nil {
					errs <- fmt.Errorf("match %s %d: %w", p, n, err)
				}
			}(provider, iter)
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestConcurrentAvailabilityAndTrackerSeederBatches(t *testing.T) {
	ctx, db := sharingDatabase(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	hA := "1111111111111111111111111111111111111111"
	hB := "2222222222222222222222222222222222222222"
	hC := "3333333333333333333333333333333333333333"
	gen, err := db.Availability.AIOCacheGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}

	availFwd := []model.AIOAvailability{
		{Hash: hA, Cached: true, CheckedAt: now, Shareable: true, Generation: gen},
		{Hash: hB, Cached: false, CheckedAt: now, Shareable: true, Generation: gen},
		{Hash: hC, Cached: true, CheckedAt: now, Shareable: true, Generation: gen},
	}
	availRev := []model.AIOAvailability{
		{Hash: hC, Cached: true, CheckedAt: now, Shareable: true, Generation: gen},
		{Hash: hB, Cached: false, CheckedAt: now, Shareable: true, Generation: gen},
		{Hash: hA, Cached: true, CheckedAt: now, Shareable: true, Generation: gen},
	}
	origAvailRev := slices.Clone(availRev)

	s1, s2 := 10, 25
	seederScope := "source:example:" + strings.Repeat("a", 64)
	seederFwd := []model.TrackerSeeder{
		{Scope: seederScope, Hash: hA, Seeders: &s1, CheckedAt: now, Generation: gen},
		{Scope: seederScope, Hash: hB, Seeders: &s2, CheckedAt: now, Generation: gen},
	}
	seederRev := []model.TrackerSeeder{
		{Scope: seederScope, Hash: hB, Seeders: &s2, CheckedAt: now, Generation: gen},
		{Scope: seederScope, Hash: hA, Seeders: &s1, CheckedAt: now, Generation: gen},
	}
	origSeederRev := slices.Clone(seederRev)

	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := range 8 {
		wg.Add(4)
		go func(iter int) {
			defer wg.Done()
			batch := availFwd
			if iter%2 == 1 {
				batch = availRev
			}
			if err := db.Availability.SaveAIOAvailabilityBatch(ctx, "realdebrid", "acct", batch); err != nil {
				errs <- fmt.Errorf("availability %d: %w", iter, err)
			}
		}(i)
		go func(iter int) {
			defer wg.Done()
			batch := availFwd
			if iter%2 == 1 {
				batch = availRev
			}
			if err := db.Availability.SaveSharedAvailabilityBatch(ctx, "torbox", batch); err != nil {
				errs <- fmt.Errorf("shared availability %d: %w", iter, err)
			}
		}(i)
		go func(iter int) {
			defer wg.Done()
			item := availFwd[iter%len(availFwd)]
			if err := db.Availability.SaveAIOAvailability(ctx, "torbox", "acct", item); err != nil {
				errs <- fmt.Errorf("single availability %d: %w", iter, err)
			}
		}(i)
		go func(iter int) {
			defer wg.Done()
			batch := seederFwd
			if iter%2 == 1 {
				batch = seederRev
			}
			if err := db.Availability.SaveTrackerSeedersBatch(ctx, batch); err != nil {
				errs <- fmt.Errorf("seeders %d: %w", iter, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	for i := range availRev {
		if availRev[i].Hash != origAvailRev[i].Hash {
			t.Fatalf("SaveAIOAvailabilityBatch mutated caller slice: got %v, want %v", availRev, origAvailRev)
		}
	}
	for i := range seederRev {
		if seederRev[i].Hash != origSeederRev[i].Hash {
			t.Fatalf("SaveTrackerSeedersBatch mutated caller slice: got %v, want %v", seederRev, origSeederRev)
		}
	}
}

func TestConcurrentSignInAttemptsReplayADeadlock(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	// The returning client owns an expired row. The other sign-in, which already
	// holds the global row, then waits for it during its cleanup.
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.security_attempts(bucket,window_start,attempts) VALUES('client-returning',now()-interval '1 hour',1);
CREATE FUNCTION aiosources.test_hold_attempt() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 IF NEW.bucket IN ('client-returning','administrator') THEN PERFORM pg_sleep(0.3); END IF; RETURN NEW; END $$;
CREATE TRIGGER test_hold_attempt AFTER INSERT OR UPDATE ON aiosources.security_attempts FOR EACH ROW EXECUTE FUNCTION aiosources.test_hold_attempt()`); err != nil {
		t.Fatal(err)
	}
	var attempts sync.WaitGroup
	for _, client := range []string{"new", "returning"} {
		attempts.Go(func() {
			if allowed, err := db.AllowSecurityAttempt(ctx, client); err != nil || !allowed {
				t.Error("concurrent sign-in refused", client, allowed, err)
			}
		})
	}
	attempts.Wait()
	var counted int
	if err := db.pool.QueryRow(ctx, `SELECT attempts FROM aiosources.security_attempts WHERE bucket='administrator'`).Scan(&counted); err != nil || counted != 2 {
		t.Fatal("a replayed attempt was not counted once", counted, err)
	}
}

// stageAlbum prepares a music import of one album, ready to be projected.
func stageAlbum(t *testing.T, ctx context.Context, db *Store, title string) (int64, music.ImportSelection) {
	t.Helper()
	config, err := db.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	selection := music.SelectionFromConfig(config)
	checkpoint, err := db.Metadata.Music.BeginMusicDump(ctx, "", selection, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Music.SaveMusicDumpBatch(ctx, checkpoint.Generation, music.DumpTableBatch{
		Lookups:       []music.LookupRow{{Kind: "release_group_primary_type", ID: 1, Name: "Album"}, {Kind: "release_status", ID: 1, Name: "Official"}},
		Artists:       []music.ArtistRow{{ID: 10, GID: "aaaaaaaa-2222-3333-4444-555555555555", Name: "Synthetic Duo"}},
		ArtistCredits: []music.ArtistCreditRow{{ID: 20, Name: "Synthetic Duo"}},
		CreditNames:   []music.ArtistCreditNameRow{{ArtistCredit: 20, ArtistID: 10, Name: "Synthetic Duo"}},
		ReleaseGroups: []music.ReleaseGroupRow{{ID: 30, GID: "11111111-2222-3333-4444-555555555555", Name: title, ArtistCredit: 20, PrimaryType: 1}},
		Releases:      []music.ReleaseRow{{ID: 40, GID: "bbbbbbbb-2222-3333-4444-555555555555", ReleaseGroupID: 30, Name: title, ArtistCredit: 20, Status: 1}},
	}); err != nil {
		t.Fatal(err)
	}
	return checkpoint.Generation, selection
}

// stageSoftware prepares a software import of one entry, ready to be projected.
func stageSoftware(t *testing.T, ctx context.Context, db *Store, title string) (int64, software.ImportSelection) {
	t.Helper()
	config, err := db.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	selection := software.SelectionFromConfig(config)
	generation, _, err := db.Metadata.Software.BeginSoftwareSync(ctx, selection, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Software.StageMergedSoftwareCatalog(ctx, generation, []software.MergedSoftware{
		{SoftwareKey: "winget:example.app", Name: title, Normalized: model.NormalizeTitle(title), Part: "a"},
	}, software.MergeStats{}); err != nil {
		t.Fatal(err)
	}
	return generation, selection
}

func TestCatalogUpdatesReplayADeadlock(t *testing.T) {
	ctx, db := sharingDatabase(t)
	const title = "Amber Orchard"
	publishSharingRow(t, ctx, db, "source", "1", `{"title":"Amber Orchard"}`, nil)
	// A source import queues the same torrents in another order. The sequence
	// keeps its value when the cancelled attempt is rolled back.
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,normalized,status,reason) VALUES('source','1','fixture','amber orchard','unmatched','fixture');
CREATE SEQUENCE aiosources.test_deadlock_seq;
CREATE FUNCTION aiosources.test_deadlock_once() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 IF nextval('aiosources.test_deadlock_seq')=1 THEN RAISE EXCEPTION 'simulated deadlock' USING ERRCODE='40P01'; END IF; RETURN NEW; END $$;
CREATE TRIGGER test_deadlock_once BEFORE INSERT ON aiosources.aio_match_queue FOR EACH ROW EXECUTE FUNCTION aiosources.test_deadlock_once()`); err != nil {
		t.Fatal(err)
	}
	games, _, err := db.Metadata.Games.BeginGameUpdate(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	album, albums := stageAlbum(t, ctx, db, title)
	app, _ := stageSoftware(t, ctx, db, title)
	for _, update := range []struct {
		name string
		run  func() error
	}{
		{"film", func() error {
			return db.Metadata.Videos.SaveAIOWork(ctx, model.AIOWork{Type: "movie", TMDB: "101", Titles: []string{title}}, []string{"amber orchard"})
		}},
		{"removed film", func() error { return db.Metadata.Videos.DeleteAIOWork(ctx, "movie", "101") }},
		{"book", func() error {
			return db.Metadata.Books.ApplyBookChange(ctx, BookChangeJob{ID: "OL1W", Revision: 1, ChangedAt: time.Now()},
				books.Record{Revision: 1, Work: &model.AIOWork{Type: "book", OpenLibrary: "OL1W", DisplayTitle: title, Years: []int{}}})
		}},
		{"game", func() error {
			return db.Metadata.Games.PublishGames(ctx, games, []model.AIOWork{{Type: "game", IGDB: "1", DisplayTitle: title, Titles: []string{title}}}, 1)
		}},
		{"album", func() error {
			_, _, _, err := db.Metadata.Music.ProjectMusicCatalog(ctx, album, albums, nil)
			return err
		}},
		{"software", func() error { return db.Metadata.Software.ProjectSoftwareCatalog(ctx, app, nil) }},
	} {
		if _, err := db.pool.Exec(ctx, `ALTER SEQUENCE aiosources.test_deadlock_seq RESTART`); err != nil {
			t.Fatal(err)
		}
		if err := update.run(); err != nil {
			t.Errorf("%s: %v", update.name, err)
		}
		var queued int
		if err := db.pool.QueryRow(ctx, `SELECT last_value FROM aiosources.test_deadlock_seq`).Scan(&queued); err != nil || queued < 2 {
			t.Errorf("%s did not queue its torrent again after the deadlock: %d %v", update.name, queued, err)
		}
	}
}

func TestSourceRemovalAndIdentificationWaitForEachOther(t *testing.T) {
	ctx, db := sharingDatabase(t)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	publishSharingRow(t, ctx, db, "kept", "1", `{"title":"Example Film"}`, nil)
	publishSharingRow(t, ctx, db, "removed", "1", `{"title":"Example Film"}`, nil)
	rows, err := db.AIOMatchBatch(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	found, generation, err := db.searchAIOMatches(ctx, rows[:1], func(r model.AIORecord, _ model.CandidateSearch) (model.AIOMatchResult, error) {
		return model.AIOMatchResult{Record: r, Status: "unmatched", Reason: "fixture"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// A catalog update makes both wait, one after the other, and then meet.
	update, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(update)
	if _, err = update.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	waiting := func(count int) {
		t.Helper()
		waitForStorageLock(t, ctx, db, `SELECT count(*)=$1 FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock'`, count)
	}
	identified, removed := make(chan error, 1), make(chan error, 1)
	go func() {
		// Without the attempts of MatchAIOBatch, which would hide a mutual blocking.
		identified <- postgres.WithTx(ctx, db.pool, "identification", func(tx pgx.Tx) error {
			_, err := saveAIOMatches(ctx, tx, found, generation)
			return err
		})
	}()
	waiting(1)
	go func() { removed <- db.DeleteSourceData(ctx, "removed", nil) }()
	waiting(2)
	postgres.Rollback(update)
	if err = <-identified; err != nil {
		t.Error("identification failed:", err)
	}
	if err = <-removed; err != nil {
		t.Error("source removal failed:", err)
	}
	var sources []string
	if err = db.pool.QueryRow(ctx, `SELECT ARRAY(SELECT provider_id FROM aiosources.torrents)`).Scan(&sources); err != nil || !slices.Equal(sources, []string{"kept"}) {
		t.Errorf("remaining sources: %q %v", sources, err)
	}
}
