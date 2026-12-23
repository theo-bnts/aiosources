-- Original responses and records have not been kept since 2.3.0.
ALTER TABLE aiosources.raw_records
 DROP COLUMN payload_id,
 DROP COLUMN payload_retained,
 DROP COLUMN raw;
ALTER TABLE aiosources.pages
 DROP COLUMN payload_id,
 DROP COLUMN payload_retained,
 DROP COLUMN body,
 DROP COLUMN require_unique_ids,
 DROP COLUMN reset_staging;
-- The generation in use is the one of aio_cache_state.
ALTER TABLE aiosources.aio_state DROP COLUMN cache_generation;
ALTER TABLE aiosources.aio_trending_state DROP COLUMN duration_ms;
-- Only the retired import-legacy command wrote to this table.
DROP TABLE aiosources.legacy_imports;
