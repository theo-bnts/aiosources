package store

// Only instance settings used five seconds as the default. Connection filters
// inherit with zero, so an explicit five there is a user override.
const timeoutDefaultsSchema = `
WITH changes AS (
 SELECT jsonb_object_agg(d.key, d.value) AS patch
 FROM aiosources.runtime_settings r
 CROSS JOIN jsonb_each('{"stremio_seconds":25,"torznab_seconds":25,"catalog_seconds":25}'::jsonb) d
 WHERE r.section='connections' AND r.values->d.key='5'::jsonb
)
UPDATE aiosources.runtime_settings
 SET values=values || changes.patch, revision=revision+1
 FROM changes WHERE section='connections' AND changes.patch IS NOT NULL;

WITH config AS MATERIALIZED (
 SELECT key, value::jsonb AS data FROM aiosources.settings WHERE key='aiosource.config.v2'
)
UPDATE aiosources.settings s
 SET value=(config.data || jsonb_build_object(
   'response_seconds',20,'revision',COALESCE((config.data->>'revision')::bigint,1)+1))::text
 FROM config WHERE s.key=config.key AND config.data->'response_seconds'='5'::jsonb;
`
