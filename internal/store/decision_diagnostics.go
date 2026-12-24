package store

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/catalog"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// A queued or stale result is never presented as a current identification.
// This predicate follows the stream publication rules, including work revisions.
const aioDecisionPending = `m.provider_id IS NULL OR q.provider_id IS NOT NULL
 OR m.fingerprint IS DISTINCT FROM t.fields_fingerprint`
const aioDiagnosticStatus = `CASE WHEN ` + aioDecisionPending + `
 OR (m.status='matched' AND (w.id IS NULL OR m.revision IS DISTINCT FROM w.revision))
 THEN 'pending' ELSE m.status END`
const aioDiagnosticJoins = ` LEFT JOIN aiosources.aio_matches m USING(provider_id,source_id)
LEFT JOIN aiosources.aio_pending_identifications q USING(provider_id,source_id)
LEFT JOIN aiosources.aio_works w ON w.id=m.work_id`

const diagnosticColumns = `occurrence_id,provider_id,source_id,title,status,
CASE WHEN status='pending' THEN 'awaiting identification' ELSE COALESCE(reason,'') END,
CASE WHEN status='matched' THEN COALESCE(imdb_id,'') ELSE '' END,
CASE WHEN status='pending' THEN NULL ELSE updated_at END`

func decisionCountForStatus(snap decisionCountsSnapshot, providers []string, status string) int64 {
	var row decisionCountRow
	if len(providers) == 0 {
		row = snap.totals
	} else {
		for _, provider := range providers {
			p := snap.byProvider[provider]
			row.total += p.total
			row.matched += p.matched
			row.ambiguous += p.ambiguous
			row.unmatched += p.unmatched
			row.pending += p.pending
		}
	}
	if status == "" {
		return row.total
	}
	// Match SQL ANY semantics: a repeated selection counts only once.
	remaining := map[string]int64{
		"matched": row.matched, "ambiguous": row.ambiguous,
		"unmatched": row.unmatched, "pending": row.pending,
	}
	var total int64
	for _, value := range model.SelectionValues(status) {
		total += remaining[value]
		delete(remaining, value)
	}
	return total
}

func (s *Store) ListAIOMatchDiagnostics(ctx context.Context, opts model.ListOptions, locales ...string) (model.List[model.AIOMatchDiagnostic], error) {
	status := opts.Status
	opts, err := catalog.TorrentSearchOptions(opts)
	opts.Status = status
	result := model.List[model.AIOMatchDiagnostic]{Items: []model.AIOMatchDiagnostic{}, Limit: opts.Limit, Offset: opts.Offset}
	if err != nil {
		return result, err
	}
	if !model.ValidSelection(opts.Status, model.IsIdentificationStatus) {
		return result, model.ErrInvalid
	}
	simpleTorrentFilter := catalog.IsSimpleTorrentFilter(opts)
	if simpleTorrentFilter && opts.Status != "" && opts.Status != "ambiguous" && !s.hasFreshDecisionCounts(ctx) {
		if _, err = s.decisionCounts(ctx); err != nil {
			return result, err
		}
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, postgres.Wrap("begin identification diagnostics", err)
	}
	defer postgres.Rollback(tx)
	if opts.Status != "" {
		// Prevent parallel gather hash tables from exhausting small container /dev/shm.
		if _, err = tx.Exec(ctx, `SET LOCAL max_parallel_workers_per_gather = 0`); err != nil {
			return result, postgres.Wrap("configure identification diagnostics parallelism", err)
		}
	}
	sourceFilter, _, args, _ := catalog.TorrentSearchSQL(opts)
	selectedKeys := `SELECT provider_id,source_id,fields_fingerprint` + sourceFilter
	cachedTotal := int64(-1)
	if simpleTorrentFilter {
		if opts.Status == "" {
			cachedTotal, err = catalog.CountSimpleTorrents(ctx, tx, opts.Providers)
			if err != nil {
				return result, err
			}
		} else if snap, ok := s.cachedDecisionCounts(ctx, tx); ok {
			cachedTotal = decisionCountForStatus(snap, opts.Providers, opts.Status)
		}
	}
	if opts.Status == "pending" || (opts.Status != "" && (opts.Query != "" || (simpleTorrentFilter && cachedTotal >= 0 && strings.Contains(opts.Status, ",")))) {
		if simpleTorrentFilter && cachedTotal >= 0 {
			err = simpleFilteredDecisionPage(ctx, tx, opts, cachedTotal, &result)
		} else {
			err = filteredDecisionPage(ctx, tx, selectedKeys, args, opts, &result)
		}
		if err != nil {
			return result, err
		}
		return result, finishDecisionPage(ctx, tx, &result, locales)
	}
	selected := `SELECT occurrence_id,provider_id,source_id,fields,fields_fingerprint` + sourceFilter
	projection := `WITH selected AS (` + selected + `), diagnostics AS (SELECT t.occurrence_id,t.provider_id,t.source_id,
COALESCE(t.fields->>'title','') AS title,` + aioDiagnosticStatus + ` AS status,
m.reason, w.imdb_id, m.updated_at FROM selected t` + aioDiagnosticJoins + `)`
	filter := fmt.Sprintf(` WHERE status=ANY(string_to_array($%d,','))`, len(args)+1)
	countSQL := projection + ` SELECT count(*) FROM diagnostics` + filter
	countArgs := append(append([]any{}, args...), opts.Status)
	listSQL := projection + ` SELECT ` + diagnosticColumns + ` FROM diagnostics` + filter + `
ORDER BY provider_id,source_id` + fmt.Sprintf(` LIMIT $%d OFFSET $%d`, len(countArgs)+1, len(countArgs)+2)
	listArgs := append(append([]any{}, countArgs...), opts.Limit, opts.Offset)
	if opts.Status == "ambiguous" || opts.Status == "unmatched" {
		if simpleTorrentFilter {
			// Drive directly from aio_matches_diagnostic_status in (provider_id, source_id)
			// order so listing/counting unmatched or ambiguous rows skips matched torrents
			// and never touches aio_works.
			directArgs := []any{opts.Status}
			where := `m.status=$1`
			if len(opts.Providers) > 0 {
				directArgs = append(directArgs, opts.Providers)
				where += ` AND m.provider_id=ANY($2::text[])`
			}
			directFrom := ` FROM aiosources.aio_matches m
JOIN aiosources.torrents t USING(provider_id,source_id)
LEFT JOIN aiosources.aio_pending_identifications q USING(provider_id,source_id)
WHERE ` + where + ` AND COALESCE(m.fingerprint=t.fields_fingerprint,false) AND q.provider_id IS NULL`
			countSQL = `SELECT count(*)` + directFrom
			countArgs = directArgs
			listSQL = `SELECT t.occurrence_id,m.provider_id,m.source_id,COALESCE(t.fields->>'title',''),m.status,COALESCE(m.reason,''),'',m.updated_at` +
				directFrom + fmt.Sprintf(` ORDER BY m.provider_id,m.source_id LIMIT $%d OFFSET $%d`, len(directArgs)+1, len(directArgs)+2)
			listArgs = append(append([]any{}, directArgs...), opts.Limit, opts.Offset)
		} else {
			// Count current ambiguous/unmatched decisions without deriving every other status.
			// Their validity depends on the source fingerprint and queue, not on a
			// work revision. Keep the ordered listing's original plan: restricting
			// its joins here can make PostgreSQL sort all rows before LIMIT.
			current := fmt.Sprintf(` FROM selected t
JOIN aiosources.aio_matches m USING(provider_id,source_id)
LEFT JOIN aiosources.aio_pending_identifications q USING(provider_id,source_id)
WHERE m.status=$%d AND COALESCE(m.fingerprint=t.fields_fingerprint,false) AND q.provider_id IS NULL`, len(args)+1)
			prefix := `WITH selected AS (` + selectedKeys + `)`
			countSQL = prefix + ` SELECT count(*)` + current
			countArgs = append(append([]any{}, args...), opts.Status)
		}
	}
	if opts.Status == "matched" {
		countSQL = `WITH selected AS (` + selectedKeys + `) SELECT count(*) FROM selected t
JOIN aiosources.aio_matches m USING(provider_id,source_id)
LEFT JOIN aiosources.aio_works w ON w.id=m.work_id
LEFT JOIN aiosources.aio_pending_identifications q USING(provider_id,source_id)
WHERE m.status='matched' AND m.work_id IS NOT NULL AND q.provider_id IS NULL
AND CASE WHEN w.id IS NULL OR m.fingerprint IS DISTINCT FROM t.fields_fingerprint OR m.revision IS DISTINCT FROM w.revision THEN false ELSE true END`
		countArgs = args
		if simpleTorrentFilter {
			// Drive directly in (provider_id, source_id) order with COALESCE
			// filters so PostgreSQL walks only LIMIT rows via aio_matches_pkey
			// instead of hash-joining and sorting the entire matched catalog.
			directArgs := []any{}
			where := `m.status='matched' AND m.work_id IS NOT NULL`
			if len(opts.Providers) > 0 {
				directArgs = append(directArgs, opts.Providers)
				where += ` AND m.provider_id=ANY($1::text[])`
			}
			directFrom := ` FROM aiosources.aio_matches m
JOIN aiosources.torrents t ON t.provider_id=m.provider_id AND t.source_id=m.source_id AND COALESCE(m.fingerprint=t.fields_fingerprint,false)
JOIN aiosources.aio_works w ON w.id=m.work_id AND COALESCE(w.revision=m.revision,false)
LEFT JOIN aiosources.aio_pending_identifications q ON q.provider_id=t.provider_id AND q.source_id=t.source_id
WHERE ` + where + ` AND q.provider_id IS NULL`
			listSQL = `SELECT t.occurrence_id,m.provider_id,m.source_id,COALESCE(t.fields->>'title',''),m.status,COALESCE(m.reason,''),COALESCE(w.imdb_id,''),m.updated_at` +
				directFrom + fmt.Sprintf(` ORDER BY m.provider_id,m.source_id LIMIT $%d OFFSET $%d`, len(directArgs)+1, len(directArgs)+2)
			listArgs = append(append([]any{}, directArgs...), opts.Limit, opts.Offset)
		}
	}

	if opts.Status == "" {
		// Without a decision filter, count only the catalog and join decisions
		// after selecting the visible page. Otherwise even an ordinary list
		// computes fingerprints and joins metadata for the entire catalog twice.
		countSQL = `SELECT count(*)` + sourceFilter
		countArgs = args
		listSQL = `WITH selected AS MATERIALIZED (` + selected + `
ORDER BY provider_id,source_id` + fmt.Sprintf(` LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2) + `), diagnostics AS (
SELECT t.occurrence_id,t.provider_id,t.source_id,COALESCE(t.fields->>'title','') AS title,` + aioDiagnosticStatus + ` AS status,
m.reason,w.imdb_id,m.updated_at FROM selected t` + aioDiagnosticJoins + `)
SELECT ` + diagnosticColumns + ` FROM diagnostics ORDER BY provider_id,source_id`
		listArgs = append(append([]any{}, args...), opts.Limit, opts.Offset)
	}
	if cachedTotal >= 0 {
		result.Total = cachedTotal
	} else if err = tx.QueryRow(ctx, countSQL, countArgs...).Scan(&result.Total); err != nil {
		return result, postgres.Wrap("count identification diagnostics", err)
	}
	if result.Total <= int64(opts.Offset) {
		return result, postgres.Wrap("finish identification diagnostics", tx.Commit(ctx))
	}
	rows, err := tx.Query(ctx, listSQL, listArgs...)
	if err != nil {
		return result, postgres.Wrap("list identification diagnostics", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item model.AIOMatchDiagnostic
		if err = rows.Scan(&item.OccurrenceID, &item.ProviderID, &item.SourceID, &item.Title, &item.Status, &item.Reason, &item.IMDb, &item.UpdatedAt); err != nil {
			return result, postgres.Wrap("read identification diagnostic", err)
		}
		result.Items = append(result.Items, item)
	}
	if err = rows.Err(); err != nil {
		return result, postgres.Wrap("list identification diagnostics", err)
	}
	return result, finishDecisionPage(ctx, tx, &result, locales)
}

// finishDecisionPage names the title chosen for each identified row of the page.
func finishDecisionPage(ctx context.Context, tx pgx.Tx, result *model.List[model.AIOMatchDiagnostic], locales []string) error {
	items := map[string]*model.AIOMatchDiagnostic{}
	var occurrences []string
	for i := range result.Items {
		if item := &result.Items[i]; item.Status == "matched" {
			items[item.OccurrenceID] = item
			occurrences = append(occurrences, item.OccurrenceID)
		}
	}
	if len(occurrences) > 0 {
		rows, err := tx.Query(ctx, `SELECT t.occurrence_id,w.media_type,`+catalog.TitleLabel("$2", "NULL")+`,`+catalog.BookWorkYears+`
 FROM aiosources.torrents t JOIN aiosources.aio_matches m USING(provider_id,source_id) JOIN aiosources.aio_works w ON w.id=m.work_id
 WHERE t.occurrence_id=ANY($1::text[])`, occurrences, reviewLocale(locales))
		if err != nil {
			return postgres.Wrap("read identified titles", err)
		}
		defer rows.Close()
		for rows.Next() {
			var occurrence, workType, workTitle string
			var years []int
			if err = rows.Scan(&occurrence, &workType, &workTitle, &years); err != nil {
				return postgres.Wrap("read identified titles", err)
			}
			item := items[occurrence]
			item.WorkType, item.WorkTitle, item.WorkYears = workType, workTitle, years
		}
		if err = rows.Err(); err != nil {
			return postgres.Wrap("read identified titles", err)
		}
	}
	return postgres.Wrap("finish identification diagnostics", tx.Commit(ctx))
}

func filteredDecisionPage(ctx context.Context, tx pgx.Tx, selectedKeys string, args []any, opts model.ListOptions, result *model.List[model.AIOMatchDiagnostic]) error {
	// Filter and count on narrow keys in a single pass. Only the visible
	// page needs the title, reason and IMDb data. A decision can be stale
	// even without a queue entry, so use the same predicate as the totals.
	keys := ` FROM selected t` + aioDiagnosticJoins +
		fmt.Sprintf(` WHERE (`+aioDiagnosticStatus+`)=ANY(string_to_array($%d,','))`, len(args)+1)
	keyArgs := append(append([]any{}, args...), opts.Status)
	pageSQL := `WITH selected AS (` + selectedKeys + `), page AS MATERIALIZED (
 SELECT count(*) OVER() AS total,t.provider_id,t.source_id` + keys + `
 ORDER BY t.provider_id||'',t.source_id||''` + fmt.Sprintf(` LIMIT $%d OFFSET $%d`, len(keyArgs)+1, len(keyArgs)+2) + `
), diagnostics AS (
 SELECT page.total,t.occurrence_id,t.provider_id,t.source_id,COALESCE(t.fields->>'title','') AS title,
 ` + aioDiagnosticStatus + ` AS status,m.reason,w.imdb_id,m.updated_at
 FROM page JOIN aiosources.torrents t USING(provider_id,source_id)` + aioDiagnosticJoins + `
)
SELECT total,` + diagnosticColumns + `
FROM diagnostics ORDER BY provider_id,source_id`
	pageArgs := append(keyArgs, opts.Limit, opts.Offset)
	rows, err := tx.Query(ctx, pageSQL, pageArgs...)
	if err != nil {
		return postgres.Wrap("list identification diagnostics", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item model.AIOMatchDiagnostic
		if err = rows.Scan(&result.Total, &item.OccurrenceID, &item.ProviderID, &item.SourceID, &item.Title, &item.Status, &item.Reason, &item.IMDb, &item.UpdatedAt); err != nil {
			return postgres.Wrap("read identification diagnostic", err)
		}
		result.Items = append(result.Items, item)
	}
	if err = rows.Err(); err != nil {
		return postgres.Wrap("list identification diagnostics", err)
	}
	rows.Close()
	if len(result.Items) == 0 && opts.Offset > 0 {
		countKeysSQL := `WITH selected AS (` + selectedKeys + `) SELECT count(*)` + keys
		if err = tx.QueryRow(ctx, countKeysSQL, keyArgs...).Scan(&result.Total); err != nil {
			return postgres.Wrap("count identification diagnostics", err)
		}
	}
	return nil
}

func simpleFilteredDecisionPage(ctx context.Context, tx pgx.Tx, opts model.ListOptions, total int64, result *model.List[model.AIOMatchDiagnostic]) error {
	result.Total = total
	if total <= int64(opts.Offset) {
		return nil
	}
	var conds []string
	var pageArgs []any
	if len(opts.Providers) > 0 {
		pageArgs = append(pageArgs, opts.Providers)
		conds = append(conds, `t.provider_id=ANY($`+strconv.Itoa(len(pageArgs))+`::text[])`)
	}
	var pageSQL string
	if opts.Status == "pending" {
		conds = append(conds, `(`+aioDiagnosticStatus+`)='pending'`)
		pageArgs = append(pageArgs, opts.Limit, opts.Offset)
		pageSQL = `WITH page AS MATERIALIZED (
 SELECT t.provider_id,t.source_id
 FROM aiosources.torrents t` + aioDiagnosticJoins + `
 WHERE ` + strings.Join(conds, " AND ") + `
 ORDER BY t.provider_id,t.source_id LIMIT $` + strconv.Itoa(len(pageArgs)-1) + ` OFFSET $` + strconv.Itoa(len(pageArgs)) + `
)
SELECT t.occurrence_id,t.provider_id,t.source_id,COALESCE(t.fields->>'title',''),
 'pending','awaiting identification','',NULL::timestamptz
FROM page JOIN aiosources.torrents t USING(provider_id,source_id)
ORDER BY t.provider_id,t.source_id`
	} else {
		pageArgs = append(pageArgs, opts.Status)
		conds = append(conds, `(`+aioDiagnosticStatus+`)=ANY(string_to_array($`+strconv.Itoa(len(pageArgs))+`,','))`)
		pageArgs = append(pageArgs, opts.Limit, opts.Offset)
		pageSQL = `WITH page AS MATERIALIZED (
 SELECT t.provider_id,t.source_id
 FROM aiosources.torrents t` + aioDiagnosticJoins + `
 WHERE ` + strings.Join(conds, " AND ") + `
 ORDER BY t.provider_id,t.source_id LIMIT $` + strconv.Itoa(len(pageArgs)-1) + ` OFFSET $` + strconv.Itoa(len(pageArgs)) + `
), diagnostics AS (
 SELECT t.occurrence_id,t.provider_id,t.source_id,COALESCE(t.fields->>'title','') AS title,
  ` + aioDiagnosticStatus + ` AS status,m.reason,w.imdb_id,m.updated_at
 FROM page JOIN aiosources.torrents t USING(provider_id,source_id)` + aioDiagnosticJoins + `
)
SELECT ` + diagnosticColumns + ` FROM diagnostics ORDER BY provider_id,source_id`
	}
	rows, err := tx.Query(ctx, pageSQL, pageArgs...)
	if err != nil {
		return postgres.Wrap("list identification diagnostics", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item model.AIOMatchDiagnostic
		if err = rows.Scan(&item.OccurrenceID, &item.ProviderID, &item.SourceID, &item.Title, &item.Status, &item.Reason, &item.IMDb, &item.UpdatedAt); err != nil {
			return postgres.Wrap("read identification diagnostic", err)
		}
		result.Items = append(result.Items, item)
	}
	return postgres.Wrap("list identification diagnostics", rows.Err())
}
