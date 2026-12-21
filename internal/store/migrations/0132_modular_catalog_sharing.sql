-- Modular catalog sharing: allow Torrents, Metadata, and Debrid cache to be
-- enabled independently (with optional debrid service scoping) and separate
-- trusted-user catalog sharing policy from anonymous public access.

CREATE TABLE aiosources.trusted_catalog_policy (
    singleton boolean DEFAULT true NOT NULL,
    revision bigint DEFAULT 1 NOT NULL,
    source_ids text[] DEFAULT '{}'::text[] NOT NULL,
    fields text[] DEFAULT '{title,size,info_hash,published_at,category,categories}'::text[] NOT NULL,
    catalog_entities jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT trusted_catalog_policy_catalog_entities_check CHECK ((jsonb_typeof(catalog_entities) = 'object'::text)),
    CONSTRAINT trusted_catalog_policy_fields_check CHECK ((
        (fields <@ ARRAY['title'::text, 'size'::text, 'info_hash'::text, 'published_at'::text, 'category'::text, 'categories'::text])
        AND (
            (cardinality(fields) > 0 AND COALESCE(catalog_entities->>'torrents', 'true') = 'true')
            OR (cardinality(fields) = 0 AND catalog_entities->>'torrents' = 'false' AND (catalog_entities->>'metadata' = 'true' OR catalog_entities->>'availability' = 'true'))
        )
    )),
    CONSTRAINT trusted_catalog_policy_revision_check CHECK ((revision > 0)),
    CONSTRAINT trusted_catalog_policy_singleton_check CHECK (singleton),
    CONSTRAINT trusted_catalog_policy_pkey PRIMARY KEY (singleton)
);

INSERT INTO aiosources.trusted_catalog_policy (singleton, revision, source_ids, fields, catalog_entities)
SELECT singleton, 1, source_ids, fields, catalog_entities
FROM aiosources.public_catalog_policy
WHERE singleton
ON CONFLICT (singleton) DO NOTHING;

ALTER TABLE aiosources.public_catalog_policy
    DROP CONSTRAINT public_catalog_policy_fields_check,
    ADD CONSTRAINT public_catalog_policy_fields_check CHECK ((
        (fields <@ ARRAY['title'::text, 'size'::text, 'info_hash'::text, 'published_at'::text, 'category'::text, 'categories'::text])
        AND (
            (cardinality(fields) > 0 AND COALESCE(catalog_entities->>'torrents', 'true') = 'true')
            OR (cardinality(fields) = 0 AND catalog_entities->>'torrents' = 'false' AND (catalog_entities->>'metadata' = 'true' OR catalog_entities->>'availability' = 'true'))
        )
    ));

ALTER TABLE aiosources.shares
    DROP CONSTRAINT shares_fields_allowed,
    ADD CONSTRAINT shares_fields_allowed CHECK ((
        (fields <@ ARRAY['title'::text, 'size'::text, 'info_hash'::text, 'published_at'::text, 'category'::text, 'categories'::text])
        AND (
            (NOT enabled)
            OR (cardinality(fields) > 0 AND COALESCE(catalog_entities->>'torrents', 'true') = 'true')
            OR (format = 'catalog'::text AND cardinality(fields) = 0 AND catalog_entities->>'torrents' = 'false' AND (catalog_entities->>'metadata' = 'true' OR catalog_entities->>'availability' = 'true'))
        )
    ));

CREATE OR REPLACE FUNCTION aiosources.activity_message(kind text) RETURNS text
    LANGUAGE sql IMMUTABLE
    AS $$
 SELECT CASE WHEN kind = 'security.trusted_catalog_permissions_changed' THEN 'Trusted catalog data permissions changed'
 WHEN kind LIKE 'maintenance.software_%' THEN 'Software information reset' || CASE split_part(split_part(kind,'.',2),'_',2)
 WHEN 'completed' THEN ' completed' WHEN 'interrupted' THEN ' interrupted' ELSE ' failed' END
 WHEN kind LIKE 'maintenance.music_%' THEN 'Music information reset' || CASE split_part(split_part(kind,'.',2),'_',2)
 WHEN 'completed' THEN ' completed' WHEN 'interrupted' THEN ' interrupted' ELSE ' failed' END
 WHEN kind LIKE 'maintenance.games_%' THEN 'Game information reset' || CASE split_part(split_part(kind,'.',2),'_',2)
 WHEN 'completed' THEN ' completed' WHEN 'interrupted' THEN ' interrupted' ELSE ' failed' END
 WHEN kind LIKE 'maintenance.%' THEN
 CASE split_part(split_part(kind,'.',2),'_',1)
 WHEN 'books' THEN 'Book information reset' WHEN 'videos' THEN 'Video information reset'
 WHEN 'metadata' THEN 'Information reset' WHEN 'mapping' THEN 'Automatic identification reset'
 WHEN 'cache' THEN 'Cache observations reset' ELSE 'Maintenance' END
 || CASE split_part(split_part(kind,'.',2),'_',2) WHEN 'completed' THEN ' completed' WHEN 'interrupted' THEN ' interrupted' ELSE ' failed' END
 ELSE aiosources.pre_information_reset_activity_message(kind) END;
$$;

CREATE OR REPLACE FUNCTION aiosources.catalog_export_active(entity text DEFAULT ''::text) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
 SELECT EXISTS(
  SELECT 1 FROM aiosources.shares
  WHERE format = 'catalog' AND enabled AND (expires_at IS NULL OR expires_at > now())
    AND (CASE WHEN entity = '' OR entity = 'torrents' THEN COALESCE(catalog_entities->>'torrents', 'true') = 'true' ELSE catalog_entities->>entity = 'true' END)
 ) OR EXISTS(
  SELECT 1 FROM aiosources.aio_public_access a CROSS JOIN aiosources.public_catalog_policy p
  WHERE a.singleton AND p.singleton AND a.enabled AND a.catalog_enabled
    AND (CASE WHEN entity = '' OR entity = 'torrents' THEN COALESCE(p.catalog_entities->>'torrents', 'true') = 'true' ELSE p.catalog_entities->>entity = 'true' END)
 ) OR EXISTS(
  SELECT 1 FROM aiosources.trusted_users u CROSS JOIN aiosources.trusted_catalog_policy p
  WHERE u.enabled AND u.permissions->>'catalog_enabled' = 'true' AND p.singleton
    AND (CASE WHEN entity = '' OR entity = 'torrents' THEN COALESCE(p.catalog_entities->>'torrents', 'true') = 'true' ELSE p.catalog_entities->>entity = 'true' END)
 );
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
 SELECT aiosources.catalog_export_active('torrents') INTO active;
 SELECT enabled INTO previous FROM aiosources.catalog_tracking WHERE singleton FOR UPDATE;
 IF active = previous THEN RETURN; END IF;
 IF NOT active THEN
  UPDATE aiosources.catalog_retention
  SET floor = GREATEST(floor, COALESCE((SELECT max(sequence) FROM aiosources.catalog_journal), 0));
  PERFORM set_config('aiosources.storage_reset', 'on', TRUE);
  TRUNCATE aiosources.catalog_journal, aiosources.catalog_baselines;
  PERFORM set_config('aiosources.storage_reset', 'off', TRUE);
  UPDATE aiosources.catalog_tracking
  SET enabled = FALSE,
      initialized = TRUE,
      seed_generation = seed_generation + 1,
      seed_next_seq = 0,
      seed_floor = 0,
      seed_provider = '',
      seed_source = ''
  WHERE singleton;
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

CREATE OR REPLACE FUNCTION aiosources.prune_catalog_entity_index() RETURNS void
    LANGUAGE plpgsql
    AS $$
BEGIN
 PERFORM pg_advisory_xact_lock(1768843109, 8);
 IF NOT aiosources.catalog_export_active('metadata') THEN
  DELETE FROM aiosources.catalog_entity_changes WHERE kind = 'metadata';
  UPDATE aiosources.catalog_tracking
  SET entity_seed_pending = FALSE, entity_seed_work_id = 0
  WHERE singleton;
 END IF;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.public_catalog_policy_changed() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE
 sample_works INTEGER;
 public_meta BOOLEAN;
 trusted_meta BOOLEAN;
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
 SELECT EXISTS(
  SELECT 1 FROM aiosources.aio_public_access a CROSS JOIN aiosources.public_catalog_policy p
  WHERE a.singleton AND p.singleton AND a.enabled AND a.catalog_enabled AND p.catalog_entities->>'metadata' = 'true'
 ) INTO public_meta;
 SELECT EXISTS(
  SELECT 1 FROM aiosources.trusted_users u CROSS JOIN aiosources.trusted_catalog_policy p
  WHERE u.enabled AND u.permissions->>'catalog_enabled' = 'true' AND p.singleton AND p.catalog_entities->>'metadata' = 'true'
 ) INTO trusted_meta;
 IF public_meta OR trusted_meta THEN
  SELECT count(*) INTO sample_works FROM (SELECT 1 FROM aiosources.aio_works WHERE media_type IN ('movie', 'tv') LIMIT 2501) s;
  IF sample_works <= 2500 THEN
   INSERT INTO aiosources.catalog_entity_changes(kind, identity, changed_tx)
   SELECT 'metadata', w.media_type||':'||w.tmdb_id, pg_current_xact_id()::text::bigint
   FROM aiosources.aio_works w
   WHERE w.catalog_import_source = '' AND w.media_type IN ('movie', 'tv') AND NOT w.adult AND EXISTS(
    SELECT 1 FROM aiosources.aio_matches m JOIN aiosources.torrents t USING(provider_id, source_id)
    WHERE m.work_id = w.id AND m.status = 'matched' AND m.fingerprint = t.fields_fingerprint AND m.revision = w.revision
     AND NOT EXISTS(SELECT 1 FROM aiosources.aio_match_queue q WHERE q.provider_id = t.provider_id AND q.source_id = t.source_id)
     AND (
      (public_meta AND EXISTS(SELECT 1 FROM aiosources.public_catalog_policy p WHERE p.singleton AND (cardinality(p.source_ids) = 0 OR t.provider_id = ANY(p.source_ids))))
      OR (trusted_meta AND EXISTS(SELECT 1 FROM aiosources.trusted_catalog_policy p WHERE p.singleton AND (cardinality(p.source_ids) = 0 OR t.provider_id = ANY(p.source_ids))))
     ))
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

DROP TRIGGER catalog_tracking_policy_changed ON aiosources.shares;
CREATE TRIGGER catalog_tracking_policy_changed
 AFTER INSERT OR DELETE OR UPDATE OF enabled, expires_at, catalog_entities ON aiosources.shares
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.catalog_tracking_changed();

DROP TRIGGER catalog_tracking_policy_lock ON aiosources.shares;
CREATE TRIGGER catalog_tracking_policy_lock
 BEFORE INSERT OR DELETE OR UPDATE OF enabled, expires_at, catalog_entities ON aiosources.shares
 FOR EACH ROW EXECUTE FUNCTION aiosources.catalog_share_policy_lock();

CREATE TRIGGER trusted_catalog_data_policy
 AFTER UPDATE OF source_ids, fields, catalog_entities ON aiosources.trusted_catalog_policy
 FOR EACH ROW EXECUTE FUNCTION aiosources.public_catalog_policy_changed();
