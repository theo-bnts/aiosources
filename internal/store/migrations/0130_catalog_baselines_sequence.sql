-- Full catalog pages seek into both the retained history and the journal.
CREATE INDEX IF NOT EXISTS catalog_baselines_sequence
 ON aiosources.catalog_baselines (sequence);
