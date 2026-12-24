-- Torrents of a source that wait for their details. Each import used to keep
-- its own follow-up run, and only one of them advanced at a time.
CREATE TABLE aiosources.metadata_queue (
 provider_id text NOT NULL,
 source_id text NOT NULL,
 published_at timestamptz NOT NULL,
 failures smallint NOT NULL DEFAULT 0,
 PRIMARY KEY (provider_id,source_id),
 FOREIGN KEY (provider_id,source_id) REFERENCES aiosources.torrents(provider_id,source_id) ON DELETE CASCADE
);
CREATE INDEX metadata_queue_order ON aiosources.metadata_queue(provider_id,failures,published_at DESC,source_id);

-- Keep what the unfinished follow-up runs still had to fetch.
INSERT INTO aiosources.metadata_queue(provider_id,source_id,published_at)
SELECT record.provider_id,record.source_id,COALESCE(record.search_published_at,record.first_seen_at)
FROM aiosources.runs AS followup
JOIN aiosources.runs AS parent ON parent.id=followup.metadata_parent_run_id
JOIN aiosources.run_record_identities AS accepted ON accepted.run_id=parent.id
JOIN aiosources.torrents AS record ON record.provider_id=parent.provider_id AND record.source_id=accepted.source_id
WHERE followup.status NOT IN ('succeeded','cancelled')
AND record.origin IS NULL AND record.first_seen_at>=parent.created_at
AND record.source_id>COALESCE(followup.cursor->>'after','')
AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(parent.config->'traversal'->'enrich_fields') AS required(name)
    WHERE COALESCE(record.fields->required.name,'null'::jsonb)='null'::jsonb)
ON CONFLICT DO NOTHING;
WITH moved AS (
 UPDATE aiosources.runs SET status='succeeded',cancel_requested=FALSE,pause_requested=FALSE,pause_reason='',error='',
 finished_at=COALESCE(finished_at,now())
 WHERE metadata_parent_run_id IS NOT NULL AND status NOT IN ('succeeded','cancelled') RETURNING id
)
INSERT INTO aiosources.events(run_id,kind,message)
SELECT id,'succeeded','The remaining details joined the list of this source and continue after its next import' FROM moved;

-- This also drops the constraints and the index of the column.
ALTER TABLE aiosources.runs DROP COLUMN metadata_parent_run_id;
ALTER TABLE aiosources.runs ADD CONSTRAINT runs_check
 CHECK (metadata_filters IS NULL OR (mode='metadata' AND jsonb_typeof(metadata_filters)='object'));

-- An import can wait while the details of its source finish a request.
DROP INDEX aiosources.runs_one_active_provider;
CREATE UNIQUE INDEX runs_one_active_provider ON aiosources.runs(provider_id,(mode='metadata')) WHERE status IN ('queued','running');
