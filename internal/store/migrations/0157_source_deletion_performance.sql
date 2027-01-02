-- Source deletion sets aiosources.storage_reset = 'on' before deleting all
-- torrents for a source, then purges catalog_journal, torrent_history and
-- correspondence state in bulk. Guard row-level triggers on torrents against
-- storage_reset so bulk deletion does not write hundreds of thousands of
-- journal/history rows or run per-row correspondence lookups only to delete
-- them immediately afterward.

CREATE OR REPLACE FUNCTION aiosources.torrent_history_record() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE
    publication_run TEXT := NULLIF(current_setting('aiosources.publication_run_id',TRUE),'');
    old_origin JSONB;
    new_origin JSONB;
BEGIN
 IF current_setting('aiosources.storage_reset',TRUE)='on' THEN RETURN NULL; END IF;
 IF NOT (SELECT (options->>'publication_history')::boolean FROM aiosources.storage_settings WHERE singleton) THEN RETURN NULL; END IF;
    IF TG_OP IN ('UPDATE','DELETE') THEN old_origin := aiosources.catalog_origin(OLD.origin,OLD.provider_id,OLD.source_id); END IF;
    IF TG_OP IN ('INSERT','UPDATE') THEN new_origin := aiosources.catalog_origin(NEW.origin,NEW.provider_id,NEW.source_id); END IF;
    IF TG_OP='UPDATE' AND OLD.provider_id=NEW.provider_id AND OLD.source_id=NEW.source_id THEN
        IF OLD.fields IS NOT DISTINCT FROM NEW.fields AND old_origin IS NOT DISTINCT FROM new_origin THEN RETURN NULL; END IF;
        INSERT INTO aiosources.torrent_history(occurrence_id,provider_id,source_id,run_id,kind,before_fields,after_fields,origin,before_origin)
        VALUES(NEW.occurrence_id,NEW.provider_id,NEW.source_id,publication_run,'updated',OLD.fields,NEW.fields,new_origin,old_origin);
        RETURN NULL;
    END IF;
    IF TG_OP IN ('UPDATE','DELETE') THEN
        INSERT INTO aiosources.torrent_history(occurrence_id,provider_id,source_id,run_id,kind,before_fields,origin,before_origin)
        VALUES(OLD.occurrence_id,OLD.provider_id,OLD.source_id,publication_run,'deleted',OLD.fields,old_origin,old_origin);
    END IF;
    IF TG_OP IN ('INSERT','UPDATE') THEN
        INSERT INTO aiosources.torrent_history(occurrence_id,provider_id,source_id,run_id,kind,after_fields,origin)
        VALUES(NEW.occurrence_id,NEW.provider_id,NEW.source_id,publication_run,'added',NEW.fields,new_origin);
    END IF;
    RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.catalog_publication_record() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE previous_origin JSONB; next_origin JSONB;
BEGIN
 IF current_setting('aiosources.storage_reset',TRUE)='on' THEN RETURN NULL; END IF;
 IF NOT (SELECT enabled FROM aiosources.catalog_tracking WHERE singleton) THEN RETURN NULL; END IF;
 IF TG_OP='UPDATE' THEN
  IF OLD.provider_id=NEW.provider_id AND OLD.source_id=NEW.source_id
   AND aiosources.catalog_fields(OLD.fields)=aiosources.catalog_fields(NEW.fields)
   AND OLD.origin IS NOT DISTINCT FROM NEW.origin THEN RETURN NULL; END IF;
 END IF;
 IF TG_OP IN ('UPDATE','DELETE') THEN previous_origin:=aiosources.catalog_origin(OLD.origin,OLD.provider_id,OLD.source_id); END IF;
 IF TG_OP IN ('INSERT','UPDATE') THEN next_origin:=aiosources.catalog_origin(NEW.origin,NEW.provider_id,NEW.source_id); END IF;
 IF TG_OP='DELETE' OR (TG_OP='UPDATE' AND (OLD.provider_id<>NEW.provider_id OR OLD.source_id<>NEW.source_id OR previous_origin<>next_origin)) THEN
  INSERT INTO aiosources.catalog_journal(provider_id,source_id,origin,fields,deleted)
  VALUES(OLD.provider_id,OLD.source_id,previous_origin,'{}',TRUE);
 END IF;
 IF TG_OP IN ('INSERT','UPDATE') THEN
  INSERT INTO aiosources.catalog_journal(provider_id,source_id,origin,fields)
  VALUES(NEW.provider_id,NEW.source_id,next_origin,aiosources.catalog_fields(NEW.fields));
 END IF;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.aio_queue_deleted_correspondence() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
 IF current_setting('aiosources.storage_reset',TRUE)='on' THEN RETURN OLD; END IF;
 INSERT INTO aiosources.aio_release_correspondence_queue(scope,scope_key)
 SELECT g.scope,g.scope_key
 FROM aiosources.aio_release_group_members m
 JOIN aiosources.aio_release_groups g ON g.id=m.group_id
 WHERE m.provider_id=OLD.provider_id AND m.source_id=OLD.source_id
 ON CONFLICT(scope,scope_key) DO UPDATE SET version=aiosources.aio_release_correspondence_queue.version+1;
 RETURN OLD;
END;
$$;

DROP TRIGGER IF EXISTS torrent_history_record ON aiosources.torrents;
CREATE TRIGGER torrent_history_record AFTER INSERT OR DELETE OR UPDATE OF provider_id, source_id, fields, origin ON aiosources.torrents
    FOR EACH ROW WHEN (current_setting('aiosources.storage_reset', TRUE) IS DISTINCT FROM 'on')
    EXECUTE FUNCTION aiosources.torrent_history_record();

DROP TRIGGER IF EXISTS catalog_publication_record ON aiosources.torrents;
CREATE TRIGGER catalog_publication_record AFTER INSERT OR DELETE OR UPDATE OF provider_id, source_id, fields, origin ON aiosources.torrents
    FOR EACH ROW WHEN (current_setting('aiosources.storage_reset', TRUE) IS DISTINCT FROM 'on')
    EXECUTE FUNCTION aiosources.catalog_publication_record();

DROP TRIGGER IF EXISTS aio_queue_deleted_correspondence ON aiosources.torrents;
CREATE TRIGGER aio_queue_deleted_correspondence BEFORE DELETE ON aiosources.torrents
    FOR EACH ROW WHEN (current_setting('aiosources.storage_reset', TRUE) IS DISTINCT FROM 'on')
    EXECUTE FUNCTION aiosources.aio_queue_deleted_correspondence();

CREATE INDEX IF NOT EXISTS torrent_history_provider ON aiosources.torrent_history(provider_id);
CREATE INDEX IF NOT EXISTS torrent_history_baselines_provider ON aiosources.torrent_history_baselines(provider_id);
