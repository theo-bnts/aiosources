package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"strconv"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/sharing"
)

// deltaReferenceSQL resolves a whole delta at once, which is simple to check
// but far too slow to run for every page.
const deltaReferenceSQL = `
WITH touched AS (
    SELECT DISTINCT origin FROM aiosources.catalog_journal
    WHERE sequence>$1 AND ($2 OR provider_id=ANY($3::text[]))
), states AS (
    SELECT provider_id,source_id,origin,fields,deleted,sequence FROM aiosources.catalog_journal
    UNION ALL
    SELECT provider_id,source_id,origin,fields,deleted,sequence FROM aiosources.catalog_baselines
), copies AS (
    SELECT DISTINCT ON (provider_id,source_id,origin) * FROM states
    WHERE ($2 OR provider_id=ANY($3::text[])) AND origin IN (SELECT origin FROM touched)
    ORDER BY provider_id,source_id,origin,sequence DESC
)
SELECT DISTINCT ON (origin) origin->>'source_id',deleted,CASE WHEN deleted THEN '' ELSE COALESCE(fields->>'title','') END
FROM copies ORDER BY origin,deleted,sequence DESC`

func deltaReference(t *testing.T, ctx context.Context, db *Store, low int64, sources []string) map[string]string {
	t.Helper()
	rows, err := db.pool.Query(ctx, deltaReferenceSQL, low, len(sources) == 0, sources)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var id, title string
		var deleted bool
		if err := rows.Scan(&id, &deleted, &title); err != nil {
			t.Fatal(err)
		}
		result[id] = fmt.Sprint(deleted, title)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

func catalogSigner(t *testing.T, ctx context.Context, db *Store) func(sharing.Token) string {
	t.Helper()
	var instanceID string
	var signingKey []byte
	if err := db.pool.QueryRow(ctx, `SELECT instance_id,signing_key FROM aiosources.catalog_identity WHERE singleton`).Scan(&instanceID, &signingKey); err != nil {
		t.Fatal(err)
	}
	return func(token sharing.Token) string {
		token.InstanceID = instanceID
		signed, err := sharing.SignToken(signingKey, token)
		if err != nil {
			t.Fatal(err)
		}
		return signed
	}
}

func TestCatalogDeltaPagesMatchTheWholeDelta(t *testing.T) {
	ctx, db := sharingDatabase(t)
	rng := rand.New(rand.NewPCG(7, 11))
	providers := []string{"a", "b", "c"}
	mutate := func(count int) {
		t.Helper()
		for i := range count {
			provider, source := providers[rng.IntN(3)], strconv.Itoa(rng.IntN(25))
			if rng.IntN(4) == 0 {
				if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.torrents WHERE provider_id=$1 AND source_id=$2`, provider, source); err != nil {
					t.Fatal(err)
				}
				continue
			}
			publishSharingRow(t, ctx, db, provider, source, fmt.Sprintf(`{"title":"Synthetic %d %d"}`, count, i), &model.CatalogOrigin{InstanceID: "owner", ProviderID: "original", SourceID: strconv.Itoa(rng.IntN(30))})
		}
	}
	grants := map[*model.ShareCredential][]string{}
	for _, sources := range [][]string{nil, {"a"}, {"b", "c"}} {
		grant := sharingGrant(t, ctx, db, sources...)
		grants[&grant] = sources
	}
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.shares SET requests_per_minute=3600`); err != nil {
		t.Fatal(err)
	}
	mutate(150)
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `SELECT set_config('aiosources.history_retention','on',true)`); err == nil {
		_, err = tx.Exec(ctx, `UPDATE aiosources.catalog_journal SET recorded_at=now()-interval '5 years'`)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Retention.PruneHistory(ctx); err != nil {
		t.Fatal(err)
	}
	mutate(350)
	var floor, last int64
	var baselines int
	if err := db.pool.QueryRow(ctx, `SELECT (SELECT floor FROM aiosources.catalog_retention),(SELECT max(sequence) FROM aiosources.catalog_journal),(SELECT count(*) FROM aiosources.catalog_baselines)`).Scan(&floor, &last, &baselines); err != nil || baselines == 0 {
		t.Fatalf("%d retained states: %v", baselines, err)
	}
	sign := catalogSigner(t, ctx, db)
	for grant, sources := range grants {
		for range 25 {
			low, limit := floor+rng.Int64N(last-floor), 1+rng.IntN(9)
			request := CatalogPageRequest{Limit: limit, Checkpoint: sign(sharing.Token{Version: sharing.TokenVersion, ShareID: grant.Share.ID, Revision: grant.Share.Revision, Kind: "checkpoint", High: low})}
			got := map[string]string{}
			for {
				page := sharingPage(t, ctx, db, *grant, request)
				if page.Mode != "incremental" || len(page.Items) > limit {
					t.Fatalf("%s page of %d items", page.Mode, len(page.Items))
				}
				for _, item := range page.Items {
					if _, repeated := got[item.Origin.SourceID]; repeated {
						t.Fatalf("item %s returned twice from %d", item.Origin.SourceID, low)
					}
					title, _ := item.Fields["title"].(string)
					got[item.Origin.SourceID] = fmt.Sprint(item.Deleted, title)
				}
				if page.NextCursor == "" {
					break
				}
				request = CatalogPageRequest{Cursor: page.NextCursor}
			}
			if want := deltaReference(t, ctx, db, low, sources); !maps.Equal(got, want) {
				t.Fatalf("sources %v after %d by %d: got %v, want %v", sources, low, limit, got, want)
			}
		}
	}
}

func TestUnfinishedDeltaOfThePreviousVersionRestarts(t *testing.T) {
	ctx, db := sharingDatabase(t)
	grant := sharingGrant(t, ctx, db)
	for i := range 3 {
		publishSharingRow(t, ctx, db, "allowed", strconv.Itoa(i), `{"title":"Synthetic"}`, nil)
	}
	sign := catalogSigner(t, ctx, db)
	for mode, want := range map[string]error{"incremental": ErrCatalogExpired, "full": nil} {
		cursor := sign(sharing.Token{Version: sharing.TokenVersion, ShareID: grant.Share.ID, Revision: grant.Share.Revision, Kind: "page", Mode: mode, High: 3, Limit: 10, After: 1})
		page, err := db.CatalogPage(ctx, grant.Share.ID, grant.Password, CatalogPageRequest{Cursor: cursor})
		if !errors.Is(err, want) || (want == nil && len(page.Items) != 2) {
			t.Fatalf("%s cursor: %d items, %v", mode, len(page.Items), err)
		}
	}
}

func TestCatalogDeltaPageReadsOnlyItsOwnChanges(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.catalog_journal(provider_id,source_id,origin,fields)
SELECT 'example',n::text,jsonb_build_object('source_id',n%15000),'{"title":"Synthetic"}' FROM generate_series(1,20000) n`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `ANALYZE aiosources.catalog_journal`); err != nil {
		t.Fatal(err)
	}
	var plan []byte
	if err := db.pool.QueryRow(ctx, `EXPLAIN (ANALYZE,FORMAT JSON) `+sharing.CatalogIncrementalPageSQL, 20000, true, []string{}, 6000, 101, 10).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	var roots []struct{ Plan map[string]any }
	if err := json.Unmarshal(plan, &roots); err != nil {
		t.Fatal(err)
	}
	var inspect func(map[string]any)
	inspect = func(node map[string]any) {
		if rows, _ := node["Actual Rows"].(float64); rows > 200 {
			t.Errorf("%v read %v rows for a page of 100", node["Node Type"], rows)
		}
		children, _ := node["Plans"].([]any)
		for _, child := range children {
			inspect(child.(map[string]any))
		}
	}
	inspect(roots[0].Plan)
}
