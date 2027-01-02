-- Uncached results are now only checked again on a request, so the setting of the
-- automatic rechecks goes away. It also controlled the early refresh of cached
-- results, which has its own setting: a share of their validity. An instance that
-- turned both off keeps that refresh off, because a cached result expires before
-- 100 percent. Uncached results always last for a share of the release age, so the
-- fixed time and the choice between the two go away as well.
UPDATE aiosources.settings SET value = jsonb_set(CASE WHEN value::jsonb->'auto_cache' = 'false'::jsonb
   THEN jsonb_set(value::jsonb, '{refresh_percent}', '100') ELSE value::jsonb END
   - '{auto_cache,uncached_mode,uncached_minutes}'::text[],
 '{revision}', to_jsonb((value::jsonb->>'revision')::bigint + 1))::text
WHERE key = 'aiosources.config.v2' AND value::jsonb ?| '{auto_cache,uncached_mode,uncached_minutes}'::text[];
