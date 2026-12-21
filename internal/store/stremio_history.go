package store

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/statistics"
)

const stremioResultLimit = 1000

var stremioResourceRE = regexp.MustCompile(`^(imdb:tt[0-9]+|tmdb:[0-9]+|tvdb:[0-9]+|mal:[0-9]+|kitsu:[0-9]+|anilist:[0-9]+)(:[0-9]+){0,2}$`)

func truncateRunes(s string, maxRunes int) string {
	if len(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func (s *Store) RecordStremioRequest(ctx context.Context, item model.StremioRequest) error {
	if item.Origin == "" {
		item.Origin = "private"
	}
	if item.Kind == "" {
		item.Kind = "stream"
	}
	if !statistics.ValidStremioOrigin(item.Origin) || !statistics.ValidStremioKind(item.Kind) {
		return model.ErrInvalid
	}
	if item.Service != "" && (item.Kind != "playback" || !model.IsDebridService(item.Service)) {
		return model.ErrInvalid
	}
	if len(item.Calls) > 32 {
		item.Calls = item.Calls[:32]
	}
	if item.Calls == nil {
		item.Calls = []model.ProviderCall{}
	}
	for _, call := range item.Calls {
		if !call.Valid() {
			return model.ErrInvalid
		}
	}
	if !stremioResourceRE.MatchString(item.Resource) && item.Resource != "Invalid resource" && !(item.Kind == "manifest" && item.Resource == "Manifest") {
		return model.ErrInvalid
	}
	if len(item.Resource) > 160 || item.DurationMS < 0 || item.LanguageExcluded < 0 || item.Matched < 0 || item.Eligible < 0 || item.InvalidHash < 0 || item.WrongEpisode < 0 || item.PrivateUnavailable < 0 || item.FileUnavailable < 0 || item.Returned < 0 ||
		(item.MediaType != "movie" && item.MediaType != "series" && item.MediaType != "anime" && item.MediaType != "invalid") ||
		!statistics.ValidStremioOutcome(item.Outcome) {
		return model.ErrInvalid
	}
	if len(item.Results) > stremioResultLimit {
		item.Results = item.Results[:stremioResultLimit]
		item.Truncated = true
	}
	if item.Results == nil {
		item.Results = []model.StremioResult{}
	}
	for i := range item.Results {
		result := &item.Results[i]
		// Some adapters use a URL as their native identity. Keep the display
		// summary, without copying that URL into request history.
		if strings.Contains(result.SourceID, "://") || strings.HasPrefix(result.SourceID, "magnet:") {
			result.SourceID = ""
		}
		if (result.Service != "direct" && !model.IsDebridService(result.Service)) || (result.Cache != "direct" && result.Cache != "cached" && result.Cache != "download" && result.Cache != "unknown") || result.Size < 0 {
			return model.ErrInvalid
		}
		result.Title = truncateRunes(result.Title, 1024)
		result.Filename = truncateRunes(result.Filename, 1024)
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = time.Now()
	}
	retention, err := s.Retention.StorageRetentionCached(ctx)
	if err != nil {
		return err
	}
	days := retention.Days["requests"]
	if days < 0 {
		days, err = s.Runtime.RuntimeValue(ctx, "history", "days")
		if err != nil {
			return err
		}
	}
	requestLimit := retention.RequestLimit
	requestResults := retention.RequestResults
	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	if !requestResults && len(item.Results) > 0 {
		item.Results = []model.StremioResult{}
		item.Truncated = true
	}
	encoded, err := json.Marshal(struct {
		model.StremioRequest
		Results []model.StremioResult `json:"results"`
		Calls   []model.ProviderCall  `json:"calls"`
	}{item, item.Results, item.Calls})
	if err != nil {
		return model.ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin Stremio history", err)
	}
	defer postgres.Rollback(tx)
	_, err = tx.Exec(ctx, `INSERT INTO aiosources.stremio_requests(created_at,media_type,resource,duration_ms,outcome,matched,eligible,invalid_hash,wrong_episode,private_unavailable,file_unavailable,returned,truncated,results,origin,kind,service,calls,language_excluded)
 SELECT created_at,media_type,resource,duration_ms,outcome,matched,eligible,invalid_hash,wrong_episode,private_unavailable,file_unavailable,returned,truncated,results,origin,kind,service,calls,language_excluded
 FROM jsonb_to_record($1::jsonb) AS x(created_at timestamptz,media_type text,resource text,duration_ms bigint,outcome text,matched int,eligible int,invalid_hash int,wrong_episode int,private_unavailable int,file_unavailable int,returned int,truncated boolean,results jsonb,origin text,kind text,service text,calls jsonb,language_excluded int)`, encoded)
	if err != nil {
		return postgres.Wrap("save Stremio request", err)
	}
	// Prune bounded history only when uncontended so concurrent Stremio
	// playback/stream requests never serialize behind a retention DELETE.
	if _, err = tx.Exec(ctx, `WITH guard AS MATERIALIZED (SELECT pg_try_advisory_xact_lock($1) AS locked)
DELETE FROM aiosources.stremio_requests
WHERE (SELECT locked FROM guard)
  AND id IN (SELECT id FROM aiosources.stremio_requests WHERE created_at<$2 OR ($3>0 AND id<=COALESCE((SELECT id FROM aiosources.stremio_requests ORDER BY id DESC OFFSET $3 LIMIT 1),0)) ORDER BY id LIMIT 5000)`, postgres.ProviderLockKey("stremio-history"), cutoff, requestLimit); err != nil {
		return postgres.Wrap("bound Stremio history", err)
	}
	return postgres.Wrap("commit Stremio history", tx.Commit(ctx))
}
