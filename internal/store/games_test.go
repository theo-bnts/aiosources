package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func TestGameCandidatesUseIndexesWithReusablePlansAndApplyYearBeforeTheLimit(t *testing.T) {
	ctx, db := sharingDatabase(t)
	_, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,igdb_id,display_title,years)
 SELECT 'game',n::text,'Synthetic Game '||n,'{2020}' FROM generate_series(1,15000) n;
 INSERT INTO aiosources.aio_titles SELECT id,display_title,lower(display_title) FROM aiosources.aio_works;
 INSERT INTO aiosources.aio_titles SELECT id,'Shared Game','shared game' FROM aiosources.aio_works WHERE id<=150;
 UPDATE aiosources.aio_works SET years='{2024}' WHERE igdb_id='150';
 ANALYZE aiosources.aio_works,aiosources.aio_titles;`)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SET LOCAL plan_cache_mode=force_generic_plan`); err != nil {
		t.Fatal(err)
	}
	year := 2024
	candidates, overflow, err := searchAIOCandidates(ctx, tx, model.AIOCandidateFilter{Type: "game", Title: "shared game", Titles: []string{"shared game"}, Year: &year, ExactOnly: true})
	if err != nil || overflow || len(candidates) != 1 || candidates[0].IGDB != "150" {
		t.Fatal("year-compatible game was hidden by unrelated homonyms", err)
	}
	for _, native := range []string{"", "150"} {
		rows, err := tx.Query(ctx, "EXPLAIN (COSTS OFF) "+gameCandidatesQuery, native, []string{"shared game"}, &year)
		if err != nil {
			t.Fatal(err)
		}
		plan := []string{}
		for rows.Next() {
			var line string
			if err = rows.Scan(&line); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			plan = append(plan, line)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.Join(plan, "\n"), "Seq Scan on aio_works") {
			t.Fatalf("game discovery scanned the whole metadata catalog:\n%s", strings.Join(plan, "\n"))
		}
	}
}

func TestGameTypeCountsFollowCatalogCheckpoints(t *testing.T) {
	ctx, db := releasedDatabase(t, 112)
	if err := db.migrateThrough(ctx, 120); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `
INSERT INTO aiosources.aio_works(media_type,igdb_id,display_title,years,game_data) VALUES
 ('game','1','One','{}','{"kind":"Main Game"}'),
 ('game','2','Two','{}','{"kind":"DLC Addon"}'),
 ('game','3','Three','{}','{"kind":"Standalone Expansion"}'),
 ('game','4','Four','{}','{}');
UPDATE aiosources.igdb_state SET works=4 WHERE singleton`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	check := func(total, main, dlc, expansions int64) model.GameStatus {
		t.Helper()
		read, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		v, err := db.Metadata.Games.GameStatus(read)
		if err != nil || v.Works != total || v.MainGames != main || v.DLC != dlc || v.Expansions != expansions {
			t.Fatalf("incorrect game totals: %+v, %v", v, err)
		}
		return v
	}
	// The controls endpoint must never consult game rows on a refresh.
	lock, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(lock)
	if _, err = lock.Exec(ctx, "LOCK TABLE aiosources.aio_works IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	check(4, 1, 1, 1)
	if err = lock.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	state, _, err := db.Metadata.Games.BeginGameUpdate(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	batch := []model.AIOWork{
		{Type: "game", IGDB: "1", DisplayTitle: "One", Titles: []string{"One"}, Game: model.GameInformation{Kind: "Expansion"}},
		{Type: "game", IGDB: "2", DisplayTitle: "Two", Titles: []string{"Two"}, Game: model.GameInformation{Kind: "DLC Addon"}},
		{Type: "game", IGDB: "5", DisplayTitle: "Five", Titles: []string{"Five"}, Game: model.GameInformation{Kind: "Main Game"}},
	}
	if err = db.Metadata.Games.PublishGames(ctx, state, batch, 5); err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Games.PublishGames(ctx, state, batch, 5); err != model.ErrConflict {
		t.Fatal("stale batch accepted", err)
	}
	state = check(5, 1, 1, 2)
	if err = db.Metadata.Games.CompleteGameUpdate(ctx, state); err != nil {
		t.Fatal(err)
	}
	check(3, 1, 1, 1)
	if err = db.ResetGameInformation(ctx); err != nil {
		t.Fatal(err)
	}
	check(0, 0, 0, 0)
}
