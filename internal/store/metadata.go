package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/runs"
)

// The caller has completed Incremental or Full discovery under queue and row
// locks. The details of the source continue in a new run with the stored
// snapshot of this import, which replaces the run that gave way to it. An
// explicit hold keeps the details waiting for Resume.
func queueMetadataAfterDiscovery(ctx context.Context, tx pgx.Tx, parent model.Run) error {
	waiting, err := runs.QueueImportMetadata(ctx, tx, parent)
	if err != nil || !waiting {
		return err
	}
	var held bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.runs WHERE provider_id=$1 AND mode='metadata' AND pause_requested)`, parent.ProviderID).Scan(&held); err != nil {
		return postgres.Wrap("check held metadata", err)
	}
	if held {
		return nil
	}
	if err := runs.LockProviderSecrets(ctx, tx, parent.Config); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `UPDATE aiosources.runs SET status='succeeded',pause_reason='',finished_at=NOW(),error=''
WHERE provider_id=$1 AND mode='metadata' AND status IN ('queued','paused') RETURNING `+runs.Columns, parent.ProviderID)
	if err != nil {
		return postgres.Wrap("replace earlier metadata", err)
	}
	replaced, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.Run, error) { return runs.Scan(row) })
	if err != nil {
		return postgres.Wrap("replace earlier metadata", err)
	}
	for _, run := range replaced {
		if err := runs.LifecycleEvent(ctx, tx, run.ID, string(run.Status), "The remaining details continue in the run that follows the latest import"); err != nil {
			return postgres.Wrap("record replaced metadata", err)
		}
		if err := cleanupSucceededRunWorkState(ctx, tx, run); err != nil {
			return err
		}
	}
	id, err := postgres.NewID()
	if err != nil {
		return err
	}
	// The page and duration budgets of the import only bound its own traversal.
	err = tx.QueryRow(ctx, `INSERT INTO aiosources.runs
(id,provider_id,provider_name,mode,status,max_pages,revision,config,policy,trigger,storage_mode,storage_options)
SELECT $1,parent.provider_id,parent.provider_name,'metadata','queued',0,
parent.revision,parent.config,jsonb_set(parent.policy,'{max_duration_seconds}','0'),parent.trigger,parent.storage_mode,parent.storage_options
FROM aiosources.runs AS parent WHERE parent.id=$2
ON CONFLICT DO NOTHING RETURNING id`, id, parent.ID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return postgres.Wrap("queue discovery metadata", err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO aiosources.events(run_id,kind,message,data) VALUES
($1,'metadata_queued','Source details queued',jsonb_build_object('metadata_run_id',$2::text)),
($2,'queued','Source details queued after a successful import','{}'::jsonb)`, parent.ID, id)
	return postgres.Wrap("record discovery metadata events", err)
}

type metadataUpdate struct {
	sourceID string
	fields   []byte
	rawID    *int64
}

// A detail response can only supplement the same published native identity and
// hash. It cannot create catalogue membership, replace known values, or change
// first_seen_at. Missing attribute keys are merged independently of other fields.
func saveMetadata(ctx context.Context, tx pgx.Tx, run model.Run, update metadataUpdate) error {
	_, err := tx.Exec(ctx, `UPDATE aiosources.torrents AS previous SET
fields=previous.fields
    || COALESCE((SELECT jsonb_object_agg(key,value) FROM jsonb_each($3::jsonb)
        WHERE COALESCE(previous.fields->key,'null'::jsonb)='null'::jsonb),'{}'::jsonb)
    || CASE WHEN jsonb_typeof(previous.fields->'attributes')='object' AND jsonb_typeof($3::jsonb->'attributes')='object'
       THEN jsonb_build_object('attributes',previous.fields->'attributes'
           || COALESCE((SELECT jsonb_object_agg(key,value) FROM jsonb_each($3::jsonb->'attributes')
               WHERE COALESCE(previous.fields->'attributes'->key,'null'::jsonb)='null'::jsonb),'{}'::jsonb))
       ELSE '{}'::jsonb END,
raw_id=$4,last_seen_at=NOW(),historical=FALSE
WHERE provider_id=$1 AND source_id=$2 AND origin IS NULL
AND search_info_hash=aiosources.torrent_hash($3::jsonb->'info_hash')`, run.ProviderID, update.sourceID, update.fields, update.rawID)
	return postgres.Wrap("fill missing native metadata", err)
}
