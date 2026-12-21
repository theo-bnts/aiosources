DROP INDEX IF EXISTS aiosources.torrents_occurrence_id;
CREATE INDEX torrents_occurrence_id ON aiosources.torrents USING btree (occurrence_id);
