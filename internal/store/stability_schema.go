package store

// Migration 112 eliminates synchronous full-catalog backfills during access
// policy updates, removes cross-provider write serialization when catalog
// tracking is disabled, isolates debrid cache generation locks from metadata
// updates, scopes torrent triggers to semantic columns, adds covering/trigram
// indexes for high-traffic queries, and cleans up any empty legacy schema
// tombstone left behind by 2.3/2.5 upgrades.
const stabilitySchema = `
CREATE TABLE aiosources.aio_cache_state (
 singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
 cache_generation BIGINT NOT NULL DEFAULT 1 CHECK (cache_generation > 0)
);
INSERT INTO aiosources.aio_cache_state(singleton, cache_generation)
SELECT TRUE, cache_generation FROM aiosources.aio_state WHERE id
ON CONFLICT (singleton) DO NOTHING;

ALTER TABLE aiosources.catalog_tracking
 ADD COLUMN initialized BOOLEAN NOT NULL DEFAULT TRUE,
 ADD COLUMN seed_generation BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN seed_next_seq BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN seed_floor BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN seed_provider TEXT NOT NULL DEFAULT '',
 ADD COLUMN seed_source TEXT NOT NULL DEFAULT '',
 ADD COLUMN entity_seed_pending BOOLEAN NOT NULL DEFAULT FALSE,
 ADD COLUMN entity_seed_work_id BIGINT NOT NULL DEFAULT 0;

CREATE OR REPLACE FUNCTION aiosources.clear_catalog_tracking() RETURNS void
 LANGUAGE plpgsql
 AS $$
BEGIN
 UPDATE aiosources.catalog_retention
 SET floor = GREATEST(floor, COALESCE((SELECT max(sequence) FROM aiosources.catalog_journal), 0));
 PERFORM set_config('aiosources.storage_reset', 'on', TRUE);
 TRUNCATE aiosources.catalog_journal, aiosources.catalog_baselines;
 PERFORM set_config('aiosources.storage_reset', 'off', TRUE);
 UPDATE aiosources.catalog_tracking
 SET initialized = TRUE,
     seed_generation = seed_generation + 1,
     seed_next_seq = 0,
     seed_floor = 0,
     seed_provider = '',
     seed_source = '',
     entity_seed_pending = FALSE,
     entity_seed_work_id = 0
 WHERE singleton;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.catalog_publication_lock() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
BEGIN
 IF TG_OP = 'TRUNCATE' THEN
  PERFORM pg_advisory_xact_lock(1768843109, 3);
  RETURN NULL;
 END IF;
 PERFORM pg_advisory_xact_lock_shared(1768843109, 3);
 IF (SELECT enabled FROM aiosources.catalog_tracking WHERE singleton) THEN
  PERFORM pg_advisory_xact_lock(1768843109, 7);
 END IF;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.catalog_share_policy_lock() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
BEGIN
 IF TG_OP = 'INSERT' THEN
  IF NEW.format = 'catalog' AND NEW.enabled THEN
   PERFORM pg_advisory_xact_lock(1768843109, 3);
  END IF;
  RETURN NEW;
 END IF;
 IF TG_OP = 'DELETE' THEN
  IF OLD.format = 'catalog' AND OLD.enabled THEN
   PERFORM pg_advisory_xact_lock(1768843109, 3);
  END IF;
  RETURN OLD;
 END IF;
 IF NEW.format = 'catalog' OR OLD.format = 'catalog' THEN
  PERFORM pg_advisory_xact_lock(1768843109, 3);
 END IF;
 RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.sync_catalog_tracking() RETURNS void
 LANGUAGE plpgsql
 AS $$
DECLARE
 active BOOLEAN;
 previous BOOLEAN;
 sample_count INTEGER;
 start_seq BIGINT;
 est_rows BIGINT;
 stride BIGINT;
 floor_seq BIGINT;
BEGIN
 PERFORM pg_advisory_xact_lock(1768843109, 3);
 SELECT aiosources.catalog_export_active() INTO active;
 SELECT enabled INTO previous FROM aiosources.catalog_tracking WHERE singleton FOR UPDATE;
 IF active = previous THEN RETURN; END IF;
 IF NOT active THEN
  PERFORM aiosources.clear_catalog_tracking();
  UPDATE aiosources.catalog_tracking SET enabled = FALSE WHERE singleton;
  RETURN;
 END IF;
 SELECT count(*) INTO sample_count FROM (SELECT 1 FROM aiosources.torrents LIMIT 2501) s;
 IF sample_count <= 2500 THEN
  INSERT INTO aiosources.catalog_journal(provider_id, source_id, origin, fields)
  SELECT provider_id, source_id, aiosources.catalog_origin(origin, provider_id, source_id), aiosources.catalog_fields(fields)
  FROM aiosources.torrents ORDER BY last_seen_at, provider_id, source_id;
  UPDATE aiosources.catalog_tracking
  SET enabled = TRUE,
      initialized = TRUE,
      seed_generation = seed_generation + 1,
      seed_next_seq = 0,
      seed_floor = 0,
      seed_provider = '',
      seed_source = ''
  WHERE singleton;
 ELSE
  start_seq := nextval(pg_get_serial_sequence('aiosources.catalog_journal', 'sequence'));
  SELECT GREATEST(COALESCE(reltuples, 0), 0)::bigint INTO est_rows
  FROM pg_class WHERE oid = 'aiosources.torrents'::regclass;
  stride := GREATEST(100000000::bigint, est_rows * 4 + 10000000::bigint);
  floor_seq := start_seq + stride;
  PERFORM setval(pg_get_serial_sequence('aiosources.catalog_journal', 'sequence'), floor_seq, true);
  UPDATE aiosources.catalog_retention SET floor = GREATEST(floor, floor_seq) WHERE singleton;
  UPDATE aiosources.catalog_tracking
  SET enabled = TRUE,
      initialized = FALSE,
      seed_generation = seed_generation + 1,
      seed_next_seq = start_seq,
      seed_floor = floor_seq,
      seed_provider = '',
      seed_source = ''
  WHERE singleton;
 END IF;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.public_catalog_policy_changed() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 sample_works INTEGER;
BEGIN
 IF TG_TABLE_NAME = 'trusted_users' THEN
  IF TG_OP = 'UPDATE' THEN
   IF (NEW.enabled, NEW.permissions->>'catalog_enabled') IS NOT DISTINCT FROM (OLD.enabled, OLD.permissions->>'catalog_enabled') THEN RETURN NULL; END IF;
  ELSIF TG_OP = 'INSERT' THEN
   IF NOT NEW.enabled OR COALESCE(NEW.permissions->>'catalog_enabled', 'false') <> 'true' THEN RETURN NULL; END IF;
  ELSIF TG_OP = 'DELETE' THEN
   IF NOT OLD.enabled OR COALESCE(OLD.permissions->>'catalog_enabled', 'false') <> 'true' THEN RETURN NULL; END IF;
  END IF;
 END IF;
 IF TG_TABLE_NAME = 'aio_public_access' THEN
  IF (NEW.enabled, NEW.catalog_enabled) IS NOT DISTINCT FROM (OLD.enabled, OLD.catalog_enabled) THEN RETURN NULL; END IF;
  UPDATE aiosources.public_catalog_policy SET revision = revision + 1 WHERE singleton;
 END IF;
 PERFORM aiosources.sync_catalog_tracking();
 PERFORM aiosources.prune_catalog_entity_index();
 IF EXISTS(SELECT 1 FROM aiosources.aio_public_access a CROSS JOIN aiosources.public_catalog_policy p
  WHERE a.singleton AND p.singleton AND a.enabled AND a.catalog_enabled AND p.catalog_entities->>'metadata' = 'true')
  OR EXISTS(SELECT 1 FROM aiosources.trusted_users u CROSS JOIN aiosources.public_catalog_policy p
  WHERE u.enabled AND u.permissions->>'catalog_enabled' = 'true' AND p.singleton AND p.catalog_entities->>'metadata' = 'true') THEN
  SELECT count(*) INTO sample_works FROM (SELECT 1 FROM aiosources.aio_works WHERE media_type IN ('movie', 'tv') LIMIT 2501) s;
  IF sample_works <= 2500 THEN
   INSERT INTO aiosources.catalog_entity_changes(kind, identity, changed_tx)
   SELECT 'metadata', w.media_type||':'||w.tmdb_id, pg_current_xact_id()::text::bigint
   FROM aiosources.aio_works w CROSS JOIN aiosources.public_catalog_policy p
   WHERE p.singleton AND w.catalog_import_source = '' AND w.media_type IN ('movie', 'tv') AND EXISTS(
    SELECT 1 FROM aiosources.aio_matches m JOIN aiosources.torrents t USING(provider_id, source_id)
    WHERE m.work_id = w.id AND m.status = 'matched' AND m.fingerprint = t.fields_fingerprint AND m.revision = w.revision
     AND NOT EXISTS(SELECT 1 FROM aiosources.aio_match_queue q WHERE q.provider_id = t.provider_id AND q.source_id = t.source_id)
     AND NOT w.adult
     AND (cardinality(p.source_ids) = 0 OR t.provider_id = ANY(p.source_ids)))
   ON CONFLICT DO NOTHING;
  ELSE
   UPDATE aiosources.catalog_tracking
   SET entity_seed_pending = TRUE, entity_seed_work_id = 0
   WHERE singleton;
  END IF;
 END IF;
 RETURN NULL;
END;
$$;

DROP TRIGGER IF EXISTS catalog_tracking_policy_lock ON aiosources.shares;
CREATE TRIGGER catalog_tracking_policy_lock
 BEFORE INSERT OR DELETE OR UPDATE OF enabled, expires_at ON aiosources.shares
 FOR EACH ROW EXECUTE FUNCTION aiosources.catalog_share_policy_lock();

DROP TRIGGER IF EXISTS catalog_publication_record ON aiosources.torrents;
CREATE TRIGGER catalog_publication_record
 AFTER INSERT OR DELETE OR UPDATE OF provider_id, source_id, fields, origin ON aiosources.torrents
 FOR EACH ROW EXECUTE FUNCTION aiosources.catalog_publication_record();

DROP TRIGGER IF EXISTS torrent_history_record ON aiosources.torrents;
CREATE TRIGGER torrent_history_record
 AFTER INSERT OR DELETE OR UPDATE OF provider_id, source_id, fields, origin ON aiosources.torrents
 FOR EACH ROW EXECUTE FUNCTION aiosources.torrent_history_record();

CREATE OR REPLACE FUNCTION aiosources.music_term_norm(input text) RETURNS text
 LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
 AS $$
 SELECT btrim(regexp_replace(lower(input), '[^[:alnum:]]+', ' ', 'g'));
$$;

CREATE INDEX IF NOT EXISTS aio_works_published_lookup
 ON aiosources.aio_works (id) INCLUDE (revision, media_type, adult);

CREATE INDEX IF NOT EXISTS aio_works_video_published
 ON aiosources.aio_works (media_type, id) INCLUDE (revision)
 WHERE NOT adult AND media_type IN ('movie', 'tv');

CREATE INDEX IF NOT EXISTS aio_matches_music_work
 ON aiosources.aio_matches (work_id)
 WHERE status = 'matched' AND work_id IS NOT NULL AND music_kind <> '';

DO $cleanup$
DECLARE
 ns TEXT;
 is_tombstone BOOLEAN;
BEGIN
 FOR ns IN
  SELECT n.nspname FROM pg_namespace n
  WHERE n.nspname NOT IN ('aiosources', 'public', 'pg_toast', 'pg_catalog', 'information_schema')
    AND n.nspname NOT LIKE 'pg\_%'
    AND to_regclass(format('%I.schema_migrations', n.nspname)) IS NOT NULL
    AND NOT EXISTS (
     SELECT 1 FROM pg_class c
     WHERE c.relnamespace = n.oid AND c.relkind IN ('r', 'p', 'v', 'm', 'S') AND c.relname <> 'schema_migrations'
    )
    AND NOT EXISTS (
     SELECT 1 FROM pg_proc p WHERE p.pronamespace = n.oid
    )
 LOOP
  EXECUTE format('SELECT count(*)=1 AND bool_and(version=1 AND checksum=''application-data-moved-to-aiosources'') FROM %I.schema_migrations', ns) INTO is_tombstone;
  IF is_tombstone THEN
   EXECUTE format('DROP SCHEMA %I CASCADE', ns);
  END IF;
 END LOOP;
END;
$cleanup$;
`
