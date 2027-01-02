-- An uncached answer now lasts for a share of the release age. A release that a
-- debrid service accepted may be cached within minutes, whatever its age, so the
-- answers given since then count from that date. No account is recorded.
CREATE TABLE aiosources.aio_accepted_releases (
 service text NOT NULL,
 hash text NOT NULL,
 accepted_at timestamptz NOT NULL,
 PRIMARY KEY (service, hash)
);
