-- TMDB updates keep their progress and retry clock in their own row, like the
-- other information services. The shared aio_state row stays locked while
-- torrents are identified, so a failed update could lose its wait.
CREATE TABLE aiosources.tmdb_state (
 singleton boolean PRIMARY KEY DEFAULT true CONSTRAINT tmdb_state_singleton_check CHECK (singleton),
 last_sync timestamptz,
 changes_through timestamptz,
 applied_through timestamptz,
 inventory_date text NOT NULL DEFAULT '',
 recovery_started_at timestamptz,
 retry_at timestamptz,
 provider_retry_at timestamptz,
 sync_failures integer NOT NULL DEFAULT 0 CONSTRAINT tmdb_state_sync_failures_check CHECK (sync_failures>=0),
 error text NOT NULL DEFAULT ''
);
INSERT INTO aiosources.tmdb_state(last_sync,changes_through,applied_through,inventory_date,recovery_started_at,retry_at,provider_retry_at,sync_failures,error)
SELECT last_sync,changes_through,applied_through,inventory_date,recovery_started_at,sync_retry_at,provider_retry_at,sync_failures,sync_error FROM aiosources.aio_state;
ALTER TABLE aiosources.aio_state
 DROP COLUMN last_sync,
 DROP COLUMN changes_through,
 DROP COLUMN applied_through,
 DROP COLUMN inventory_date,
 DROP COLUMN recovery_started_at,
 DROP COLUMN sync_retry_at,
 DROP COLUMN provider_retry_at,
 DROP COLUMN sync_failures,
 DROP COLUMN sync_error;
