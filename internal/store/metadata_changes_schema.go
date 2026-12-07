package store

const aioMetadataChangesSchema = `
CREATE TABLE aiosources.aio_metadata_changes (
 change_date date NOT NULL,
 media_type text NOT NULL CHECK (media_type IN ('movie','tv')),
 tmdb_id text NOT NULL,
 observed_through timestamptz NOT NULL,
 closed boolean NOT NULL,
 PRIMARY KEY (change_date,media_type,tmdb_id)
);
`
