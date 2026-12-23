-- Same rules as model.NormalizeTitle, which prepares the searched text: marks go
-- away and compatibility forms are unified, so "Dumontiere" finds "Dumontière".
CREATE OR REPLACE FUNCTION aiosources.music_term_norm(input text) RETURNS text
    LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
    AS $$
 SELECT btrim(regexp_replace(regexp_replace(normalize(lower(input), NFKD), '[\u0300-\u036F\u3099\u309A]', '', 'g'), '[^[:alnum:]]+', ' ', 'g'));
$$;
