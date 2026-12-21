package runs

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// Called under the provider queue lock, before inserting a new run. Existing
// continuations keep their mode, cursor, budget and immutable provider snapshot.
func initialCollectionMode(ctx context.Context, tx pgx.Tx, provider model.Provider, requested model.RunMode) (model.RunMode, bool, error) {
	if requested != model.ModeIncremental {
		return requested, false, nil
	}
	var initialized bool
	query := `SELECT EXISTS(SELECT 1 FROM aiosources.collection_state WHERE provider_id=$1)`
	args := []any{provider.ID}
	if IsRemoteCatalog(provider) {
		// Remote deltas require a checkpoint for this exact publisher endpoint.
		query = `SELECT EXISTS(SELECT 1 FROM aiosources.remote_checkpoints
WHERE provider_id=$1 AND endpoint=$2 AND checkpoint<>'')`
		args = append(args, provider.URL)
	}
	if err := tx.QueryRow(ctx, query, args...).Scan(&initialized); err != nil {
		return "", false, postgres.Wrap("read initial collection state", err)
	}
	if initialized {
		return requested, false, nil
	}
	return model.ModeFull, true, nil
}

func initialFullEvent(ctx context.Context, tx pgx.Tx, run model.Run) error {
	if !run.InitialFull {
		return nil
	}
	return postgres.Wrap("record initial collection", LifecycleEvent(ctx, tx, run.ID, "initial_full",
		"Incremental request starts with Full because this source has no successful collection baseline"))
}

// Successful discovery stays initialized after its debug history expires. The
// earliest trustworthy acceptance of each live identity remains a safe boundary.
func RetainCollectionBaseline(ctx context.Context, tx pgx.Tx, run model.Run) error {
	if !IsRemoteCatalog(run.Config) {
		if run.Mode == model.ModeFull {
			if _, err := tx.Exec(ctx, `INSERT INTO aiosources.collection_state(provider_id,initialized_at,last_full_succeeded_at)
VALUES($1,$2,$2) ON CONFLICT (provider_id) DO UPDATE SET
last_full_succeeded_at=GREATEST(COALESCE(aiosources.collection_state.last_full_succeeded_at,EXCLUDED.last_full_succeeded_at),EXCLUDED.last_full_succeeded_at)`, run.ProviderID, run.FinishedAt); err != nil {
				return postgres.Wrap("retain collection initialization", err)
			}
		} else {
			if _, err := tx.Exec(ctx, `INSERT INTO aiosources.collection_state(provider_id,initialized_at)
VALUES($1,$2) ON CONFLICT DO NOTHING`, run.ProviderID, run.FinishedAt); err != nil {
				return postgres.Wrap("retain collection initialization", err)
			}
		}
	}
	_, err := tx.Exec(ctx, `WITH target AS MATERIALIZED (
 SELECT t.ctid, r.finished_at
 FROM aiosources.runs r
 JOIN aiosources.run_record_identities accepted ON accepted.run_id=r.id
 JOIN aiosources.torrents t ON t.provider_id=r.provider_id AND t.source_id=accepted.source_id
 WHERE r.id=$1 AND (r.mode='full' OR NOT r.rejected_primary)
 AND t.first_seen_at<=r.finished_at
 AND (t.collection_verified_at IS NULL OR t.collection_verified_at<t.first_seen_at)
 ORDER BY t.provider_id, t.source_id
 FOR NO KEY UPDATE OF t
)
UPDATE aiosources.torrents t SET collection_verified_at=target.finished_at
FROM target
WHERE t.ctid=target.ctid`, run.ID)
	return postgres.Wrap("retain accepted collection baseline", err)
}
