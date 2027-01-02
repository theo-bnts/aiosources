-- Stremio requests can keep checking releases once their response is sent. An
-- instance that turned off automatic availability checks does not start them.
UPDATE aiosources.runtime_settings
SET values = values || jsonb_build_object('extra_checks', CASE WHEN EXISTS(
  SELECT 1 FROM aiosources.settings
  WHERE key = 'aiosources.config.v2' AND value::jsonb->'auto_cache' = 'false'::jsonb) THEN 0 ELSE 50 END),
 revision = revision + 1
WHERE section = 'stremio';
