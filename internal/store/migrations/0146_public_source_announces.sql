-- The announce URL of a public source now serves its seeder checks. Until 2.7.0
-- a source that became public only kept its former private URL, without using it.
-- Remove that selection, so that its passkey is never used without a new choice.
-- The secret itself stays available.
UPDATE aiosources.settings SET value = jsonb_set(jsonb_set(value::jsonb, '{trackers}',
  (SELECT jsonb_object_agg(source.id, CASE WHEN (source.tracker->>'private')::boolean THEN source.tracker
    ELSE source.tracker - 'announce_secret' - 'announce' - 'passkey_secret' END)
   FROM jsonb_each(value::jsonb->'trackers') AS source(id, tracker))),
 '{revision}', to_jsonb((value::jsonb->>'revision')::bigint + 1))::text
WHERE key = 'aiosources.config.v2'
 AND jsonb_path_exists(value::jsonb, '$.trackers.* ? (!(@.private == true) && (@.announce_secret != "" || @.announce != "" || @.passkey_secret != ""))');
