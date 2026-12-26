package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/availability"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

type CatalogTorrentPolicy struct {
	Public          bool
	Type            string
	UncachedSources []string
	Services        []string
	CacheAfter      time.Time
	CachedOnly      bool
	SourceNames     map[string]string
	SeederScopes    map[string]string
	SeederAfter     time.Time
}

type catalogTorrentQueryBuilder struct {
	opts         model.ListOptions
	filter       string
	args         []any
	availability string
}

func (b *catalogTorrentQueryBuilder) bind(v any) string {
	b.args = append(b.args, v)
	return fmt.Sprintf("$%d", len(b.args))
}

func (b *catalogTorrentQueryBuilder) add(clause string) {
	if strings.Contains(b.filter, " WHERE ") {
		b.filter += " AND " + clause
	} else {
		b.filter += " WHERE " + clause
	}
}

func (b *catalogTorrentQueryBuilder) known(policy CatalogTorrentPolicy, condition string) string {
	if b.availability == "" {
		b.availability = `a.hash=t.search_info_hash AND a.service=ANY(` + b.bind(policy.Services) + `::text[]) AND a.checked_at>` + b.bind(policy.CacheAfter) + ` AND a.checked_at<=now()`
	}
	return `EXISTS(SELECT 1 FROM aiosources.aio_shared_availability a WHERE ` + b.availability + condition + `)`
}

// The identification saves the type of every torrent it reads, even when no
// title matches. A change of the source hides it until the torrent is read again.
const savedTorrentType = ` FROM aiosources.aio_matches m WHERE m.provider_id=t.provider_id AND m.source_id=t.source_id AND m.fingerprint=t.fields_fingerprint AND m.media_hint<>''`

// ofType keeps the torrents of the selected types. "other" is the absence of a
// saved type, so with it a torrent only has to be of no type left out.
func (b *catalogTorrentQueryBuilder) ofType(types []string) string {
	kind := `CASE m.media_hint WHEN 'book' THEN ` + BookReleaseKindSQL("m") + ` ELSE m.media_hint END`
	if slices.Contains(types, "other") {
		return `NOT EXISTS(SELECT 1` + savedTorrentType + ` AND ` + kind + `<>ALL(` + b.bind(types) + `::text[]))`
	}
	return `EXISTS(SELECT 1` + savedTorrentType + ` AND ` + kind + `=ANY(` + b.bind(types) + `::text[]))`
}

// Bound display evidence independently of source-specific retained extras.
// The original fingerprint still guards the complete current source record.
func (b *catalogTorrentQueryBuilder) columns() string {
	return `t.provider_id,t.source_id,(SELECT COALESCE(jsonb_object_agg(key,value),'{}'::jsonb) FROM jsonb_each(t.fields) WHERE key=ANY(` + b.bind(model.CompactTorrentFields()) + `::text[]) AND pg_column_size(value)<=16384),t.fields_fingerprint,` + PropagatedColumns + `,` + aioOriginalLanguageExpr + `,COALESCE((SELECT m.media_hint` + savedTorrentType + `),''),t.occurrence_id`
}

func scanDirectTorrent(row pgx.Row, extra ...any) (CatalogRecord, error) {
	var propAudio, propSubs []string
	var origLang, kind, occurrence string
	record, err := ScanRecord(row, append([]any{&propAudio, &propSubs, &origLang, &kind, &occurrence}, extra...)...)
	record.PropagatedLanguages, record.PropagatedSubtitleLanguages = propAudio, propSubs
	record.OriginalLanguage, record.IdentificationType = origLang, kind
	return CatalogRecord{AIORecord: record, OccurrenceID: occurrence}, err
}

func buildCatalogTorrentQuery(opts model.ListOptions, policy CatalogTorrentPolicy) (*catalogTorrentQueryBuilder, error) {
	base := opts
	base.Sort = "recent"
	parsed, err := TorrentSearchOptions(base)
	if err != nil || len(strings.TrimSpace(parsed.Query)) < 2 || policy.CacheAfter.IsZero() || !model.ValidSelection(policy.Type, validTorrentQueryType) {
		return nil, model.ErrInvalid
	}
	for _, service := range policy.Services {
		if !model.IsDebridService(service) {
			return nil, model.ErrInvalid
		}
	}
	for provider, scope := range policy.SeederScopes {
		if provider == "" || !availability.ValidTrackerScope(scope) {
			return nil, model.ErrInvalid
		}
	}
	filter, _, filterArgs, _ := TorrentSearchSQL(parsed)
	filter = strings.Replace(filter, " FROM aiosources.torrents", " FROM aiosources.torrents AS t", 1)
	b := &catalogTorrentQueryBuilder{opts: parsed, filter: filter, args: slices.Clone(filterArgs)}
	b.add(`jsonb_typeof(t.fields->'title')='string' AND t.fields->>'title'<>''`)
	if types := model.SelectionValues(policy.Type); len(types) > 0 {
		b.add(b.ofType(types))
	}
	if policy.Public {
		b.add(`length(t.search_info_hash)=40`)
		// Private direct results require a verified file list. No provider or
		// admin tracker credential is used to discover missing private entries.
		publicCached := b.known(policy, ` AND a.cached AND a.has_download_file`)
		b.add(`(t.provider_id=ANY(` + b.bind(policy.UncachedSources) + `::text[]) OR ` + publicCached + `)`)
	}
	if policy.CachedOnly {
		b.add(b.known(policy, ` AND a.cached AND (jsonb_array_length(a.files)=0 OR a.has_download_file)`))
	}
	return b, nil
}

// CatalogTorrentSeederCandidates loads all matching direct-search rows when the
// result set fits within maxCandidates so live tracker sorting can rank every
// candidate before pagination. Oversized queries return complete=false so the
// caller falls back to SQL ordering by saved seeder counts.
func (s *Reader) CatalogTorrentSeederCandidates(ctx context.Context, opts model.ListOptions, policy CatalogTorrentPolicy, maxCandidates int) ([]CatalogRecord, int64, bool, error) {
	if maxCandidates < 1 || maxCandidates > 5000 {
		return nil, 0, false, model.ErrInvalid
	}
	b, err := buildCatalogTorrentQuery(opts, policy)
	if err != nil {
		return nil, 0, false, err
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, 0, false, postgres.Wrap("begin direct torrent candidate search", err)
	}
	defer postgres.Rollback(tx)
	var total int64
	if err = tx.QueryRow(ctx, "SELECT count(*)"+b.filter, b.args...).Scan(&total); err != nil {
		return nil, 0, false, postgres.Wrap("count direct torrent candidates", err)
	}
	if total == 0 {
		return []CatalogRecord{}, 0, true, postgres.Wrap("finish direct torrent candidate search", tx.Commit(ctx))
	}
	if total > int64(maxCandidates) {
		return nil, total, false, postgres.Wrap("finish direct torrent candidate search", tx.Commit(ctx))
	}
	columns := b.columns()
	candSQL := `SELECT ` + columns + ` FROM (SELECT t.provider_id,t.source_id` + b.filter + ` ORDER BY t.provider_id,t.source_id) page JOIN aiosources.torrents AS t USING(provider_id,source_id)` + PropagatedJoin + ` ORDER BY t.provider_id,t.source_id`
	rows, err := tx.Query(ctx, candSQL, b.args...)
	if err != nil {
		return nil, 0, false, postgres.Wrap("read direct torrent candidates", err)
	}
	items := make([]CatalogRecord, 0, total)
	for rows.Next() {
		record, e := scanDirectTorrent(rows)
		if e != nil {
			rows.Close()
			return nil, 0, false, postgres.Wrap("read direct torrent candidate", e)
		}
		items = append(items, record)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, 0, false, postgres.Wrap("read direct torrent candidates", err)
	}
	return items, total, true, postgres.Wrap("finish direct torrent candidate search", tx.Commit(ctx))
}

// Direct Search reads published torrents without requiring a metadata match.
// Visibility and cache filtering happen before counting/pagination, so private
// catalog counts cannot leak through a page of otherwise hidden occurrences.
func (s *Reader) CatalogTorrentRecords(ctx context.Context, opts model.ListOptions, sorting []model.ResultSort, policy CatalogTorrentPolicy) (model.List[CatalogRecord], error) {
	b, err := buildCatalogTorrentQuery(opts, policy)
	if err != nil {
		return model.List[CatalogRecord]{Items: []CatalogRecord{}, Limit: opts.Limit, Offset: opts.Offset}, err
	}
	opts = b.opts
	result := model.List[CatalogRecord]{Items: []CatalogRecord{}, Limit: opts.Limit, Offset: opts.Offset}
	if !((model.ResultPreferences{Sorting: sorting}).ValidForCatalog(false)) {
		return result, model.ErrInvalid
	}
	countArgs := slices.Clone(b.args)
	order := []string{}
	for _, rule := range sorting {
		column := ""
		direction := strings.ToUpper(rule.Direction)
		switch rule.Field {
		case "size":
			column = "t.search_size"
		case "name":
			column = `lower(t.fields->>'title') COLLATE "C"`
		case "source":
			names, e := json.Marshal(policy.SourceNames)
			if e != nil {
				return result, model.ErrInvalid
			}
			column = "lower(COALESCE(" + b.bind(string(names)) + `::jsonb->>t.provider_id,t.provider_id)) COLLATE "C"`
		case "published", "age":
			column = "t.search_published_at"
			if rule.Field == "age" {
				if direction == "ASC" {
					direction = "DESC"
				} else {
					direction = "ASC"
				}
			}
		case "cached":
			column = "(CASE WHEN " + b.known(policy, " AND a.cached") + " THEN 2 WHEN " + b.known(policy, "") + " THEN 0 ELSE 1 END)"
		case "seeders":
			if len(policy.SeederScopes) > 0 && !policy.SeederAfter.IsZero() {
				scopes, e := json.Marshal(policy.SeederScopes)
				if e != nil {
					return result, model.ErrInvalid
				}
				column = "(SELECT ts.seeders FROM aiosources.aio_tracker_seeders ts WHERE ts.hash=t.search_info_hash AND ts.scope=(" + b.bind(string(scopes)) + "::jsonb->>t.provider_id) AND ts.checked_at>" + b.bind(policy.SeederAfter) + " AND ts.checked_at<=now() LIMIT 1)"
			} else {
				column = "NULL::integer"
			}
		default:
			return result, model.ErrInvalid
		}
		order = append(order, column+" "+direction+" NULLS LAST")
	}
	if len(order) == 0 {
		order = append(order, "t.search_size DESC NULLS LAST")
	}
	order = append(order, "t.provider_id", "t.source_id")
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, postgres.Wrap("begin direct torrent search", err)
	}
	defer postgres.Rollback(tx)
	columns := b.columns()
	limit, offset := b.bind(opts.Limit), b.bind(opts.Offset)
	orderClause := strings.Join(order, ",")
	pageSQL := `SELECT ` + columns + `,page.total FROM (SELECT count(*) OVER() AS total,t.provider_id,t.source_id` + b.filter + ` ORDER BY ` + orderClause + ` LIMIT ` + limit + ` OFFSET ` + offset + `) page JOIN aiosources.torrents AS t USING(provider_id,source_id)` + PropagatedJoin + ` ORDER BY ` + orderClause
	rows, err := tx.Query(ctx, pageSQL, b.args...)
	if err != nil {
		return result, postgres.Wrap("search direct torrents", err)
	}
	for rows.Next() {
		record, e := scanDirectTorrent(rows, &result.Total)
		if e != nil {
			rows.Close()
			return result, postgres.Wrap("read direct torrent", e)
		}
		result.Items = append(result.Items, record)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, postgres.Wrap("read direct torrents", err)
	}
	if len(result.Items) == 0 && opts.Offset > 0 {
		if err = tx.QueryRow(ctx, "SELECT count(*)"+b.filter, countArgs...).Scan(&result.Total); err != nil {
			return result, postgres.Wrap("count direct torrents", err)
		}
	}
	return result, postgres.Wrap("finish direct torrent search", tx.Commit(ctx))
}

func (s *Reader) CatalogTorrent(ctx context.Context, occurrence string) (CatalogRecord, error) {
	var result CatalogRecord
	if !ValidOccurrenceID(occurrence) {
		return result, model.ErrNotFound
	}
	var propAudio, propSubs []string
	var origLang string
	r, err := ScanRecord(s.pool.QueryRow(ctx, `SELECT `+RecordColumns+`,`+PropagatedColumns+`,`+aioOriginalLanguageExpr+`,t.occurrence_id FROM aiosources.torrents t`+PropagatedJoin+` WHERE t.occurrence_id=$1`, occurrence), &propAudio, &propSubs, &origLang, &result.OccurrenceID)
	r.PropagatedLanguages, r.PropagatedSubtitleLanguages = propAudio, propSubs
	r.OriginalLanguage = origLang
	result.AIORecord = r
	return result, postgres.Wrap("read direct torrent", err)
}

func (s *Reader) CatalogSourceTorrent(ctx context.Context, provider, source string) (CatalogRecord, error) {
	var result CatalogRecord
	var propAudio, propSubs []string
	var origLang string
	r, err := ScanRecord(s.pool.QueryRow(ctx, `SELECT `+RecordColumns+`,`+PropagatedColumns+`,`+aioOriginalLanguageExpr+`,t.occurrence_id FROM aiosources.torrents t`+PropagatedJoin+` WHERE t.provider_id=$1 AND t.source_id=$2`, provider, source), &propAudio, &propSubs, &origLang, &result.OccurrenceID)
	r.PropagatedLanguages, r.PropagatedSubtitleLanguages = propAudio, propSubs
	r.OriginalLanguage = origLang
	result.AIORecord = r
	return result, postgres.Wrap("read direct torrent", err)
}
