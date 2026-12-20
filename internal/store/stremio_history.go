package store

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const stremioResultLimit = 1000

var stremioResourceRE = regexp.MustCompile(`^(imdb:tt[0-9]+|tmdb:[0-9]+|tvdb:[0-9]+|mal:[0-9]+|kitsu:[0-9]+|anilist:[0-9]+)(:[0-9]+){0,2}$`)

func validStremioOrigin(value string) bool {
	return value == "private" || value == "public"
}

func validStremioKind(value string) bool {
	return value == "stream" || value == "manifest" || value == "playback"
}

func validStremioOutcome(value string) bool {
	switch value {
	case "results", "empty", "failed", "cancelled", "invalid", "busy", "pending":
		return true
	default:
		return false
	}
}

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
	if !validStremioOrigin(item.Origin) || !validStremioKind(item.Kind) {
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
		!validStremioOutcome(item.Outcome) {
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
	retention, err := s.StorageRetentionCached(ctx)
	if err != nil {
		return err
	}
	days := retention.Days["requests"]
	if days < 0 {
		days, err = s.RuntimeValue(ctx, "history", "days")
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

const stremioSummaryColumns = `id,created_at,media_type,resource,duration_ms,outcome,matched,eligible,invalid_hash,wrong_episode,private_unavailable,file_unavailable,returned,truncated,origin,kind,service,language_excluded`

// Reads and cleanup use the same group override; increasing the default must
// not hide requests that are still retained by an explicit longer policy.
const stremioRetentionDays = `COALESCE(
 NULLIF((SELECT (days->>'requests')::int FROM aiosources.storage_retention_settings WHERE singleton),-1),
 (SELECT (values->>'days')::int FROM aiosources.runtime_settings WHERE section='history'))`

const stremioRetained = `created_at>=now()-make_interval(days=>` + stremioRetentionDays + `)`

func scanStremioRequest(row scanner, detail bool) (model.StremioRequest, error) {
	var item model.StremioRequest
	var results, calls []byte
	fields := []any{&item.ID, &item.CreatedAt, &item.MediaType, &item.Resource, &item.DurationMS, &item.Outcome, &item.Matched, &item.Eligible, &item.InvalidHash, &item.WrongEpisode, &item.PrivateUnavailable, &item.FileUnavailable, &item.Returned, &item.Truncated, &item.Origin, &item.Kind, &item.Service, &item.LanguageExcluded}
	if detail {
		fields = append(fields, &results, &calls)
	}
	if err := row.Scan(fields...); err != nil {
		return item, err
	}
	if detail {
		if err := json.Unmarshal(results, &item.Results); err != nil {
			return item, err
		}
		if err := json.Unmarshal(calls, &item.Calls); err != nil {
			return item, err
		}
	}
	return item, nil
}

func (s *Store) ListStremioRequests(ctx context.Context, opts model.ListOptions) (model.List[model.StremioRequest], error) {
	return s.ListStremioRequestsFiltered(ctx, opts, "", "")
}
func (s *Store) ListStremioRequestsFiltered(ctx context.Context, opts model.ListOptions, origin, kind string) (model.List[model.StremioRequest], error) {
	opts = postgres.PageOptions(opts)
	out := model.List[model.StremioRequest]{Items: []model.StremioRequest{}, Limit: opts.Limit, Offset: opts.Offset}
	if !model.ValidSelection(origin, validStremioOrigin) || !model.ValidSelection(kind, validStremioKind) {
		return out, model.ErrInvalid
	}
	if len(opts.Query) > 160 || !model.ValidSelection(opts.Status, validStremioOutcome) {
		return out, model.ErrInvalid
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, postgres.Wrap("begin Stremio request list", err)
	}
	defer postgres.Rollback(tx)
	const filter = ` WHERE ` + stremioRetained + ` AND ($1='' OR outcome=ANY(string_to_array($1,','))) AND ($2='' OR strpos(lower(resource),lower($2))>0) AND ($3='' OR origin=ANY(string_to_array($3,','))) AND ($4='' OR kind=ANY(string_to_array($4,',')))`
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM aiosources.stremio_requests`+filter, opts.Status, opts.Query, origin, kind).Scan(&out.Total); err != nil {
		return out, postgres.Wrap("count Stremio requests", err)
	}
	rows, err := tx.Query(ctx, `SELECT `+stremioSummaryColumns+` FROM aiosources.stremio_requests`+filter+` ORDER BY created_at DESC,id DESC LIMIT $5 OFFSET $6`, opts.Status, opts.Query, origin, kind, opts.Limit, opts.Offset)
	if err != nil {
		return out, postgres.Wrap("list Stremio requests", err)
	}
	for rows.Next() {
		item, err := scanStremioRequest(rows, false)
		if err != nil {
			rows.Close()
			return out, postgres.Wrap("read Stremio requests", err)
		}
		out.Items = append(out.Items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, postgres.Wrap("read Stremio requests", err)
	}
	return out, postgres.Wrap("finish Stremio request list", tx.Commit(ctx))
}

func (s *Store) StremioRequest(ctx context.Context, id int64) (model.StremioRequest, error) {
	item, err := scanStremioRequest(s.pool.QueryRow(ctx, `SELECT `+stremioSummaryColumns+`,results,calls FROM aiosources.stremio_requests WHERE id=$1 AND `+stremioRetained, id), true)
	if errors.Is(err, pgx.ErrNoRows) {
		return item, model.ErrNotFound
	}
	return item, postgres.Wrap("read Stremio request", err)
}

func (s *Store) StremioStatistics(ctx context.Context) (model.StremioStatistics, error) {
	var out model.StremioStatistics
	// One request may return many streams. Count outcomes, origins and kinds
	// over exactly the same retained rows, independently of the stream count.
	err := s.pool.QueryRow(ctx, `SELECT count(*),
 count(*) FILTER(WHERE outcome='results'), count(*) FILTER(WHERE outcome='empty'),
 count(*) FILTER(WHERE outcome IN ('failed','cancelled','invalid','busy')),
 count(*) FILTER(WHERE origin='public'), count(*) FILTER(WHERE kind='stream'), count(*) FILTER(WHERE kind='manifest'),
 COALESCE(sum(returned),0), COALESCE(avg(duration_ms),0)::bigint, min(created_at)
 FROM aiosources.stremio_requests WHERE `+stremioRetained).Scan(
		&out.Requests, &out.Completed, &out.Empty, &out.Failed,
		&out.PublicRequests, &out.StreamRequests, &out.ManifestRequests,
		&out.Results, &out.AverageMS, &out.Since,
	)
	return out, postgres.Wrap("read Stremio statistics", err)
}
