-- Automatic seeder checks are now off by default. Saving any other setting also
-- stored the former default, so an enabled value does not show a choice.
UPDATE aiosources.settings SET value = jsonb_set(jsonb_set(value::jsonb, '{auto_seeders}', 'false'),
 '{revision}', to_jsonb((value::jsonb->>'revision')::bigint + 1))::text
WHERE key = 'aiosources.config.v2' AND value::jsonb->'auto_seeders' = 'true'::jsonb;
