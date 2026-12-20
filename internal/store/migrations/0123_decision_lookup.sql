
CREATE INDEX IF NOT EXISTS torrents_decision_lookup
 ON aiosources.torrents(provider_id,source_id) INCLUDE (fields_fingerprint);
ALTER TABLE aiosources.aio_matches
 DROP CONSTRAINT aio_matches_pkey,
 ADD CONSTRAINT aio_matches_pkey PRIMARY KEY (provider_id,source_id) INCLUDE (fingerprint,status,work_id,revision);
