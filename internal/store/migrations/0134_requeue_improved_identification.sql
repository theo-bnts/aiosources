-- Release names have more readings now. Decide again every record without a
-- work, and the matches that had the weakest evidence. Queued records leave the
-- search results until their turn, so the other matches stay published.
INSERT INTO aiosources.aio_match_queue(provider_id,source_id)
SELECT m.provider_id,m.source_id
FROM aiosources.aio_matches m JOIN aiosources.torrents t USING(provider_id,source_id)
WHERE (m.status<>'matched' OR m.media_hint='software'
    OR (m.media_hint='music' AND m.reason IN ('exact artist and album','similar album title with artist')))
  AND NOT EXISTS (SELECT 1 FROM aiosources.aio_match_reviews r
    WHERE r.provider_id=m.provider_id AND r.source_id=m.source_id AND r.active)
ON CONFLICT DO NOTHING;
