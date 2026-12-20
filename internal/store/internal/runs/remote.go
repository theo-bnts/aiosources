package runs

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func IsRemoteCatalog(p model.Provider) bool {
	return p.IsRemoteCatalog()
}

// RemoteCheckpoint is endpoint-bound: changing a source URL must begin a new
// snapshot, not apply another publisher's delta to the existing namespace.
func (s *Queue) RemoteCheckpoint(ctx context.Context, providerID, endpoint string) (string, error) {
	var checkpoint string
	err := s.pool.QueryRow(ctx, "SELECT checkpoint FROM aiosources.remote_checkpoints WHERE provider_id=$1 AND endpoint=$2", providerID, endpoint).Scan(&checkpoint)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return checkpoint, postgres.Wrap("read remote catalogue checkpoint", err)
}

// Initial state is captured once, under the provider lease and the run row lock.
// It survives an interrupted first request as well as every subsequent resume.
func InitializeRemoteCursor(ctx context.Context, tx pgx.Tx, run model.Run) error {
	if !IsRemoteCatalog(run.Config) || len(run.Cursor) != 0 {
		return nil
	}
	state := model.CatalogCursor{Version: 1}
	if err := tx.QueryRow(ctx, `SELECT cache_generation FROM aiosources.aio_cache_state WHERE singleton`).Scan(&state.CacheGeneration); err != nil {
		return postgres.Wrap("read catalogue cache generation", err)
	}
	err := tx.QueryRow(ctx, "SELECT endpoint,checkpoint FROM aiosources.remote_checkpoints WHERE provider_id=$1", run.ProviderID).Scan(&state.BaseEndpoint, &state.BaseCheckpoint)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return postgres.Wrap("read catalogue publication baseline", err)
	}
	if run.Mode == model.ModeIncremental && state.BaseEndpoint == run.Config.URL {
		state.Checkpoint = state.BaseCheckpoint
	}
	cursor, err := json.Marshal(state)
	if err != nil {
		return errors.New("cannot encode initial catalogue checkpoint")
	}
	_, err = tx.Exec(ctx, "UPDATE aiosources.runs SET cursor=$2 WHERE id=$1", run.ID, cursor)
	return postgres.Wrap("initialize catalogue continuation", err)
}

func RemoteBaselineMatches(ctx context.Context, tx pgx.Tx, run model.Run) (bool, error) {
	var state model.CatalogCursor
	if json.Unmarshal(run.Cursor, &state) != nil || state.Version != 1 {
		return false, model.ErrConflict
	}
	var endpoint, checkpoint string
	err := tx.QueryRow(ctx, "SELECT endpoint,checkpoint FROM aiosources.remote_checkpoints WHERE provider_id=$1 FOR UPDATE", run.ProviderID).Scan(&endpoint, &checkpoint)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, postgres.Wrap("check catalogue publication baseline", err)
	}
	return endpoint == state.BaseEndpoint && checkpoint == state.BaseCheckpoint, nil
}

type RemoteState struct {
	Entities     model.CatalogEntities
	Endpoint     string
	Checkpoint   string
	LastSyncedAt time.Time
}

// RemoteStates reads durable remote state in one query for a definitions batch.
func (s *Queue) RemoteStates(ctx context.Context, providerIDs []string) (map[string]RemoteState, error) {
	result := make(map[string]RemoteState, len(providerIDs))
	if len(providerIDs) == 0 {
		return result, nil
	}
	rows, err := s.pool.Query(ctx, "SELECT provider_id,endpoint,checkpoint,last_synced_at,catalog_entities FROM aiosources.remote_checkpoints WHERE provider_id=ANY($1::text[])", providerIDs)
	if err != nil {
		return nil, postgres.Wrap("list remote catalogue checkpoints", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var state RemoteState
		var data []byte
		if err := rows.Scan(&id, &state.Endpoint, &state.Checkpoint, &state.LastSyncedAt, &data); err != nil {
			return nil, postgres.Wrap("read remote catalogue state", err)
		}
		if err := json.Unmarshal(data, &state.Entities); err != nil {
			return nil, postgres.Wrap("read remote catalogue state", err)
		}
		result[id] = state
	}
	return result, postgres.Wrap("list remote catalogue checkpoints", rows.Err())
}
