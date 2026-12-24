-- Failing source details wait longer each time and stay in the list, like the
-- other information jobs. They used to leave it after three failures.
ALTER TABLE aiosources.metadata_queue RENAME COLUMN failures TO attempts;
ALTER TABLE aiosources.metadata_queue ALTER COLUMN attempts TYPE integer,
 ADD COLUMN next_attempt timestamptz NOT NULL DEFAULT now();
