package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/runs"
	"github.com/theo-bnts/aiosources/internal/store/internal/sharing"
)

func publishStaged(ctx context.Context, tx pgx.Tx, run model.Run, finishedAt time.Time) error {
	mode := run.Mode
	var state model.CatalogCursor
	remote := runs.IsRemoteCatalog(run.Config)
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
	if mode == model.ModeFull && !remote && model.TotalIncreased(run.Cursor) {
		// A record can move between two pages while others are added.
		if err := runs.LifecycleEvent(ctx, tx, run.ID, "removals_skipped", "The source gained records during this Full, so records missing from its listing were kept. Start another Full to remove them"); err != nil {
			return postgres.Wrap("record kept catalogue records", err)
		}
	} else if mode == model.ModeFull {
		// A rejected record is still listed by its source: keep its last version.
		// Keep too what an Update added while this Full was on hold: a listing read
		// before cannot tell whether it is still at the source.
		if _, err := tx.Exec(ctx, `WITH doomed AS MATERIALIZED (
 SELECT live.ctid FROM aiosources.torrents AS live
 WHERE live.provider_id=$1 AND live.first_seen_at<$4 AND NOT EXISTS
  (SELECT 1 FROM aiosources.staged_torrents AS staged WHERE staged.run_id=$2 AND staged.source_id=live.source_id AND NOT (staged.deleted AND $3))
 ORDER BY live.provider_id, live.source_id
 FOR UPDATE OF live
)
DELETE FROM aiosources.torrents AS live USING doomed WHERE live.ctid=doomed.ctid`, run.ProviderID, run.ID, remote, run.CreatedAt); err != nil {
			return postgres.Wrap("remove missing catalogue records", err)
		}
	} else {
		if _, err := tx.Exec(ctx, `WITH doomed AS MATERIALIZED (
 SELECT live.ctid FROM aiosources.torrents AS live
 JOIN aiosources.staged_torrents AS staged ON staged.run_id=$1 AND staged.deleted AND live.provider_id=$2 AND live.source_id=staged.source_id
 ORDER BY live.provider_id, live.source_id
 FOR UPDATE OF live
)
DELETE FROM aiosources.torrents AS live USING doomed WHERE live.ctid=doomed.ctid`, run.ID, run.ProviderID); err != nil {
			return postgres.Wrap("publish catalogue deletions", err)
		}
	}
	if remote {
		if err := publishCatalogEntities(ctx, tx, run, state); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO aiosources.remote_checkpoints(provider_id,endpoint,checkpoint,catalog_entities)
VALUES($1,$2,$3,$4) ON CONFLICT(provider_id) DO UPDATE SET endpoint=EXCLUDED.endpoint,checkpoint=EXCLUDED.checkpoint,last_synced_at=NOW(),catalog_entities=EXCLUDED.catalog_entities`, run.ProviderID, run.Config.URL, state.Checkpoint, sharing.EntitiesJSON(state.Entities)); err != nil {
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
