package store

const statsCountsV2Schema = `
DROP TABLE IF EXISTS aiosources.decision_epochs;
CREATE TABLE aiosources.decision_epochs (
 provider_id TEXT NOT NULL DEFAULT '',
 txid xid8 NOT NULL,
 id BIGINT GENERATED ALWAYS AS IDENTITY NOT NULL,
 PRIMARY KEY (provider_id, txid)
);
INSERT INTO aiosources.decision_epochs(provider_id, txid)
VALUES ('', pg_current_xact_id())
ON CONFLICT (provider_id, txid) DO NOTHING;

CREATE OR REPLACE FUNCTION aiosources.decision_epoch_global_change() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 cur text := pg_current_xact_id()::text;
BEGIN
 IF pg_catalog.current_setting('aiosources.decision_epoch_global_tx', true) IS DISTINCT FROM cur THEN
  INSERT INTO aiosources.decision_epochs(provider_id, txid)
  VALUES ('', pg_current_xact_id())
  ON CONFLICT (provider_id, txid) DO NOTHING;
  PERFORM pg_catalog.set_config('aiosources.decision_epoch_global_tx', cur, true);
 END IF;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.decision_epoch_works_delete() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 cur text := pg_current_xact_id()::text;
BEGIN
 IF pg_catalog.current_setting('aiosources.decision_epoch_global_tx', true) IS DISTINCT FROM cur
    AND EXISTS (SELECT 1 FROM old_rows LIMIT 1) THEN
  INSERT INTO aiosources.decision_epochs(provider_id, txid)
  VALUES ('', pg_current_xact_id())
  ON CONFLICT (provider_id, txid) DO NOTHING;
  PERFORM pg_catalog.set_config('aiosources.decision_epoch_global_tx', cur, true);
 END IF;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.decision_epoch_provider_insert() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
BEGIN
 INSERT INTO aiosources.decision_epochs(provider_id, txid)
 SELECT DISTINCT provider_id, pg_current_xact_id()
 FROM new_rows
 ON CONFLICT (provider_id, txid) DO NOTHING;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.decision_epoch_provider_delete() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
BEGIN
 INSERT INTO aiosources.decision_epochs(provider_id, txid)
 SELECT DISTINCT provider_id, pg_current_xact_id()
 FROM old_rows
 ON CONFLICT (provider_id, txid) DO NOTHING;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.decision_epoch_provider_update() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 cur text := pg_current_xact_id()::text;
 k_new text := 'aiosources.de_' || md5(NEW.provider_id);
 k_old text;
BEGIN
 IF OLD.provider_id IS DISTINCT FROM NEW.provider_id THEN
  k_old := 'aiosources.de_' || md5(OLD.provider_id);
  IF pg_catalog.current_setting(k_old, true) IS DISTINCT FROM cur THEN
   INSERT INTO aiosources.decision_epochs(provider_id, txid)
   VALUES (OLD.provider_id, pg_current_xact_id())
   ON CONFLICT (provider_id, txid) DO NOTHING;
   PERFORM pg_catalog.set_config(k_old, cur, true);
  END IF;
 END IF;
 IF pg_catalog.current_setting(k_new, true) IS DISTINCT FROM cur THEN
  INSERT INTO aiosources.decision_epochs(provider_id, txid)
  VALUES (NEW.provider_id, pg_current_xact_id())
  ON CONFLICT (provider_id, txid) DO NOTHING;
  PERFORM pg_catalog.set_config(k_new, cur, true);
 END IF;
 RETURN NULL;
END;
$$;

DROP TRIGGER IF EXISTS decision_epoch_torrents_insert ON aiosources.torrents;
DROP TRIGGER IF EXISTS decision_epoch_torrents_delete ON aiosources.torrents;
DROP TRIGGER IF EXISTS decision_epoch_torrents_update ON aiosources.torrents;
DROP TRIGGER IF EXISTS decision_epoch_torrents_truncate ON aiosources.torrents;
CREATE TRIGGER decision_epoch_torrents_insert
 AFTER INSERT ON aiosources.torrents
 REFERENCING NEW TABLE AS new_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_provider_insert();
CREATE TRIGGER decision_epoch_torrents_delete
 AFTER DELETE ON aiosources.torrents
 REFERENCING OLD TABLE AS old_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_provider_delete();
CREATE TRIGGER decision_epoch_torrents_update
 AFTER UPDATE OF provider_id, source_id, fields ON aiosources.torrents
 FOR EACH ROW
 WHEN (OLD.provider_id IS DISTINCT FROM NEW.provider_id
       OR OLD.source_id IS DISTINCT FROM NEW.source_id
       OR OLD.fields_fingerprint IS DISTINCT FROM NEW.fields_fingerprint)
 EXECUTE FUNCTION aiosources.decision_epoch_provider_update();
CREATE TRIGGER decision_epoch_torrents_truncate
 AFTER TRUNCATE ON aiosources.torrents
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_global_change();

DROP TRIGGER IF EXISTS decision_epoch_matches_insert ON aiosources.aio_matches;
DROP TRIGGER IF EXISTS decision_epoch_matches_delete ON aiosources.aio_matches;
DROP TRIGGER IF EXISTS decision_epoch_matches_update ON aiosources.aio_matches;
DROP TRIGGER IF EXISTS decision_epoch_matches_truncate ON aiosources.aio_matches;
CREATE TRIGGER decision_epoch_matches_insert
 AFTER INSERT ON aiosources.aio_matches
 REFERENCING NEW TABLE AS new_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_provider_insert();
CREATE TRIGGER decision_epoch_matches_delete
 AFTER DELETE ON aiosources.aio_matches
 REFERENCING OLD TABLE AS old_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_provider_delete();
CREATE TRIGGER decision_epoch_matches_update
 AFTER UPDATE OF provider_id, source_id, fingerprint, status, work_id, revision ON aiosources.aio_matches
 FOR EACH ROW
 WHEN (OLD.provider_id IS DISTINCT FROM NEW.provider_id
       OR OLD.source_id IS DISTINCT FROM NEW.source_id
       OR OLD.fingerprint IS DISTINCT FROM NEW.fingerprint
       OR OLD.status IS DISTINCT FROM NEW.status
       OR OLD.work_id IS DISTINCT FROM NEW.work_id
       OR OLD.revision IS DISTINCT FROM NEW.revision)
 EXECUTE FUNCTION aiosources.decision_epoch_provider_update();
CREATE TRIGGER decision_epoch_matches_truncate
 AFTER TRUNCATE ON aiosources.aio_matches
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_global_change();

DROP TRIGGER IF EXISTS decision_epoch_queue_insert ON aiosources.aio_match_queue;
DROP TRIGGER IF EXISTS decision_epoch_queue_delete ON aiosources.aio_match_queue;
DROP TRIGGER IF EXISTS decision_epoch_queue_update ON aiosources.aio_match_queue;
DROP TRIGGER IF EXISTS decision_epoch_queue_truncate ON aiosources.aio_match_queue;
CREATE TRIGGER decision_epoch_queue_insert
 AFTER INSERT ON aiosources.aio_match_queue
 REFERENCING NEW TABLE AS new_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_provider_insert();
CREATE TRIGGER decision_epoch_queue_delete
 AFTER DELETE ON aiosources.aio_match_queue
 REFERENCING OLD TABLE AS old_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_provider_delete();
CREATE TRIGGER decision_epoch_queue_update
 AFTER UPDATE OF provider_id, source_id ON aiosources.aio_match_queue
 FOR EACH ROW
 WHEN (OLD.provider_id IS DISTINCT FROM NEW.provider_id
       OR OLD.source_id IS DISTINCT FROM NEW.source_id)
 EXECUTE FUNCTION aiosources.decision_epoch_provider_update();
CREATE TRIGGER decision_epoch_queue_truncate
 AFTER TRUNCATE ON aiosources.aio_match_queue
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_global_change();

DROP TRIGGER IF EXISTS decision_epoch_works_delete ON aiosources.aio_works;
DROP TRIGGER IF EXISTS decision_epoch_works_update ON aiosources.aio_works;
DROP TRIGGER IF EXISTS decision_epoch_works_truncate ON aiosources.aio_works;
CREATE TRIGGER decision_epoch_works_delete
 AFTER DELETE ON aiosources.aio_works
 REFERENCING OLD TABLE AS old_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_works_delete();
CREATE TRIGGER decision_epoch_works_update
 AFTER UPDATE OF revision, media_type ON aiosources.aio_works
 FOR EACH ROW
 WHEN (OLD.revision IS DISTINCT FROM NEW.revision
       OR OLD.media_type IS DISTINCT FROM NEW.media_type)
 EXECUTE FUNCTION aiosources.decision_epoch_global_change();
CREATE TRIGGER decision_epoch_works_truncate
 AFTER TRUNCATE ON aiosources.aio_works
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_global_change();

DROP FUNCTION IF EXISTS aiosources.touch_decision_epoch();
DROP FUNCTION IF EXISTS aiosources.decision_epoch_insert();
DROP FUNCTION IF EXISTS aiosources.decision_epoch_delete();
DROP FUNCTION IF EXISTS aiosources.decision_epoch_change();

ALTER TABLE aiosources.aio_trending_snapshots
 DROP CONSTRAINT IF EXISTS aio_trending_snapshots_rank_check,
 ADD CONSTRAINT aio_trending_snapshots_rank_check CHECK (rank >= 1 AND rank <= 100);
UPDATE aiosources.aio_trending_state SET computed_at = 'epoch';
`
