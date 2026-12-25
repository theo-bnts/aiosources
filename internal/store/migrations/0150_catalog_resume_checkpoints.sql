-- Durable dump and projection checkpoints so interrupted MusicBrainz full dumps
-- and Software catalog projections resume from their last committed chunk
-- without repeating completed phases or re-merging staged rows.
ALTER TABLE aiosources.mb_state
 ADD COLUMN dump_snapshot text NOT NULL DEFAULT '',
 ADD COLUMN dump_step text NOT NULL DEFAULT '',
 ADD COLUMN dump_tables_done text[] NOT NULL DEFAULT '{}'::text[],
 ADD COLUMN dump_table text NOT NULL DEFAULT '',
 ADD COLUMN dump_line bigint NOT NULL DEFAULT 0,
 ADD COLUMN dump_schema_sequence integer NOT NULL DEFAULT 0,
 ADD COLUMN dump_replication_sequence bigint NOT NULL DEFAULT 0,
 ADD COLUMN dump_timestamp timestamp with time zone,
 ADD COLUMN project_after integer NOT NULL DEFAULT 0,
 ADD COLUMN pruned_generation bigint NOT NULL DEFAULT 0;

ALTER TABLE aiosources.sw_sync_state
 ADD COLUMN merge_generation bigint NOT NULL DEFAULT 0,
 ADD COLUMN project_after text NOT NULL DEFAULT '';
