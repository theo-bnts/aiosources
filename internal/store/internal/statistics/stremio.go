package statistics

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func ValidStremioOrigin(value string) bool {
	return value == "private" || value == "trusted" || value == "public"
}

func ValidStremioKind(value string) bool {
	return value == "stream" || value == "manifest" || value == "playback"
}

func ValidStremioOutcome(value string) bool {
	switch value {
	case "results", "empty", "failed", "cancelled", "invalid", "busy", "pending":
		return true
	default:
		return false
	}
}

const stremioSummaryColumns = `id,created_at,media_type,resource,duration_ms,outcome,matched,eligible,invalid_hash,wrong_episode,private_unavailable,file_unavailable,returned,truncated,origin,kind,service,language_excluded`

// Reads and cleanup use the same group override; increasing the default must
// not hide requests that are still retained by an explicit longer policy.
const stremioRetentionDays = `COALESCE(
 NULLIF((SELECT (days->>'requests')::int FROM aiosources.storage_retention_settings WHERE singleton),-1),
 (SELECT (values->>'days')::int FROM aiosources.runtime_settings WHERE section='history'))`

const stremioRetained = `created_at>=now()-make_interval(days=>` + stremioRetentionDays + `)`

func scanStremioRequest(row pgx.Row, detail bool) (model.StremioRequest, error) {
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

func (s *Reports) ListStremioRequests(ctx context.Context, opts model.ListOptions) (model.List[model.StremioRequest], error) {
	return s.ListStremioRequestsFiltered(ctx, opts, "", "")
}
func (s *Reports) ListStremioRequestsFiltered(ctx context.Context, opts model.ListOptions, origin, kind string) (model.List[model.StremioRequest], error) {
	opts = postgres.PageOptions(opts)
	out := model.List[model.StremioRequest]{Items: []model.StremioRequest{}, Limit: opts.Limit, Offset: opts.Offset}
	if !model.ValidSelection(origin, ValidStremioOrigin) || !model.ValidSelection(kind, ValidStremioKind) {
		return out, model.ErrInvalid
	}
	if len(opts.Query) > 160 || !model.ValidSelection(opts.Status, ValidStremioOutcome) {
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

func (s *Reports) StremioRequest(ctx context.Context, id int64) (model.StremioRequest, error) {
	item, err := scanStremioRequest(s.pool.QueryRow(ctx, `SELECT `+stremioSummaryColumns+`,results,calls FROM aiosources.stremio_requests WHERE id=$1 AND `+stremioRetained, id), true)
	if errors.Is(err, pgx.ErrNoRows) {
		return item, model.ErrNotFound
	}
	return item, postgres.Wrap("read Stremio request", err)
}

func (s *Reports) StremioStatistics(ctx context.Context) (model.StremioStatistics, error) {
	var out model.StremioStatistics
	// One request may return many streams. Count outcomes, origins and kinds
	// over exactly the same retained rows, independently of the stream count.
	err := s.pool.QueryRow(ctx, `SELECT count(*),
 count(*) FILTER(WHERE outcome='results'), count(*) FILTER(WHERE outcome='empty'),
 count(*) FILTER(WHERE outcome IN ('failed','cancelled','invalid','busy')),
 count(*) FILTER(WHERE origin='trusted'), count(*) FILTER(WHERE origin='public'), count(*) FILTER(WHERE kind='stream'), count(*) FILTER(WHERE kind='manifest'),
 COALESCE(sum(returned),0), COALESCE(avg(duration_ms),0)::bigint, min(created_at)
 FROM aiosources.stremio_requests WHERE `+stremioRetained).Scan(
		&out.Requests, &out.Completed, &out.Empty, &out.Failed,
		&out.TrustedRequests, &out.PublicRequests, &out.StreamRequests, &out.ManifestRequests,
		&out.Results, &out.AverageMS, &out.Since,
	)
	return out, postgres.Wrap("read Stremio statistics", err)
}
