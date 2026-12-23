-- Visitors only see cached torrents that hold a file to download. Reading the
-- file list of every candidate took seconds on a broad search.
-- Observations that no cache lifetime can use any more are not worth rewriting.
DELETE FROM aiosources.aio_shared_availability WHERE checked_at<now()-interval '31 days';
ALTER TABLE aiosources.aio_shared_availability
 ADD COLUMN has_download_file boolean GENERATED ALWAYS AS (aiosources.catalog_has_download_file(files)) STORED;

-- The regular cleanup finds outdated observations by date.
CREATE INDEX aio_shared_availability_checked_at ON aiosources.aio_shared_availability (checked_at);
CREATE INDEX aio_availability_checked_at ON aiosources.aio_availability (checked_at);
CREATE INDEX aio_resources_checked_at ON aiosources.aio_resources (checked_at);
