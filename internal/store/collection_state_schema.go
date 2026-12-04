package store

const collectionStateSchema = `
ALTER TABLE aiosources.collection_state
 ADD COLUMN IF NOT EXISTS last_full_succeeded_at TIMESTAMPTZ;
UPDATE aiosources.collection_state
 SET last_full_succeeded_at=initialized_at
 WHERE last_full_succeeded_at IS NULL;
`
