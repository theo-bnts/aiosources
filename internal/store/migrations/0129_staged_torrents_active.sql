CREATE INDEX IF NOT EXISTS staged_torrents_active
 ON aiosources.staged_torrents (run_id, source_id)
 WHERE NOT deleted;
