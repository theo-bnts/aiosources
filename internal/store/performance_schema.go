package store

// Migration 113 removes confirmed unused torrent indexes to cut write
// amplification, adds covering/partial indexes for hot availability,
// correspondence, catalog-delta and metadata-pruning queries, and short-circuits
// episode-key extraction on explicitly non-TV torrent records.
const performanceSchema = `
DROP INDEX IF EXISTS aiosources.aio_torrents_hash;
DROP INDEX IF EXISTS aiosources.aio_torrents_mal;

CREATE INDEX IF NOT EXISTS aio_shared_availability_hash_cached
 ON aiosources.aio_shared_availability (hash, service, checked_at)
 WHERE cached;

CREATE INDEX IF NOT EXISTS aio_release_groups_list_order
 ON aiosources.aio_release_groups (enriched_count DESC, updated_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS aio_works_music_generation
 ON aiosources.aio_works (mb_generation)
 WHERE media_type = 'music' AND musicbrainz_id <> '';

CREATE INDEX IF NOT EXISTS aio_works_software_generation
 ON aiosources.aio_works (sw_generation)
 WHERE media_type = 'software' AND software_key <> '';

CREATE INDEX IF NOT EXISTS aio_works_game_generation
 ON aiosources.aio_works (igdb_generation)
 WHERE media_type = 'game' AND igdb_id <> '';

CREATE INDEX IF NOT EXISTS aio_match_reviews_music_active
 ON aiosources.aio_match_reviews (musicbrainz_id)
 WHERE active AND media_type = 'music';

CREATE INDEX IF NOT EXISTS aio_match_reviews_software_active
 ON aiosources.aio_match_reviews (software_key)
 WHERE active AND media_type = 'software';

CREATE INDEX IF NOT EXISTS catalog_journal_origin_seq
 ON aiosources.catalog_journal (origin, sequence DESC);

CREATE INDEX IF NOT EXISTS catalog_baselines_origin
 ON aiosources.catalog_baselines (origin);

CREATE INDEX IF NOT EXISTS mb_artists_seen ON aiosources.mb_artists (mb_seen);
CREATE INDEX IF NOT EXISTS mb_aliases_seen ON aiosources.mb_aliases (mb_seen);
CREATE INDEX IF NOT EXISTS mb_artist_credits_seen ON aiosources.mb_artist_credits (mb_seen);
CREATE INDEX IF NOT EXISTS mb_artist_credit_names_seen ON aiosources.mb_artist_credit_names (mb_seen);
CREATE INDEX IF NOT EXISTS mb_labels_seen ON aiosources.mb_labels (mb_seen);
CREATE INDEX IF NOT EXISTS mb_release_groups_seen ON aiosources.mb_release_groups (mb_seen);
CREATE INDEX IF NOT EXISTS mb_release_group_secondary_types_seen ON aiosources.mb_release_group_secondary_types (mb_seen);
CREATE INDEX IF NOT EXISTS mb_releases_seen ON aiosources.mb_releases (mb_seen);
CREATE INDEX IF NOT EXISTS mb_release_years_seen ON aiosources.mb_release_years (mb_seen);
CREATE INDEX IF NOT EXISTS mb_release_labels_seen ON aiosources.mb_release_labels (mb_seen);
CREATE INDEX IF NOT EXISTS mb_mediums_seen ON aiosources.mb_mediums (mb_seen);
CREATE INDEX IF NOT EXISTS mb_urls_seen ON aiosources.mb_urls (mb_seen);
CREATE INDEX IF NOT EXISTS mb_entity_urls_seen ON aiosources.mb_entity_urls (mb_seen);
CREATE INDEX IF NOT EXISTS mb_redirects_seen ON aiosources.mb_redirects (mb_seen);
CREATE INDEX IF NOT EXISTS mb_cover_art_seen ON aiosources.mb_cover_art (mb_seen);
CREATE INDEX IF NOT EXISTS mb_rg_cover_art_seen ON aiosources.mb_rg_cover_art (mb_seen);

CREATE OR REPLACE FUNCTION aiosources.torrent_episode_key_sync() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 media_kind TEXT;
 k TEXT := '';
BEGIN
 media_kind := lower(COALESCE(NEW.fields->>'media_type', ''));
 IF media_kind NOT IN ('movie', 'book', 'ebook', 'audiobook', 'music', 'software', 'game')
    OR (NEW.fields ? 'season') OR (NEW.fields ? 'episode')
    OR ((NEW.fields->'attributes') IS NOT NULL AND jsonb_typeof(NEW.fields->'attributes') = 'object'
        AND ((NEW.fields->'attributes') ? 'season' OR (NEW.fields->'attributes') ? 'episode')) THEN
  k := aiosources.torrent_episode_key(NEW.fields);
 END IF;
 IF k <> '' THEN
  INSERT INTO aiosources.torrent_episode_keys(provider_id, source_id, episode_key)
  VALUES (NEW.provider_id, NEW.source_id, k)
  ON CONFLICT (provider_id, source_id) DO UPDATE
   SET episode_key = EXCLUDED.episode_key
   WHERE aiosources.torrent_episode_keys.episode_key IS DISTINCT FROM EXCLUDED.episode_key;
 ELSIF TG_OP = 'UPDATE' THEN
  DELETE FROM aiosources.torrent_episode_keys
  WHERE provider_id = NEW.provider_id AND source_id = NEW.source_id;
 END IF;
 RETURN NULL;
END;
$$;
`
