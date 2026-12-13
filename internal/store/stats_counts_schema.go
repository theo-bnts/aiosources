package store

// Maintain exact single-table counts and lock-free decision epoch markers so
// live statistics read O(1) counters or indexed epoch watermarks instead of
// scanning catalog tables or missing cache on unrelated database writes.
const statsCountsSchema = `
CREATE TABLE IF NOT EXISTS aiosources.source_torrent_counts (
 provider_id TEXT PRIMARY KEY,
 imported BIGINT NOT NULL DEFAULT 0 CHECK (imported >= 0)
);
TRUNCATE aiosources.source_torrent_counts;
INSERT INTO aiosources.source_torrent_counts(provider_id, imported)
SELECT provider_id, count(*)::bigint
FROM aiosources.torrents
GROUP BY provider_id;

CREATE OR REPLACE FUNCTION aiosources.source_torrent_counts_insert() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 rec RECORD;
BEGIN
 FOR rec IN
  SELECT provider_id, count(*)::bigint AS n
  FROM new_rows
  GROUP BY provider_id
  ORDER BY provider_id
 LOOP
  INSERT INTO aiosources.source_torrent_counts(provider_id, imported)
  VALUES (rec.provider_id, rec.n)
  ON CONFLICT (provider_id) DO UPDATE
   SET imported = aiosources.source_torrent_counts.imported + EXCLUDED.imported;
 END LOOP;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.source_torrent_counts_delete() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 rec RECORD;
BEGIN
 FOR rec IN
  SELECT provider_id, count(*)::bigint AS n
  FROM old_rows
  GROUP BY provider_id
  ORDER BY provider_id
 LOOP
  UPDATE aiosources.source_torrent_counts
  SET imported = imported - rec.n
  WHERE provider_id = rec.provider_id;
 END LOOP;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.source_torrent_counts_move() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
BEGIN
 IF OLD.provider_id < NEW.provider_id THEN
  UPDATE aiosources.source_torrent_counts SET imported = imported - 1 WHERE provider_id = OLD.provider_id;
  INSERT INTO aiosources.source_torrent_counts(provider_id, imported) VALUES (NEW.provider_id, 1)
   ON CONFLICT (provider_id) DO UPDATE SET imported = aiosources.source_torrent_counts.imported + 1;
 ELSE
  INSERT INTO aiosources.source_torrent_counts(provider_id, imported) VALUES (NEW.provider_id, 1)
   ON CONFLICT (provider_id) DO UPDATE SET imported = aiosources.source_torrent_counts.imported + 1;
  UPDATE aiosources.source_torrent_counts SET imported = imported - 1 WHERE provider_id = OLD.provider_id;
 END IF;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.source_torrent_counts_truncate() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
BEGIN
 DELETE FROM aiosources.source_torrent_counts;
 RETURN NULL;
END;
$$;

DROP TRIGGER IF EXISTS source_torrent_counts_insert ON aiosources.torrents;
DROP TRIGGER IF EXISTS source_torrent_counts_delete ON aiosources.torrents;
DROP TRIGGER IF EXISTS source_torrent_counts_move ON aiosources.torrents;
DROP TRIGGER IF EXISTS source_torrent_counts_truncate ON aiosources.torrents;
CREATE TRIGGER source_torrent_counts_insert
 AFTER INSERT ON aiosources.torrents
 REFERENCING NEW TABLE AS new_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.source_torrent_counts_insert();
CREATE TRIGGER source_torrent_counts_delete
 AFTER DELETE ON aiosources.torrents
 REFERENCING OLD TABLE AS old_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.source_torrent_counts_delete();
CREATE TRIGGER source_torrent_counts_move
 AFTER UPDATE OF provider_id ON aiosources.torrents
 FOR EACH ROW
 WHEN (OLD.provider_id IS DISTINCT FROM NEW.provider_id)
 EXECUTE FUNCTION aiosources.source_torrent_counts_move();
CREATE TRIGGER source_torrent_counts_truncate
 AFTER TRUNCATE ON aiosources.torrents
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.source_torrent_counts_truncate();

CREATE TABLE IF NOT EXISTS aiosources.aio_video_counts (
 media_type TEXT PRIMARY KEY CHECK (media_type IN ('movie', 'tv')),
 count BIGINT NOT NULL DEFAULT 0 CHECK (count >= 0)
);
TRUNCATE aiosources.aio_video_counts;
INSERT INTO aiosources.aio_video_counts(media_type, count)
SELECT t.media_type, COALESCE(w.n, 0)::bigint
FROM (VALUES ('movie'), ('tv')) AS t(media_type)
LEFT JOIN (
 SELECT media_type, count(*)::bigint AS n
 FROM aiosources.aio_works
 WHERE media_type IN ('movie', 'tv')
 GROUP BY media_type
) w USING (media_type);

CREATE OR REPLACE FUNCTION aiosources.aio_video_counts_insert() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 rec RECORD;
BEGIN
 FOR rec IN
  SELECT media_type, count(*)::bigint AS n
  FROM new_rows
  WHERE media_type IN ('movie', 'tv')
  GROUP BY media_type
  ORDER BY media_type
 LOOP
  UPDATE aiosources.aio_video_counts SET count = count + rec.n WHERE media_type = rec.media_type;
 END LOOP;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.aio_video_counts_delete() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 rec RECORD;
BEGIN
 FOR rec IN
  SELECT media_type, count(*)::bigint AS n
  FROM old_rows
  WHERE media_type IN ('movie', 'tv')
  GROUP BY media_type
  ORDER BY media_type
 LOOP
  UPDATE aiosources.aio_video_counts SET count = count - rec.n WHERE media_type = rec.media_type;
 END LOOP;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.aio_video_counts_retype() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 movie_delta INTEGER := 0;
 tv_delta INTEGER := 0;
BEGIN
 IF OLD.media_type = 'movie' THEN movie_delta := movie_delta - 1; END IF;
 IF NEW.media_type = 'movie' THEN movie_delta := movie_delta + 1; END IF;
 IF OLD.media_type = 'tv' THEN tv_delta := tv_delta - 1; END IF;
 IF NEW.media_type = 'tv' THEN tv_delta := tv_delta + 1; END IF;
 IF movie_delta <> 0 THEN
  UPDATE aiosources.aio_video_counts SET count = count + movie_delta WHERE media_type = 'movie';
 END IF;
 IF tv_delta <> 0 THEN
  UPDATE aiosources.aio_video_counts SET count = count + tv_delta WHERE media_type = 'tv';
 END IF;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.aio_video_counts_truncate() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
BEGIN
 UPDATE aiosources.aio_video_counts SET count = 0 WHERE count <> 0;
 RETURN NULL;
END;
$$;

DROP TRIGGER IF EXISTS aio_video_counts_insert ON aiosources.aio_works;
DROP TRIGGER IF EXISTS aio_video_counts_delete ON aiosources.aio_works;
DROP TRIGGER IF EXISTS aio_video_counts_retype ON aiosources.aio_works;
DROP TRIGGER IF EXISTS aio_video_counts_truncate ON aiosources.aio_works;
CREATE TRIGGER aio_video_counts_insert
 AFTER INSERT ON aiosources.aio_works
 REFERENCING NEW TABLE AS new_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.aio_video_counts_insert();
CREATE TRIGGER aio_video_counts_delete
 AFTER DELETE ON aiosources.aio_works
 REFERENCING OLD TABLE AS old_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.aio_video_counts_delete();
CREATE TRIGGER aio_video_counts_retype
 AFTER UPDATE OF media_type ON aiosources.aio_works
 FOR EACH ROW
 WHEN ((OLD.media_type IN ('movie', 'tv') OR NEW.media_type IN ('movie', 'tv'))
       AND OLD.media_type IS DISTINCT FROM NEW.media_type)
 EXECUTE FUNCTION aiosources.aio_video_counts_retype();
CREATE TRIGGER aio_video_counts_truncate
 AFTER TRUNCATE ON aiosources.aio_works
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.aio_video_counts_truncate();

CREATE TABLE IF NOT EXISTS aiosources.ol_change_job_counts (
 singleton BOOLEAN PRIMARY KEY DEFAULT true CHECK (singleton),
 count BIGINT NOT NULL DEFAULT 0 CHECK (count >= 0)
);
INSERT INTO aiosources.ol_change_job_counts(singleton, count)
VALUES (true, (SELECT count(*)::bigint FROM aiosources.ol_change_jobs))
ON CONFLICT (singleton) DO UPDATE SET count = EXCLUDED.count;

CREATE OR REPLACE FUNCTION aiosources.ol_change_job_counts_insert() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 delta BIGINT;
BEGIN
 SELECT count(*)::bigint INTO delta FROM new_rows;
 IF delta > 0 THEN
  UPDATE aiosources.ol_change_job_counts SET count = count + delta WHERE singleton;
 END IF;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.ol_change_job_counts_delete() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 delta BIGINT;
BEGIN
 SELECT count(*)::bigint INTO delta FROM old_rows;
 IF delta > 0 THEN
  UPDATE aiosources.ol_change_job_counts SET count = count - delta WHERE singleton;
 END IF;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.ol_change_job_counts_truncate() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
BEGIN
 UPDATE aiosources.ol_change_job_counts SET count = 0 WHERE singleton AND count <> 0;
 RETURN NULL;
END;
$$;

DROP TRIGGER IF EXISTS ol_change_job_counts_insert ON aiosources.ol_change_jobs;
DROP TRIGGER IF EXISTS ol_change_job_counts_delete ON aiosources.ol_change_jobs;
DROP TRIGGER IF EXISTS ol_change_job_counts_truncate ON aiosources.ol_change_jobs;
CREATE TRIGGER ol_change_job_counts_insert
 AFTER INSERT ON aiosources.ol_change_jobs
 REFERENCING NEW TABLE AS new_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.ol_change_job_counts_insert();
CREATE TRIGGER ol_change_job_counts_delete
 AFTER DELETE ON aiosources.ol_change_jobs
 REFERENCING OLD TABLE AS old_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.ol_change_job_counts_delete();
CREATE TRIGGER ol_change_job_counts_truncate
 AFTER TRUNCATE ON aiosources.ol_change_jobs
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.ol_change_job_counts_truncate();

CREATE TABLE IF NOT EXISTS aiosources.aio_correspondence_counts (
 kind TEXT PRIMARY KEY CHECK (kind IN ('groups', 'queue')),
 groups BIGINT NOT NULL DEFAULT 0 CHECK (groups >= 0),
 members BIGINT NOT NULL DEFAULT 0 CHECK (members >= 0),
 enriched BIGINT NOT NULL DEFAULT 0 CHECK (enriched >= 0),
 pending BIGINT NOT NULL DEFAULT 0 CHECK (pending >= 0)
);
TRUNCATE aiosources.aio_correspondence_counts;
INSERT INTO aiosources.aio_correspondence_counts(kind, groups, members, enriched, pending)
SELECT 'groups', count(*)::bigint, COALESCE(sum(member_count), 0)::bigint, COALESCE(sum(enriched_count), 0)::bigint, 0
FROM aiosources.aio_release_groups
UNION ALL
SELECT 'queue', 0, 0, 0, count(*)::bigint
FROM aiosources.aio_release_correspondence_queue;

CREATE OR REPLACE FUNCTION aiosources.aio_correspondence_groups_insert() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 g_delta BIGINT;
 m_delta BIGINT;
 e_delta BIGINT;
BEGIN
 SELECT count(*)::bigint, COALESCE(sum(member_count), 0)::bigint, COALESCE(sum(enriched_count), 0)::bigint
 INTO g_delta, m_delta, e_delta
 FROM new_rows;
 IF g_delta > 0 THEN
  UPDATE aiosources.aio_correspondence_counts
  SET groups = groups + g_delta, members = members + m_delta, enriched = enriched + e_delta
  WHERE kind = 'groups';
 END IF;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.aio_correspondence_groups_delete() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 g_delta BIGINT;
 m_delta BIGINT;
 e_delta BIGINT;
BEGIN
 SELECT count(*)::bigint, COALESCE(sum(member_count), 0)::bigint, COALESCE(sum(enriched_count), 0)::bigint
 INTO g_delta, m_delta, e_delta
 FROM old_rows;
 IF g_delta > 0 THEN
  UPDATE aiosources.aio_correspondence_counts
  SET groups = groups - g_delta, members = members - m_delta, enriched = enriched - e_delta
  WHERE kind = 'groups';
 END IF;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.aio_correspondence_groups_update() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
BEGIN
 UPDATE aiosources.aio_correspondence_counts
 SET members = members + (NEW.member_count - OLD.member_count),
     enriched = enriched + (NEW.enriched_count - OLD.enriched_count)
 WHERE kind = 'groups';
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.aio_correspondence_groups_truncate() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
BEGIN
 UPDATE aiosources.aio_correspondence_counts
 SET groups = 0, members = 0, enriched = 0
 WHERE kind = 'groups' AND (groups <> 0 OR members <> 0 OR enriched <> 0);
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.aio_correspondence_queue_insert() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 delta BIGINT;
BEGIN
 SELECT count(*)::bigint INTO delta FROM new_rows;
 IF delta > 0 THEN
  UPDATE aiosources.aio_correspondence_counts SET pending = pending + delta WHERE kind = 'queue';
 END IF;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.aio_correspondence_queue_delete() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
DECLARE
 delta BIGINT;
BEGIN
 SELECT count(*)::bigint INTO delta FROM old_rows;
 IF delta > 0 THEN
  UPDATE aiosources.aio_correspondence_counts SET pending = pending - delta WHERE kind = 'queue';
 END IF;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.aio_correspondence_queue_truncate() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
BEGIN
 UPDATE aiosources.aio_correspondence_counts SET pending = 0 WHERE kind = 'queue' AND pending <> 0;
 RETURN NULL;
END;
$$;

DROP TRIGGER IF EXISTS aio_correspondence_groups_insert ON aiosources.aio_release_groups;
DROP TRIGGER IF EXISTS aio_correspondence_groups_delete ON aiosources.aio_release_groups;
DROP TRIGGER IF EXISTS aio_correspondence_groups_update ON aiosources.aio_release_groups;
DROP TRIGGER IF EXISTS aio_correspondence_groups_truncate ON aiosources.aio_release_groups;
CREATE TRIGGER aio_correspondence_groups_insert
 AFTER INSERT ON aiosources.aio_release_groups
 REFERENCING NEW TABLE AS new_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.aio_correspondence_groups_insert();
CREATE TRIGGER aio_correspondence_groups_delete
 AFTER DELETE ON aiosources.aio_release_groups
 REFERENCING OLD TABLE AS old_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.aio_correspondence_groups_delete();
CREATE TRIGGER aio_correspondence_groups_update
 AFTER UPDATE OF member_count, enriched_count ON aiosources.aio_release_groups
 FOR EACH ROW
 WHEN (OLD.member_count IS DISTINCT FROM NEW.member_count OR OLD.enriched_count IS DISTINCT FROM NEW.enriched_count)
 EXECUTE FUNCTION aiosources.aio_correspondence_groups_update();
CREATE TRIGGER aio_correspondence_groups_truncate
 AFTER TRUNCATE ON aiosources.aio_release_groups
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.aio_correspondence_groups_truncate();

DROP TRIGGER IF EXISTS aio_correspondence_queue_insert ON aiosources.aio_release_correspondence_queue;
DROP TRIGGER IF EXISTS aio_correspondence_queue_delete ON aiosources.aio_release_correspondence_queue;
DROP TRIGGER IF EXISTS aio_correspondence_queue_truncate ON aiosources.aio_release_correspondence_queue;
CREATE TRIGGER aio_correspondence_queue_insert
 AFTER INSERT ON aiosources.aio_release_correspondence_queue
 REFERENCING NEW TABLE AS new_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.aio_correspondence_queue_insert();
CREATE TRIGGER aio_correspondence_queue_delete
 AFTER DELETE ON aiosources.aio_release_correspondence_queue
 REFERENCING OLD TABLE AS old_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.aio_correspondence_queue_delete();
CREATE TRIGGER aio_correspondence_queue_truncate
 AFTER TRUNCATE ON aiosources.aio_release_correspondence_queue
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.aio_correspondence_queue_truncate();

CREATE TABLE IF NOT EXISTS aiosources.decision_epochs (
 txid xid8 PRIMARY KEY,
 id BIGINT GENERATED ALWAYS AS IDENTITY
);

CREATE OR REPLACE FUNCTION aiosources.touch_decision_epoch() RETURNS void
 LANGUAGE plpgsql
 AS $$
DECLARE
 cur text := pg_current_xact_id()::text;
BEGIN
 IF pg_catalog.current_setting('aiosources.decision_epoch_tx', true) IS DISTINCT FROM cur THEN
  INSERT INTO aiosources.decision_epochs(txid) VALUES (pg_current_xact_id()) ON CONFLICT DO NOTHING;
  PERFORM pg_catalog.set_config('aiosources.decision_epoch_tx', cur, true);
 END IF;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.decision_epoch_insert() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
BEGIN
 IF EXISTS (SELECT 1 FROM new_rows LIMIT 1) THEN
  PERFORM aiosources.touch_decision_epoch();
 END IF;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.decision_epoch_delete() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
BEGIN
 IF EXISTS (SELECT 1 FROM old_rows LIMIT 1) THEN
  PERFORM aiosources.touch_decision_epoch();
 END IF;
 RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION aiosources.decision_epoch_change() RETURNS trigger
 LANGUAGE plpgsql
 AS $$
BEGIN
 PERFORM aiosources.touch_decision_epoch();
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
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_insert();
CREATE TRIGGER decision_epoch_torrents_delete
 AFTER DELETE ON aiosources.torrents
 REFERENCING OLD TABLE AS old_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_delete();
CREATE TRIGGER decision_epoch_torrents_update
 AFTER UPDATE OF provider_id, source_id, fields ON aiosources.torrents
 FOR EACH ROW
 WHEN (OLD.provider_id IS DISTINCT FROM NEW.provider_id
       OR OLD.source_id IS DISTINCT FROM NEW.source_id
       OR OLD.fields_fingerprint IS DISTINCT FROM NEW.fields_fingerprint)
 EXECUTE FUNCTION aiosources.decision_epoch_change();
CREATE TRIGGER decision_epoch_torrents_truncate
 AFTER TRUNCATE ON aiosources.torrents
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_change();

DROP TRIGGER IF EXISTS decision_epoch_matches_insert ON aiosources.aio_matches;
DROP TRIGGER IF EXISTS decision_epoch_matches_delete ON aiosources.aio_matches;
DROP TRIGGER IF EXISTS decision_epoch_matches_update ON aiosources.aio_matches;
DROP TRIGGER IF EXISTS decision_epoch_matches_truncate ON aiosources.aio_matches;
CREATE TRIGGER decision_epoch_matches_insert
 AFTER INSERT ON aiosources.aio_matches
 REFERENCING NEW TABLE AS new_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_insert();
CREATE TRIGGER decision_epoch_matches_delete
 AFTER DELETE ON aiosources.aio_matches
 REFERENCING OLD TABLE AS old_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_delete();
CREATE TRIGGER decision_epoch_matches_update
 AFTER UPDATE OF provider_id, source_id, fingerprint, status, work_id, revision ON aiosources.aio_matches
 FOR EACH ROW
 WHEN (OLD.provider_id IS DISTINCT FROM NEW.provider_id
       OR OLD.source_id IS DISTINCT FROM NEW.source_id
       OR OLD.fingerprint IS DISTINCT FROM NEW.fingerprint
       OR OLD.status IS DISTINCT FROM NEW.status
       OR OLD.work_id IS DISTINCT FROM NEW.work_id
       OR OLD.revision IS DISTINCT FROM NEW.revision)
 EXECUTE FUNCTION aiosources.decision_epoch_change();
CREATE TRIGGER decision_epoch_matches_truncate
 AFTER TRUNCATE ON aiosources.aio_matches
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_change();

DROP TRIGGER IF EXISTS decision_epoch_queue_insert ON aiosources.aio_match_queue;
DROP TRIGGER IF EXISTS decision_epoch_queue_delete ON aiosources.aio_match_queue;
DROP TRIGGER IF EXISTS decision_epoch_queue_update ON aiosources.aio_match_queue;
DROP TRIGGER IF EXISTS decision_epoch_queue_truncate ON aiosources.aio_match_queue;
CREATE TRIGGER decision_epoch_queue_insert
 AFTER INSERT ON aiosources.aio_match_queue
 REFERENCING NEW TABLE AS new_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_insert();
CREATE TRIGGER decision_epoch_queue_delete
 AFTER DELETE ON aiosources.aio_match_queue
 REFERENCING OLD TABLE AS old_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_delete();
CREATE TRIGGER decision_epoch_queue_update
 AFTER UPDATE OF provider_id, source_id ON aiosources.aio_match_queue
 FOR EACH ROW
 WHEN (OLD.provider_id IS DISTINCT FROM NEW.provider_id
       OR OLD.source_id IS DISTINCT FROM NEW.source_id)
 EXECUTE FUNCTION aiosources.decision_epoch_change();
CREATE TRIGGER decision_epoch_queue_truncate
 AFTER TRUNCATE ON aiosources.aio_match_queue
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_change();

DROP TRIGGER IF EXISTS decision_epoch_works_delete ON aiosources.aio_works;
DROP TRIGGER IF EXISTS decision_epoch_works_update ON aiosources.aio_works;
DROP TRIGGER IF EXISTS decision_epoch_works_truncate ON aiosources.aio_works;
CREATE TRIGGER decision_epoch_works_delete
 AFTER DELETE ON aiosources.aio_works
 REFERENCING OLD TABLE AS old_rows
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_delete();
CREATE TRIGGER decision_epoch_works_update
 AFTER UPDATE OF revision, media_type ON aiosources.aio_works
 FOR EACH ROW
 WHEN (OLD.revision IS DISTINCT FROM NEW.revision
       OR OLD.media_type IS DISTINCT FROM NEW.media_type)
 EXECUTE FUNCTION aiosources.decision_epoch_change();
CREATE TRIGGER decision_epoch_works_truncate
 AFTER TRUNCATE ON aiosources.aio_works
 FOR EACH STATEMENT EXECUTE FUNCTION aiosources.decision_epoch_change();
`
