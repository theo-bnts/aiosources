-- The thresholds the automatic identifications were made with. When the saved
-- thresholds differ, a background job queues those identifications again.
ALTER TABLE aiosources.aio_state ADD COLUMN matching_policy jsonb NOT NULL DEFAULT '{}'::jsonb;
UPDATE aiosources.aio_state SET matching_policy=(SELECT values FROM aiosources.runtime_settings WHERE section='matching');
