-- A torrent used to leave the search after any change of its fields, until it was
-- identified again. Now it stays when no rule of the identification reads the
-- change: details mostly bring languages and technical facts.
CREATE FUNCTION aiosources.aio_identification_fields(fields jsonb) RETURNS jsonb
 LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
 AS $$
 SELECT (fields-'attributes'-display.keys) || CASE WHEN jsonb_typeof(fields->'attributes')='object'
  AND (fields->'attributes')-display.keys<>'{}' THEN jsonb_build_object('attributes',(fields->'attributes')-display.keys) ELSE '{}' END
 FROM (VALUES (ARRAY['audiolangs','languages','language','sublangs','subtitles',
  'resolution','quality','source','codec','video_codec','videocodec','audio_codec','audiocodec','audio_channels','audiochannels',
  'hdr','bitrate','duration','release_group','release_type','edition','proper','repack',
  'filename','file_name','file_index','file_size','folder_name','folder_size','private','published_at','metadata'])) AS display(keys)
$$;

-- The version of the queue up to which the current match remains valid. Any other
-- reason to identify the torrent again raises the version alone.
ALTER TABLE aiosources.aio_match_queue ADD COLUMN kept_version bigint NOT NULL DEFAULT 0;
CREATE VIEW aiosources.aio_pending_identifications AS
SELECT provider_id,source_id FROM aiosources.aio_match_queue WHERE kept_version<>version;

-- A kept torrent still goes through the queue, which also refreshes the languages
-- that it exchanges with the same releases of other sources. Until then it keeps
-- those it had, unless their group is being computed: waiting for it could deadlock.
CREATE OR REPLACE FUNCTION aiosources.aio_queue_torrent() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 kept BOOLEAN := FALSE;
BEGIN
 IF TG_OP='UPDATE' THEN
  IF NEW.fields::text=OLD.fields::text THEN RETURN NEW; END IF;
  IF aiosources.aio_identification_fields(NEW.fields)=aiosources.aio_identification_fields(OLD.fields) THEN
   UPDATE aiosources.aio_matches SET fingerprint=NEW.fields_fingerprint
   WHERE provider_id=NEW.provider_id AND source_id=NEW.source_id AND fingerprint=OLD.fields_fingerprint;
   kept:=FOUND;
  END IF;
  IF kept THEN
   UPDATE aiosources.aio_release_group_members SET fingerprint=NEW.fields_fingerprint
   WHERE (provider_id,source_id) IN (SELECT provider_id,source_id FROM aiosources.aio_release_group_members
    WHERE provider_id=NEW.provider_id AND source_id=NEW.source_id AND fingerprint=OLD.fields_fingerprint FOR UPDATE SKIP LOCKED);
  END IF;
 END IF;
 INSERT INTO aiosources.aio_match_queue AS queued(provider_id,source_id,kept_version) VALUES(NEW.provider_id,NEW.source_id,CASE WHEN kept THEN 1 ELSE 0 END)
 ON CONFLICT(provider_id,source_id) DO UPDATE SET version=queued.version+1,
 kept_version=CASE WHEN kept AND queued.kept_version=queued.version THEN queued.version+1 ELSE 0 END;
 RETURN NEW;
END $$;

-- Following the fields of a torrent changes nothing for the works that are shared.
DROP TRIGGER catalog_match_changed ON aiosources.aio_matches;
CREATE TRIGGER catalog_match_changed AFTER INSERT OR UPDATE OF work_id,status ON aiosources.aio_matches
 FOR EACH ROW EXECUTE FUNCTION aiosources.catalog_entity_changed();

-- A new share policy lists the works of kept torrents too.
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
     AND NOT EXISTS(SELECT 1 FROM aiosources.aio_pending_identifications q WHERE q.provider_id = t.provider_id AND q.source_id = t.source_id)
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
