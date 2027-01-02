-- Maximum results now limits every list. Cached results only used to ignore it
-- and apply max_cached instead, so that limit takes its place. Torznab checks
-- nothing and no longer has max_cached; Stremio keeps it to end its checks.
UPDATE aiosources.shares
SET stream_preferences = (stream_preferences - 'max_results') ||
  CASE WHEN stream_preferences ? 'max_cached'
   THEN jsonb_build_object('max_results', stream_preferences->'max_cached') ELSE '{}'::jsonb END,
 revision = revision + 1
WHERE format = 'stremio' AND stream_preferences->'cached_only' = 'true'::jsonb
 AND stream_preferences ?| ARRAY['max_results', 'max_cached'];

UPDATE aiosources.shares
SET torznab_preferences = CASE
  WHEN torznab_preferences->'cached_only' IS DISTINCT FROM 'true'::jsonb THEN torznab_preferences - 'max_cached'
  WHEN torznab_preferences ? 'max_cached'
   THEN (torznab_preferences - 'max_cached') || jsonb_build_object('max_results', torznab_preferences->'max_cached')
  ELSE torznab_preferences - 'max_results' END,
 revision = revision + 1
WHERE format = 'torznab' AND (torznab_preferences ? 'max_cached'
 OR torznab_preferences->'cached_only' = 'true'::jsonb AND torznab_preferences ? 'max_results');
