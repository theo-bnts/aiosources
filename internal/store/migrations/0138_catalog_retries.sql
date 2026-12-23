-- Games, software and music count failed attempts and keep the wait a provider
-- asked for, as video and book information already do.
ALTER TABLE aiosources.igdb_state
 ADD COLUMN sync_failures integer NOT NULL DEFAULT 0 CONSTRAINT igdb_state_sync_failures_check CHECK (sync_failures>=0),
 ADD COLUMN provider_retry_at timestamptz;
ALTER TABLE aiosources.mb_state
 ADD COLUMN sync_failures integer NOT NULL DEFAULT 0 CONSTRAINT mb_state_sync_failures_check CHECK (sync_failures>=0),
 ADD COLUMN provider_retry_at timestamptz;
ALTER TABLE aiosources.sw_sync_state
 ADD COLUMN sync_failures integer NOT NULL DEFAULT 0 CONSTRAINT sw_sync_state_sync_failures_check CHECK (sync_failures>=0),
 ADD COLUMN provider_retry_at timestamptz;

-- Each software source now saves how far it was read. An update interrupted under
-- the previous version may have left a source partly written: read it again.
UPDATE aiosources.sw_sync_state SET nvd_snapshot_sha256='',nvd_changes_through=NULL,winget_etag='',homebrew_etag=''
WHERE needs_full_import;
