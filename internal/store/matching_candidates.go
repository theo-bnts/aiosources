package store

import "github.com/theo-bnts/aiosources/internal/store/internal/metadata"

const aioCandidatesQuery = `WITH candidate_ids AS (
 SELECT id FROM aiosources.aio_works WHERE $2<>'' AND tmdb_id=$2
 UNION SELECT id FROM aiosources.aio_works WHERE $3<>'' AND imdb_id<>'' AND imdb_id=$3
 UNION SELECT id FROM aiosources.aio_works WHERE $4<>'' AND tvdb_id<>'' AND tvdb_id=$4
 UNION SELECT work_id FROM aiosources.aio_titles WHERE normalized=$1
 UNION SELECT work_id FROM aiosources.aio_titles WHERE normalized=ANY($10::text[])
 UNION SELECT work_id FROM aiosources.aio_titles WHERE NOT $9::boolean AND normalized OPERATOR(public.%) $1 AND public.similarity(normalized,$1)>=0.5
) SELECT ` + metadata.WorkColumns + ` FROM candidate_ids c JOIN aiosources.aio_works w ON w.id=c.id
WHERE NOT w.adult AND w.media_type IN ('movie','tv') AND ($5='' OR w.media_type=$5) AND ($6::int IS NULL OR $6=ANY(w.years)
OR (w.media_type='tv' AND EXISTS(SELECT 1 FROM aiosources.aio_seasons s WHERE s.work_id=w.id AND s.season=ANY($7::int[]) AND s.year=$6))
OR (w.media_type='tv' AND EXISTS(SELECT 1 FROM aiosources.aio_episodes e WHERE e.work_id=w.id AND e.season=ANY($7::int[]) AND e.year=$6 AND ($8::int IS NULL OR (cardinality($7::int[])=1 AND e.episode=$8)))))
ORDER BY w.id LIMIT 101`
