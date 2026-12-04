package store

// Migration 114 caches tracker scrape seeder counts scoped by either "public"
// or an irreversible fingerprint of an authorized instance private announce.
const trackerSeedersSchema = `
CREATE TABLE IF NOT EXISTS aiosources.aio_tracker_seeders (
 scope TEXT NOT NULL,
 hash TEXT NOT NULL,
 seeders INTEGER CHECK (seeders IS NULL OR seeders >= 0),
 leechers INTEGER CHECK (leechers IS NULL OR leechers >= 0),
 checked_at TIMESTAMPTZ NOT NULL,
 PRIMARY KEY (scope, hash)
);

CREATE INDEX IF NOT EXISTS aio_tracker_seeders_checked_at
 ON aiosources.aio_tracker_seeders (checked_at);

CREATE INDEX IF NOT EXISTS aio_tracker_seeders_hash_scope
 ON aiosources.aio_tracker_seeders (hash, scope, checked_at);
`
