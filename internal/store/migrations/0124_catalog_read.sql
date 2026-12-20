
DROP INDEX IF EXISTS aiosources.torrents_torznab_recent;
CREATE INDEX torrents_torznab_recent ON aiosources.torrents (COALESCE(search_published_at, first_seen_at) DESC, provider_id, source_id)
 INCLUDE (fields_fingerprint,search_info_hash)
 WHERE length(search_info_hash)=40 AND jsonb_typeof(fields->'title')='string' AND fields->>'title'<>''
 AND (search_size IS NULL OR search_size BETWEEN 0 AND 9223372036854775807);

CREATE OR REPLACE FUNCTION aiosources.torrent_search_text(provider text, source text, fields jsonb) RETURNS text
 LANGUAGE plpgsql IMMUTABLE STRICT PARALLEL SAFE AS $$
DECLARE
 document text;
 encoded bytea;
BEGIN
 document := left(provider,128) || ' ' || left(source,4096) || ' ' ||
  left(COALESCE(fields->>'info_hash',''),64) || ' ' ||
  CASE WHEN jsonb_typeof(fields->'title')='string' THEN left(fields->>'title',131072) ELSE '' END;
 IF octet_length(document)<=131072 AND getdatabaseencoding()='UTF8' THEN
  RETURN document;
 END IF;
 encoded := substring(convert_to(document,'UTF8') FROM 1 FOR 131072);
 LOOP
  BEGIN
   RETURN convert_from(encoded,'UTF8');
  EXCEPTION WHEN character_not_in_repertoire THEN
   encoded := substring(encoded FROM 1 FOR octet_length(encoded)-1);
  END;
 END LOOP;
END;
$$;
