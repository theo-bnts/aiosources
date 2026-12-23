-- Deleting a work looks for its trending entries.
CREATE INDEX aio_trending_snapshots_work ON aiosources.aio_trending_snapshots (work_id);
