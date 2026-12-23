package catalog

import "math"

// CurrentEpisodeReviewsSQL lists the numbers corrected by hand that still apply:
// a correction stops counting once its source describes the torrent differently.
const CurrentEpisodeReviewsSQL = `SELECT r.provider_id,r.source_id,r.season,r.episode
  FROM aiosources.aio_match_reviews r
  JOIN aiosources.torrents reviewed USING(provider_id,source_id)
  WHERE r.active AND r.override_episode AND r.evidence_fingerprint=md5(aiosources.aio_review_evidence(reviewed.fields)::text)`

func TVEpisodeKeySQL(revAlias, ekAlias string) string {
	return `CASE
   WHEN ` + revAlias + `.provider_id IS NOT NULL THEN
    CASE
     WHEN ` + revAlias + `.season IS NOT NULL AND ` + revAlias + `.episode IS NOT NULL THEN 'e:' || ` + revAlias + `.season::text || ':' || ` + revAlias + `.episode::text
     WHEN ` + revAlias + `.season IS NOT NULL THEN 's:' || ` + revAlias + `.season::text
     ELSE ''
    END
   ELSE COALESCE(` + ekAlias + `.episode_key,'')
  END`
}

func TVActivityScoreSQL(mediaTypeCol, torrentsCol, epTorrentsCol, epCountCol, seasonCountCol string) string {
	return `CASE
   WHEN ` + mediaTypeCol + `<>'tv' THEN ` + torrentsCol + `::double precision
   WHEN ` + epCountCol + `>0 AND ` + epCountCol + `>=` + seasonCountCol + ` THEN
    ` + torrentsCol + `::double precision / ` + epCountCol + `::double precision
   WHEN ` + seasonCountCol + `>0 AND ` + epCountCol + `>0 THEN
    GREATEST(
     ` + epTorrentsCol + `::double precision / ` + epCountCol + `::double precision,
     ` + torrentsCol + `::double precision / ` + seasonCountCol + `::double precision
    )
   WHEN ` + seasonCountCol + `>0 THEN
    ` + torrentsCol + `::double precision / ` + seasonCountCol + `::double precision
   ELSE ` + torrentsCol + `::double precision
  END`
}

func TVActivityUnitSQL(mediaTypeCol, epTorrentsCol, epCountCol, torrentsCol, seasonCountCol string) string {
	return `CASE
   WHEN ` + mediaTypeCol + `<>'tv' THEN ''
   WHEN ` + epCountCol + `>0 AND ` + epCountCol + `>=` + seasonCountCol + ` THEN 'episode'
   WHEN ` + seasonCountCol + `>0 AND ` + epCountCol + `>0 THEN
    CASE
     WHEN ` + epTorrentsCol + `::double precision / ` + epCountCol + `::double precision >= ` + torrentsCol + `::double precision / ` + seasonCountCol + `::double precision THEN 'episode'
     ELSE 'season'
    END
   WHEN ` + seasonCountCol + `>0 THEN 'season'
   ELSE ''
  END`
}

func RoundTVActivityRate(unit string, score float64, epCount, seasonCount int64) (perEpisode, perSeason float64) {
	rounded := math.Round(score*100) / 100
	switch unit {
	case "episode":
		if epCount > 0 {
			return rounded, 0
		}
	case "season":
		if seasonCount > 1 {
			return 0, rounded
		}
	}
	return 0, 0
}

func computeTVActivityRates(mediaType string, torrents, epTorrents, epCount, seasonCount int64) (perEpisode, perSeason float64) {
	if mediaType != "tv" || torrents <= 0 {
		return 0, 0
	}
	var score float64
	var unit string
	switch {
	case epCount > 0 && epCount >= seasonCount:
		score = float64(torrents) / float64(epCount)
		unit = "episode"
	case seasonCount > 0 && epCount > 0:
		epRate := float64(epTorrents) / float64(epCount)
		seasonRate := float64(torrents) / float64(seasonCount)
		if epRate >= seasonRate {
			score = epRate
			unit = "episode"
		} else {
			score = seasonRate
			unit = "season"
		}
	case seasonCount > 0:
		score = float64(torrents) / float64(seasonCount)
		unit = "season"
	default:
		return 0, 0
	}
	return RoundTVActivityRate(unit, score, epCount, seasonCount)
}
