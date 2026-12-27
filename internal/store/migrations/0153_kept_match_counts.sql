-- Since kept matches exist, a queued torrent can start to wait for its
-- identification without a new queue row. The counters missed that change.
DROP TRIGGER decision_epoch_queue_update ON aiosources.aio_match_queue;
CREATE TRIGGER decision_epoch_queue_update
 AFTER UPDATE OF provider_id, source_id, version, kept_version ON aiosources.aio_match_queue
 FOR EACH ROW
 WHEN (OLD.provider_id IS DISTINCT FROM NEW.provider_id
       OR OLD.source_id IS DISTINCT FROM NEW.source_id
       OR (OLD.kept_version<>OLD.version) IS DISTINCT FROM (NEW.kept_version<>NEW.version))
 EXECUTE FUNCTION aiosources.decision_epoch_provider_update();
