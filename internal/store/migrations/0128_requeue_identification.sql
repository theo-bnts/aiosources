
INSERT INTO aiosources.aio_match_queue(provider_id,source_id)
SELECT m.provider_id,m.source_id
FROM aiosources.aio_matches m JOIN aiosources.torrents t USING(provider_id,source_id)
CROSS JOIN LATERAL (SELECT coalesce(t.fields->>'title',t.fields->>'name','') AS title) src
WHERE m.status='unmatched'
  AND NOT EXISTS (SELECT 1 FROM aiosources.aio_match_reviews r
    WHERE r.provider_id=m.provider_id AND r.source_id=m.source_id AND r.active)
  AND (m.reason IN ('source ID conflict','music information not ready','software information not ready','book information not ready')
    OR src.title ~ '[ÃÂâ]'
    OR (m.media_hint='' AND lower(coalesce(t.fields->>'media_type',t.fields->>'type')) IN ('music','audio','album','mp3','flac','lossless'))
    OR (m.media_hint='music' AND (src.title ~ '[._](19|20)[0-9]{2}[._]|[[:space:]][–—-][[:space:]]'
      OR t.fields ?| ARRAY['media_type','type','artist']))
    OR (m.media_hint='game' AND src.title ~* '(chd|cso|rvz|wbfs)$|\[win ')
    OR (m.media_hint='software' AND src.title ~ '^\s*[\[(]')
    OR (m.media_hint='book' AND (m.book_kind='audiobook' OR src.title ~* '(18|19|20|21)[0-9]{2}[ ._]+epub|k(bps|b/s)')))
ON CONFLICT DO NOTHING;
