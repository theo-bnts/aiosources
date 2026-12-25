-- Pending release group projections and removals from MusicBrainz replication
-- packets. Staging commits the raw packet and its cursor without locking shared
-- metadata, and projection drains this queue in bounded chunks.
CREATE TABLE aiosources.mb_replication_queue (
 release_group_id integer PRIMARY KEY
);

CREATE TABLE aiosources.mb_replication_deletes (
 gid text PRIMARY KEY
);
