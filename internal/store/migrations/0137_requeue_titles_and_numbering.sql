-- Release names lose the letters that have no accent to drop ("Biały" becomes
-- "Bialy"). Store that spelling as another alias of the works that need it.
INSERT INTO aiosources.aio_titles(work_id,title,normalized)
SELECT DISTINCT ON (work_id,plain) work_id,plain_title,plain
FROM (
  SELECT work_id,title,
    replace(replace(replace(replace(replace(replace(replace(replace(translate(title,'łŁøØđĐðÐı','lLoOdDdDi'),
      'œ','oe'),'Œ','Oe'),'æ','ae'),'Æ','Ae'),'ß','ss'),'ẞ','SS'),'þ','th'),'Þ','Th') AS plain_title,
    replace(replace(replace(replace(translate(normalized,'łøđðı','loddi'),'œ','oe'),'æ','ae'),'ß','ss'),'þ','th') AS plain
  FROM aiosources.aio_titles WHERE normalized ~ '[łøđðıœæßþ]'
) letters
WHERE NOT EXISTS (SELECT 1 FROM aiosources.aio_titles known WHERE known.work_id=letters.work_id AND known.normalized=letters.plain)
ORDER BY work_id,plain,title
ON CONFLICT DO NOTHING;

-- Decide again every record without a work, albums linked to a book, and videos
-- whose year or last parentheses may have pointed at another work. Queued
-- records leave the search results until their turn, so the others stay.
INSERT INTO aiosources.aio_match_queue(provider_id,source_id)
SELECT m.provider_id,m.source_id
FROM aiosources.aio_matches m JOIN aiosources.torrents t USING(provider_id,source_id)
LEFT JOIN aiosources.aio_works w ON w.id=m.work_id
WHERE (m.status<>'matched'
    OR (w.media_type='book' AND t.search_categories && aiosources.torrent_categories('{"categories":["3000","3010","3020","3040","3050","3060"]}'))
    OR (w.media_type='tv' AND t.fields->>'title' ~ '\m(19|20)[0-9]{2}\M')
    OR (w.media_type IN ('movie','tv') AND t.fields->>'title' ~ '\([^()]+\)\s*$' AND t.fields->>'title' !~ '\((19|20)[0-9]{2}\)\s*$'))
  AND NOT EXISTS (SELECT 1 FROM aiosources.aio_match_reviews r
    WHERE r.provider_id=m.provider_id AND r.source_id=m.source_id AND r.active)
ON CONFLICT DO NOTHING;
