package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func remoteCatalog(p model.Provider) bool {
	return p.IsRemoteCatalog()
}

// RemoteCheckpoint is endpoint-bound: changing a source URL must begin a new
// snapshot, not apply another publisher's delta to the existing namespace.
func (s *Store) RemoteCheckpoint(ctx context.Context, providerID, endpoint string) (string, error) {
	var checkpoint string
	err := s.pool.QueryRow(ctx, "SELECT checkpoint FROM aiosources.remote_checkpoints WHERE provider_id=$1 AND endpoint=$2", providerID, endpoint).Scan(&checkpoint)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return checkpoint, postgres.Wrap("read remote catalogue checkpoint", err)
}

// Initial state is captured once, under the provider lease and the run row lock.
// It survives an interrupted first request as well as every subsequent resume.
func initializeRemoteCursor(ctx context.Context, tx pgx.Tx, run model.Run) error {
	if !remoteCatalog(run.Config) || len(run.Cursor) != 0 {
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

func remoteBaselineMatches(ctx context.Context, tx pgx.Tx, run model.Run) (bool, error) {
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
func (s *Store) RemoteStates(ctx context.Context, providerIDs []string) (map[string]RemoteState, error) {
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

func publishStaged(ctx context.Context, tx pgx.Tx, run model.Run, finishedAt time.Time) error {
	mode := run.Mode
	var state model.CatalogCursor
	remote := remoteCatalog(run.Config)
	if remote {
		if json.Unmarshal(run.Cursor, &state) != nil || state.Version != 1 || state.InstanceID == "" || !state.Done || state.Cursor != "" || state.Checkpoint == "" || (state.Mode != "full" && state.Mode != "incremental") {
			return model.ErrConflict
		}
		mode = model.RunMode(state.Mode)
	}
	if mode != model.ModeFull && !remote {
		return nil
	}
	fields := "EXCLUDED.fields"
	args := []any{run.ID}
	if !remote && run.Config.SupportsMetadata() {
		// Only mapped detail-only fields and missing derived attribute keys
		// survive a discovery-only Full. Listing values remain authoritative.
		preserved := []string{"attributes"}
		hasMediaInfoCarrier := false
		for key := range run.Config.Traversal.IDRecovery.Mapping.Fields {
			switch key {
			case "metadata", "attributes", "description", "mediainfo", "media_info", "bdinfo", "bd_info", "nfoContent", "nfo_content", "nfo":
				hasMediaInfoCarrier = true
			}
			if _, listed := run.Config.Mapping.Fields[key]; !listed && key != "attributes" {
				preserved = append(preserved, key)
			}
		}
		if hasMediaInfoCarrier {
			// Preserve opportunistic MediaInfo/BDInfo/NFO extractions across
			// discovery-only Full runs while still letting authoritative listing
			// values in EXCLUDED.fields win when present.
			for _, derived := range []string{"audiolangs", "sublangs", "duration", "bitrate", "resolution", "video_codec", "audio_codec", "audio_channels", "hdr"} {
				if !slices.Contains(preserved, derived) {
					preserved = append(preserved, derived)
				}
			}
		}
		fields = `CASE WHEN previous.origin IS NULL
AND aiosources.torrent_hash(previous.fields->'info_hash')=aiosources.torrent_hash(EXCLUDED.fields->'info_hash')
THEN COALESCE((SELECT jsonb_object_agg(key,value) FROM jsonb_each(previous.fields) WHERE key=ANY($2::text[])),'{}'::jsonb)
    || EXCLUDED.fields
    || CASE WHEN jsonb_typeof(previous.fields->'attributes')='object' AND jsonb_typeof(EXCLUDED.fields->'attributes')='object'
       THEN jsonb_build_object('attributes',(previous.fields->'attributes') || (EXCLUDED.fields->'attributes'))
       ELSE '{}'::jsonb END
ELSE EXCLUDED.fields END`
		args = append(args, preserved)
	}
	// Exact upsert keeps observation history while avoiding delete/reinsert
	// journal noise for identities whose values and provenance are unchanged.
	// Ordering by (provider_id, source_id) prevents row-lock deadlocks with
	// concurrent matchers, and setting collection_verified_at inline avoids a
	// second full-table UPDATE pass in retainCollectionBaseline on Full runs.
	verifiedSelect := "NULL::timestamptz"
	verifiedUpdate := "previous.collection_verified_at"
	if run.Mode == model.ModeFull && !finishedAt.IsZero() {
		args = append(args, finishedAt)
		finArg := fmt.Sprintf("$%d::timestamptz", len(args))
		verifiedSelect = `CASE WHEN first_seen_at<=` + finArg + ` THEN ` + finArg + ` ELSE NULL END`
		verifiedUpdate = `CASE WHEN LEAST(previous.first_seen_at,EXCLUDED.first_seen_at)<=` + finArg + ` AND (previous.collection_verified_at IS NULL OR previous.collection_verified_at<LEAST(previous.first_seen_at,EXCLUDED.first_seen_at)) THEN ` + finArg + ` ELSE previous.collection_verified_at END`
	}
	if _, err := tx.Exec(ctx, `INSERT INTO aiosources.torrents AS previous(provider_id,source_id,fields,raw_id,first_seen_at,last_seen_at,historical,origin,collection_verified_at)
SELECT provider_id,source_id,fields,raw_id,first_seen_at,last_seen_at,FALSE,origin,`+verifiedSelect+`
FROM aiosources.staged_torrents WHERE run_id=$1 AND NOT deleted
ORDER BY provider_id,source_id
ON CONFLICT(provider_id,source_id) DO UPDATE SET fields=`+fields+`,raw_id=EXCLUDED.raw_id,
first_seen_at=LEAST(previous.first_seen_at,EXCLUDED.first_seen_at),last_seen_at=EXCLUDED.last_seen_at,historical=FALSE,origin=EXCLUDED.origin,collection_verified_at=`+verifiedUpdate+`
WHERE previous.historical OR previous.origin IS DISTINCT FROM EXCLUDED.origin OR previous.raw_id IS DISTINCT FROM EXCLUDED.raw_id
OR previous.first_seen_at>EXCLUDED.first_seen_at OR previous.fields IS DISTINCT FROM (`+fields+`)
OR previous.collection_verified_at IS DISTINCT FROM (`+verifiedUpdate+`)`, args...); err != nil {
		return postgres.Wrap("publish staged catalogue", err)
	}
	if mode == model.ModeFull {
		if _, err := tx.Exec(ctx, `DELETE FROM aiosources.torrents AS live WHERE provider_id=$1 AND NOT EXISTS
(SELECT 1 FROM aiosources.staged_torrents AS staged WHERE staged.run_id=$2 AND staged.source_id=live.source_id AND NOT staged.deleted)`, run.ProviderID, run.ID); err != nil {
			return postgres.Wrap("remove missing catalogue records", err)
		}
	} else {
		if _, err := tx.Exec(ctx, `DELETE FROM aiosources.torrents AS live USING aiosources.staged_torrents AS staged
WHERE staged.run_id=$1 AND staged.deleted AND live.provider_id=$2 AND live.source_id=staged.source_id`, run.ID, run.ProviderID); err != nil {
			return postgres.Wrap("publish catalogue deletions", err)
		}
	}
	if remote {
		if err := publishCatalogEntities(ctx, tx, run, state); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO aiosources.remote_checkpoints(provider_id,endpoint,checkpoint,catalog_entities)
VALUES($1,$2,$3,$4) ON CONFLICT(provider_id) DO UPDATE SET endpoint=EXCLUDED.endpoint,checkpoint=EXCLUDED.checkpoint,last_synced_at=NOW(),catalog_entities=EXCLUDED.catalog_entities`, run.ProviderID, run.Config.URL, state.Checkpoint, catalogEntitiesJSON(state.Entities)); err != nil {
			return postgres.Wrap("publish remote catalogue checkpoint", err)
		}
	}
	if !remote {
		if _, err := tx.Exec(ctx, "DELETE FROM aiosources.remote_checkpoints WHERE provider_id=$1", run.ProviderID); err != nil {
			return postgres.Wrap("invalidate replaced catalogue checkpoint", err)
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM aiosources.staged_torrents WHERE run_id=$1", run.ID); err != nil {
		return postgres.Wrap("release published staging", err)
	}
	return nil
}
