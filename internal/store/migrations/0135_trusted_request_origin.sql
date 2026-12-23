-- Trusted accounts have their own origin in the Stremio and operation history.
-- Rows already saved as private or public cannot be told apart and stay as is.
ALTER TABLE aiosources.stremio_requests
 DROP CONSTRAINT stremio_requests_origin_check,
 ADD CONSTRAINT stremio_requests_origin_check CHECK (origin IN ('private','trusted','public'));
ALTER TABLE aiosources.operation_runs
 DROP CONSTRAINT operation_runs_trigger_check,
 ADD CONSTRAINT operation_runs_trigger_check CHECK (trigger IN ('manual','automatic','playback','trusted','public'));
