package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/catalog"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

type CorrespondenceBuilder func(scope, scopeKey string, workID *int64, records []model.AIORecord, exclusions map[string]map[string]bool) []model.ComputedReleaseGroup

type correspondenceKey struct {
	scope, scopeKey string
}

// enqueueReleaseCorrespondencesTx enqueues only scopes that currently span multiple
// sources or already have persisted correspondence groups that may need pruning.
// Both 'work' and 'hash' scopes are inserted in a single statement ordered by
// (scope DESC, scope_key) so row locks are acquired before the statement trigger
// updates aio_correspondence_counts(kind='queue').
func enqueueReleaseCorrespondencesTx(ctx context.Context, tx pgx.Tx, workIDs []int64, hashes []string) error {
	cleanWorks := []int64{}
	for _, id := range workIDs {
		if id > 0 && !slices.Contains(cleanWorks, id) {
			cleanWorks = append(cleanWorks, id)
		}
	}
	cleanHashes := []string{}
	for _, h := range hashes {
		h = strings.ToLower(strings.TrimSpace(h))
		if len(h) == 40 && !slices.Contains(cleanHashes, h) {
			cleanHashes = append(cleanHashes, h)
		}
	}
	if len(cleanWorks) == 0 && len(cleanHashes) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `WITH work_target(work_id) AS (SELECT DISTINCT unnest($1::bigint[])),
eligible_works AS (
 SELECT 'work'::text AS scope, t.work_id::text AS scope_key
 FROM work_target t
 WHERE EXISTS(
  SELECT 1 FROM aiosources.aio_matches m JOIN aiosources.aio_works w ON w.id=m.work_id
  WHERE m.work_id=t.work_id AND m.status='matched' AND w.media_type IN ('movie','tv') AND NOT w.adult
  GROUP BY m.work_id HAVING count(DISTINCT m.provider_id) >= 2
 )
 OR EXISTS(SELECT 1 FROM aiosources.aio_release_groups g WHERE g.scope='work' AND g.scope_key=t.work_id::text)
),
hash_target(info_hash) AS (SELECT DISTINCT unnest($2::text[])),
eligible_hashes AS (
 SELECT 'hash'::text AS scope, t.info_hash AS scope_key
 FROM hash_target t
 WHERE EXISTS(
  SELECT 1 FROM aiosources.torrents tr WHERE tr.search_info_hash=t.info_hash
  GROUP BY tr.search_info_hash HAVING count(DISTINCT tr.provider_id) >= 2
 )
 OR EXISTS(SELECT 1 FROM aiosources.aio_release_groups g WHERE g.scope='hash' AND g.scope_key=t.info_hash)
),
combined AS (
 SELECT scope, scope_key FROM eligible_works
 UNION
 SELECT scope, scope_key FROM eligible_hashes
)
INSERT INTO aiosources.aio_release_correspondence_queue(scope,scope_key)
SELECT scope,scope_key FROM combined ORDER BY scope DESC,scope_key
ON CONFLICT(scope,scope_key) DO UPDATE SET version=aiosources.aio_release_correspondence_queue.version+1`, cleanWorks, cleanHashes)
	return postgres.Wrap("queue release correspondences", err)
}

func enqueueDisplacedCorrespondencesTx(ctx context.Context, tx pgx.Tx, displaced []correspondenceKey) error {
	if len(displaced) == 0 {
		return nil
	}
	slices.SortFunc(displaced, func(a, b correspondenceKey) int {
		if c := strings.Compare(b.scope, a.scope); c != 0 {
			return c
		}
		return strings.Compare(a.scopeKey, b.scopeKey)
	})
	scopes := make([]string, len(displaced))
	keys := make([]string, len(displaced))
	for i, d := range displaced {
		scopes[i], keys[i] = d.scope, d.scopeKey
	}
	_, err := tx.Exec(ctx, `INSERT INTO aiosources.aio_release_correspondence_queue(scope,scope_key)
SELECT scope,scope_key FROM unnest($1::text[],$2::text[]) AS d(scope,scope_key)
ORDER BY scope DESC,scope_key
ON CONFLICT(scope,scope_key) DO UPDATE SET version=aiosources.aio_release_correspondence_queue.version+1`, scopes, keys)
	return postgres.Wrap("rebalance displaced correspondence", err)
}

func (s *Store) QueueAllReleaseCorrespondences(ctx context.Context) error {
	return postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		return postgres.WithTx(ctx, s.workerPool(), "correspondence queue refresh", func(tx pgx.Tx) error {
			// The batch writers lock work scopes first and then hash scopes, in key
			// order. A full refresh must use that order across all three inputs too.
			_, err := tx.Exec(ctx, `WITH scopes(scope,scope_key) AS (
 SELECT 'work', m.work_id::text
FROM aiosources.aio_matches m
JOIN aiosources.aio_works w ON w.id=m.work_id
WHERE m.status='matched' AND m.work_id IS NOT NULL AND w.media_type IN ('movie','tv') AND NOT w.adult
GROUP BY m.work_id
HAVING count(DISTINCT m.provider_id) >= 2
 UNION
 SELECT 'hash', t.search_info_hash
FROM aiosources.torrents t
WHERE t.search_info_hash IS NOT NULL AND length(t.search_info_hash) = 40
GROUP BY t.search_info_hash
HAVING count(DISTINCT t.provider_id) >= 2
 UNION SELECT scope,scope_key FROM aiosources.aio_release_groups
)
INSERT INTO aiosources.aio_release_correspondence_queue(scope,scope_key)
SELECT scope,scope_key FROM scopes ORDER BY scope DESC,scope_key
ON CONFLICT(scope,scope_key) DO UPDATE SET version=aiosources.aio_release_correspondence_queue.version+1`)
			return postgres.Wrap("refresh correspondence queue", err)
		})
	})
}

func (s *Store) ClaimCorrespondenceScopes(ctx context.Context, limit int) ([]model.CorrespondenceScope, error) {
	if limit <= 0 {
		limit = 50
	}
	// Process 'work' scopes before 'hash' scopes ('work' > 'hash' lexicographically)
	// so work-scoped groups claim their members before hash-only fallback groups run.
	rows, err := s.workerPool().Query(ctx, `SELECT scope,scope_key,version FROM aiosources.aio_release_correspondence_queue ORDER BY scope DESC,scope_key LIMIT $1`, limit)
	if err != nil {
		return nil, postgres.Wrap("read correspondence queue", err)
	}
	defer rows.Close()
	out := []model.CorrespondenceScope{}
	for rows.Next() {
		var item model.CorrespondenceScope
		if err = rows.Scan(&item.Scope, &item.ScopeKey, &item.Version); err != nil {
			return nil, postgres.Wrap("scan correspondence queue", err)
		}
		out = append(out, item)
	}
	return out, postgres.Wrap("read correspondence queue", rows.Err())
}

// lockCorrespondenceCandidatesTx pre-locks all candidate torrents rows across
// the given scopes in canonical (provider_id, source_id) order using FOR KEY SHARE
// before any group locks, FK inserts, or queue updates.
func lockCorrespondenceCandidatesTx(ctx context.Context, tx pgx.Tx, scopes []model.CorrespondenceScope) error {
	workIDs := []int64{}
	hashes := []string{}
	for _, item := range scopes {
		switch item.Scope {
		case "work":
			if wid, parseErr := strconv.ParseInt(item.ScopeKey, 10, 64); parseErr == nil && wid > 0 {
				workIDs = append(workIDs, wid)
			}
		case "hash":
			if len(item.ScopeKey) == 40 {
				hashes = append(hashes, item.ScopeKey)
			}
		}
	}
	if len(workIDs) == 0 && len(hashes) == 0 {
		return nil
	}
	var lockedCount int64
	if err := tx.QueryRow(ctx, `WITH candidates(provider_id, source_id) AS (
 SELECT m.provider_id, m.source_id
 FROM aiosources.aio_matches m
 WHERE m.work_id = ANY($1::bigint[]) AND m.status = 'matched'
 UNION
 SELECT t.provider_id, t.source_id
 FROM aiosources.torrents t
 WHERE t.search_info_hash = ANY($2::text[])
)
SELECT count(*) FROM (
 SELECT 1 FROM aiosources.torrents t
 JOIN candidates c USING (provider_id, source_id)
 ORDER BY t.provider_id, t.source_id
 FOR KEY SHARE OF t
) locked`, workIDs, hashes).Scan(&lockedCount); err != nil {
		return postgres.Wrap("lock correspondence candidates", err)
	}
	return nil
}

func (s *Store) ProcessCorrespondenceBatch(ctx context.Context, scopes []model.CorrespondenceScope, build CorrespondenceBuilder) (groupsCount, membersCount, enrichedCount int, err error) {
	if len(scopes) == 0 {
		return 0, 0, 0, nil
	}
	if build == nil {
		return 0, 0, 0, model.ErrInvalid
	}
	// Guarantee 'work' scopes run before 'hash' scopes regardless of caller ordering.
	orderedScopes := slices.Clone(scopes)
	slices.SortStableFunc(orderedScopes, func(a, b model.CorrespondenceScope) int {
		if c := strings.Compare(b.Scope, a.Scope); c != 0 {
			return c
		}
		return strings.Compare(a.ScopeKey, b.ScopeKey)
	})
	inScopes := make(map[correspondenceKey]bool, len(orderedScopes))
	for _, item := range orderedScopes {
		inScopes[correspondenceKey{scope: item.Scope, scopeKey: item.ScopeKey}] = true
	}
	err = postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		attemptGroups, attemptMembers, attemptEnriched := 0, 0, 0
		tx, err := s.workerPool().Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin correspondence batch", err)
		}
		defer postgres.Rollback(tx)
		if _, err = tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR SHARE`); err != nil {
			return postgres.Wrap("lock correspondence generation", err)
		}
		if err = lockCorrespondenceCandidatesTx(ctx, tx, orderedScopes); err != nil {
			return err
		}
		displacedSet := map[correspondenceKey]bool{}
		for _, item := range orderedScopes {
			g, m, e, displaced, err := recomputeCorrespondenceScopeTx(ctx, tx, item.Scope, item.ScopeKey, build)
			if err != nil {
				return err
			}
			attemptGroups += g
			attemptMembers += m
			attemptEnriched += e
			for _, d := range displaced {
				if !inScopes[d] {
					displacedSet[d] = true
				}
			}
		}
		displaced := make([]correspondenceKey, 0, len(displacedSet))
		for d := range displacedSet {
			displaced = append(displaced, d)
		}
		slices.SortFunc(displaced, func(a, b correspondenceKey) int {
			if c := strings.Compare(b.scope, a.scope); c != 0 {
				return c
			}
			return strings.Compare(a.scopeKey, b.scopeKey)
		})
		lockScopes := make([]string, 0, len(orderedScopes)+len(displaced))
		lockKeys := make([]string, 0, len(orderedScopes)+len(displaced))
		ackScopes := make([]string, len(orderedScopes))
		ackKeys := make([]string, len(orderedScopes))
		ackVersions := make([]int64, len(orderedScopes))
		for i, item := range orderedScopes {
			ackScopes[i], ackKeys[i], ackVersions[i] = item.Scope, item.ScopeKey, item.Version
			lockScopes = append(lockScopes, item.Scope)
			lockKeys = append(lockKeys, item.ScopeKey)
		}
		dispScopes := make([]string, len(displaced))
		dispKeys := make([]string, len(displaced))
		for i, d := range displaced {
			dispScopes[i], dispKeys[i] = d.scope, d.scopeKey
			lockScopes = append(lockScopes, d.scope)
			lockKeys = append(lockKeys, d.scopeKey)
		}
		// Lock all affected queue rows in canonical order before mutating the queue,
		// avoiding lock-order inversions with enqueueReleaseCorrespondencesTx and the
		// aio_correspondence_counts('queue') statement trigger.
		var lockedQueue int64
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM (
 SELECT 1 FROM aiosources.aio_release_correspondence_queue q
 JOIN unnest($1::text[], $2::text[]) AS target(scope, scope_key)
   ON q.scope = target.scope AND q.scope_key = target.scope_key
 ORDER BY q.scope DESC, q.scope_key
 FOR UPDATE OF q
) locked`, lockScopes, lockKeys).Scan(&lockedQueue); err != nil {
			return postgres.Wrap("lock correspondence queue", err)
		}
		if len(displaced) > 0 {
			if _, err = tx.Exec(ctx, `WITH disp AS (
 INSERT INTO aiosources.aio_release_correspondence_queue(scope,scope_key)
 SELECT scope,scope_key FROM unnest($1::text[],$2::text[]) AS d(scope,scope_key)
 ORDER BY scope DESC,scope_key
 ON CONFLICT(scope,scope_key) DO UPDATE SET version=aiosources.aio_release_correspondence_queue.version+1
), ack AS (
 DELETE FROM aiosources.aio_release_correspondence_queue q
 USING unnest($3::text[],$4::text[],$5::bigint[]) AS a(scope,scope_key,version)
 WHERE q.scope=a.scope AND q.scope_key=a.scope_key AND q.version=a.version
)
SELECT 1`, dispScopes, dispKeys, ackScopes, ackKeys, ackVersions); err != nil {
				return postgres.Wrap("flush correspondence queue", err)
			}
		} else {
			if _, err = tx.Exec(ctx, `DELETE FROM aiosources.aio_release_correspondence_queue q
USING unnest($1::text[],$2::text[],$3::bigint[]) AS a(scope,scope_key,version)
WHERE q.scope=a.scope AND q.scope_key=a.scope_key AND q.version=a.version`, ackScopes, ackKeys, ackVersions); err != nil {
				return postgres.Wrap("acknowledge correspondence scope", err)
			}
		}
		if err = tx.Commit(ctx); err != nil {
			return postgres.Wrap("publish correspondence batch", err)
		}
		groupsCount, membersCount, enrichedCount = attemptGroups, attemptMembers, attemptEnriched
		return nil
	})
	if err != nil {
		return 0, 0, 0, err
	}
	return groupsCount, membersCount, enrichedCount, nil
}

func recomputeCorrespondenceScopeTx(ctx context.Context, tx pgx.Tx, scope, scopeKey string, build CorrespondenceBuilder) (groupsCount, membersCount, enrichedCount int, displaced []correspondenceKey, err error) {
	var workIDPtr *int64
	records := []model.AIORecord{}

	switch scope {
	case "work":
		wid, parseErr := strconv.ParseInt(scopeKey, 10, 64)
		if parseErr != nil || wid <= 0 {
			return 0, 0, 0, nil, nil
		}
		workIDPtr = &wid
		rows, err := tx.Query(ctx, `SELECT `+catalog.RecordColumns+`
FROM aiosources.aio_matches m
JOIN aiosources.aio_works w ON w.id=m.work_id
JOIN aiosources.torrents t USING(provider_id,source_id)
WHERE m.work_id=$1 AND w.media_type IN ('movie','tv') AND `+catalog.PublishedMatch+`
ORDER BY t.provider_id,t.source_id`, wid)
		if err != nil {
			return 0, 0, 0, nil, postgres.Wrap("load work correspondence candidates", err)
		}
		for rows.Next() {
			rec, scanErr := catalog.ScanRecord(rows)
			if scanErr != nil {
				rows.Close()
				return 0, 0, 0, nil, scanErr
			}
			records = append(records, rec)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return 0, 0, 0, nil, postgres.Wrap("read work correspondence candidates", err)
		}
	case "hash":
		if len(scopeKey) != 40 {
			return 0, 0, 0, nil, nil
		}
		rows, err := tx.Query(ctx, `SELECT `+catalog.RecordColumns+`,m.work_id
FROM aiosources.torrents t
LEFT JOIN aiosources.aio_matches m ON m.provider_id=t.provider_id AND m.source_id=t.source_id AND m.status='matched' AND m.fingerprint=t.fields_fingerprint
LEFT JOIN aiosources.aio_release_group_members existing ON existing.provider_id=t.provider_id AND existing.source_id=t.source_id
LEFT JOIN aiosources.aio_release_groups existing_g ON existing_g.id=existing.group_id
WHERE t.search_info_hash=$1
AND (existing_g.scope IS NULL OR existing_g.scope='hash')
ORDER BY t.provider_id,t.source_id`, scopeKey)
		if err != nil {
			return 0, 0, 0, nil, postgres.Wrap("load hash correspondence candidates", err)
		}
		seenWorks := map[int64]bool{}
		for rows.Next() {
			var wid *int64
			rec, scanErr := catalog.ScanRecord(rows, &wid)
			if scanErr != nil {
				rows.Close()
				return 0, 0, 0, nil, scanErr
			}
			if wid != nil && *wid > 0 {
				seenWorks[*wid] = true
			}
			records = append(records, rec)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return 0, 0, 0, nil, postgres.Wrap("read hash correspondence candidates", err)
		}
		// Never merge torrents that point to two different published works.
		if len(seenWorks) > 1 {
			records = nil
		} else if len(seenWorks) == 1 {
			for wid := range seenWorks {
				w := wid
				workIDPtr = &w
			}
		}
	default:
		return 0, 0, 0, nil, model.ErrInvalid
	}

	if err = applyAIOEpisodeReviewsTx(ctx, tx, records); err != nil {
		return 0, 0, 0, nil, err
	}

	exclusions := map[string]map[string]bool{}
	if len(records) >= 2 {
		providers := make([]string, len(records))
		sourceIDs := make([]string, len(records))
		for i, rec := range records {
			providers[i] = rec.Provider
			sourceIDs[i] = rec.SourceID
		}
		exRows, err := tx.Query(ctx, `SELECT provider_id,source_id,match_key
FROM aiosources.aio_release_correspondence_exclusions
WHERE (provider_id,source_id) IN (SELECT * FROM unnest($1::text[],$2::text[]))`, providers, sourceIDs)
		if err != nil {
			return 0, 0, 0, nil, postgres.Wrap("load correspondence exclusions", err)
		}
		for exRows.Next() {
			var p, sid, key string
			if scanErr := exRows.Scan(&p, &sid, &key); scanErr != nil {
				exRows.Close()
				return 0, 0, 0, nil, postgres.Wrap("scan correspondence exclusion", scanErr)
			}
			if exclusions[key] == nil {
				exclusions[key] = map[string]bool{}
			}
			exclusions[key][p+"\x00"+sid] = true
		}
		err = exRows.Err()
		exRows.Close()
		if err != nil {
			return 0, 0, 0, nil, postgres.Wrap("read correspondence exclusions", err)
		}
	}

	computed := build(scope, scopeKey, workIDPtr, records, exclusions)

	// Remove previous groups owned by this (scope, scope_key).
	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.aio_release_groups WHERE scope=$1 AND scope_key=$2`, scope, scopeKey); err != nil {
		return 0, 0, 0, nil, postgres.Wrap("clear previous correspondence groups", err)
	}

	seenDisplaced := map[correspondenceKey]bool{}
	for _, g := range computed {
		if len(g.Members) < 2 {
			continue
		}
		// A member may still belong to a hash-only group, or to the title it had before.
		// Detach it cleanly and return the old scope so the caller flushes queue updates after all torrent locks.
		mProviders := make([]string, len(g.Members))
		mSources := make([]string, len(g.Members))
		for i, m := range g.Members {
			mProviders[i] = m.ProviderID
			mSources[i] = m.SourceID
		}
		rows, err := tx.Query(ctx, `DELETE FROM aiosources.aio_release_group_members m
USING aiosources.aio_release_groups old_g
WHERE m.group_id=old_g.id AND (old_g.scope='hash' OR $3='work') AND (old_g.scope,old_g.scope_key)<>($3,$4)
AND (m.provider_id,m.source_id) IN (SELECT * FROM unnest($1::text[],$2::text[]))
RETURNING old_g.scope,old_g.scope_key`, mProviders, mSources, scope, scopeKey)
		if err != nil {
			return 0, 0, 0, nil, postgres.Wrap("rebalance displaced correspondence", err)
		}
		for rows.Next() {
			var k correspondenceKey
			if err = rows.Scan(&k.scope, &k.scopeKey); err != nil {
				rows.Close()
				return 0, 0, 0, nil, postgres.Wrap("rebalance displaced correspondence", err)
			}
			if !seenDisplaced[k] {
				seenDisplaced[k] = true
				displaced = append(displaced, k)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return 0, 0, 0, nil, postgres.Wrap("rebalance displaced correspondence", err)
		}

		// Delete any stale conflicting match_key before inserting.
		if _, err = tx.Exec(ctx, `DELETE FROM aiosources.aio_release_groups WHERE match_key=$1`, g.MatchKey); err != nil {
			return 0, 0, 0, nil, postgres.Wrap("clear conflicting correspondence key", err)
		}

		var groupID int64
		if err = tx.QueryRow(ctx, `INSERT INTO aiosources.aio_release_groups(
 scope,scope_key,work_id,match_rule,match_key,confidence,canonical_size,canonical_title,
 member_count,provider_count,enriched_count,propagated_audio,propagated_subtitles,updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,now())
RETURNING id`,
			g.Scope, g.ScopeKey, g.WorkID, g.MatchRule, g.MatchKey, g.Confidence,
			g.CanonicalSize, g.CanonicalTitle, g.MemberCount, g.ProviderCount, g.EnrichedCount,
			g.PropagatedAudio, g.PropagatedSubtitles,
		).Scan(&groupID); err != nil {
			return 0, 0, 0, nil, postgres.Wrap("save correspondence group", err)
		}

		insertedMembers := 0
		for _, m := range g.Members {
			tag, execErr := tx.Exec(ctx, `INSERT INTO aiosources.aio_release_group_members(
 group_id,provider_id,source_id,fingerprint,match_rule,own_audio,own_subtitles,contributed_audio,contributed_subtitles)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
ON CONFLICT(provider_id,source_id) DO NOTHING`,
				groupID, m.ProviderID, m.SourceID, m.Fingerprint, m.MatchRule,
				m.OwnAudio, m.OwnSubtitles, m.ContributedAudio, m.ContributedSubtitles,
			)
			if execErr != nil {
				return 0, 0, 0, nil, postgres.Wrap("save correspondence member", execErr)
			}
			insertedMembers += int(tag.RowsAffected())
		}
		if insertedMembers < 2 {
			if _, err = tx.Exec(ctx, `DELETE FROM aiosources.aio_release_groups WHERE id=$1`, groupID); err != nil {
				return 0, 0, 0, nil, postgres.Wrap("prune incomplete correspondence group", err)
			}
			continue
		}
		groupsCount++
		membersCount += insertedMembers
		enrichedCount += g.EnrichedCount
	}
	return groupsCount, membersCount, enrichedCount, displaced, nil
}

func applyAIOEpisodeReviewsTx(ctx context.Context, tx pgx.Tx, records []model.AIORecord) error {
	if len(records) == 0 {
		return nil
	}
	providers, ids := make([]string, len(records)), make([]string, len(records))
	for i, record := range records {
		providers[i], ids[i] = record.Provider, record.SourceID
	}
	rows, err := tx.Query(ctx, `SELECT r.provider_id,r.source_id,r.season,r.episode
FROM aiosources.aio_match_reviews r
JOIN aiosources.torrents t USING(provider_id,source_id)
JOIN aiosources.aio_matches m USING(provider_id,source_id)
JOIN aiosources.aio_works w ON w.id=m.work_id
WHERE (r.provider_id,r.source_id) IN (SELECT * FROM unnest($1::text[],$2::text[]))
AND r.active AND r.override_episode AND r.media_type=w.media_type AND r.tmdb_id=w.tmdb_id
AND r.evidence_fingerprint=md5(aiosources.aio_review_evidence(t.fields)::text)
AND `+catalog.PublishedMatch, providers, ids)
	if err != nil {
		return postgres.Wrap("read reviewed episode overrides", err)
	}
	defer rows.Close()
	type override struct {
		season, episode *int
	}
	overrides := map[string]override{}
	for rows.Next() {
		var p, sid string
		var o override
		if err = rows.Scan(&p, &sid, &o.season, &o.episode); err != nil {
			return postgres.Wrap("read reviewed episode override", err)
		}
		overrides[p+"\x00"+sid] = o
	}
	if err = rows.Err(); err != nil {
		return postgres.Wrap("read reviewed episode overrides", err)
	}
	for i := range records {
		if o, ok := overrides[records[i].Provider+"\x00"+records[i].SourceID]; ok {
			records[i].Season, records[i].Episode, records[i].ReviewedEpisode = o.season, o.episode, true
		}
	}
	return nil
}

func (s *Store) ListReleaseCorrespondences(ctx context.Context, opts model.ReleaseCorrespondenceOptions) (model.List[model.ReleaseCorrespondenceGroup], error) {
	opts.ListOptions = postgres.PageOptions(opts.ListOptions)
	result := model.List[model.ReleaseCorrespondenceGroup]{
		Items:  []model.ReleaseCorrespondenceGroup{},
		Limit:  opts.Limit,
		Offset: opts.Offset,
	}
	if !catalog.ValidSearchText(opts.Query, 200) || !model.ValidSelection(opts.Rule, model.ValidCorrespondenceRule) {
		return result, model.ErrInvalid
	}
	locale := "en"
	if opts.Language != "" {
		locale = opts.Language
	}
	clauses := []string{"TRUE"}
	args := []any{}
	bind := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if opts.Rule != "" {
		clauses = append(clauses, "g.match_rule=ANY(string_to_array("+bind(opts.Rule)+",','))")
	}
	if opts.ProviderID != "" {
		clauses = append(clauses, "EXISTS(SELECT 1 FROM aiosources.aio_release_group_members mp WHERE mp.group_id=g.id AND mp.provider_id=ANY(string_to_array("+bind(opts.ProviderID)+",',')))")
	}
	if opts.EnrichedOnly {
		clauses = append(clauses, "g.enriched_count > 0")
	}
	var workSearch string
	q := strings.TrimSpace(opts.Query)
	if q != "" {
		lowerQ := strings.ToLower(q)
		like := "%" + catalog.EscapeSearchFragment.Replace(lowerQ) + "%"
		p := bind(like)
		tmdbTerm := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(lowerQ, "tmdb:"), "tmdb "))
		tmdbClause := ""
		if tmdbTerm != "" {
			tp := bind("%" + catalog.EscapeSearchFragment.Replace(tmdbTerm) + "%")
			tmdbClause = ` OR lower(COALESCE(w.tmdb_id,'')) LIKE ` + tp + ` ESCAPE '\'`
		}
		// OFFSET 0 keeps this an indexed lookup by work, which PostgreSQL
		// can memoize across groups sharing the same movie or series.
		workSearch = ` LEFT JOIN LATERAL (
 SELECT true AS present FROM aiosources.aio_works w WHERE w.id=g.work_id AND (
 lower(COALESCE(w.display_title,'')) LIKE ` + p + ` ESCAPE '\'
 OR lower(COALESCE(w.localized_titles::text,'')) LIKE ` + p + ` ESCAPE '\'
 OR lower(COALESCE(w.imdb_id,'')) LIKE ` + p + ` ESCAPE '\'` + tmdbClause + `
 ) OFFSET 0) work_hit ON true`
		clauses = append(clauses, `(lower(g.canonical_title) LIKE `+p+` ESCAPE '\'
 OR work_hit.present OR EXISTS(
  SELECT 1 FROM aiosources.aio_release_group_members mq
  JOIN aiosources.torrents tq USING(provider_id,source_id)
  WHERE mq.group_id=g.id AND (
   lower(COALESCE(tq.fields->>'title','')) LIKE `+p+` ESCAPE '\'
   OR lower(tq.source_id) LIKE `+p+` ESCAPE '\'
   OR lower(COALESCE(tq.search_info_hash,'')) LIKE `+p+` ESCAPE '\'
  )
 ))`)
	}

	where := " WHERE " + strings.Join(clauses, " AND ")
	from := ` FROM aiosources.aio_release_groups g LEFT JOIN aiosources.aio_works w ON w.id=g.work_id`

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, postgres.Wrap("begin correspondence list", err)
	}
	defer postgres.Rollback(tx)

	const order = " ORDER BY enriched_count DESC,updated_at DESC,id DESC"
	if q != "" {
		// Evaluate the text predicates just once for both the total and the
		// page, including when the page is past the end.
		limit, offset := bind(opts.Limit), bind(opts.Offset)
		var ids []int64
		err = tx.QueryRow(ctx, `WITH hits AS MATERIALIZED (
 SELECT g.id,g.enriched_count,g.updated_at FROM aiosources.aio_release_groups g`+workSearch+where+`
) SELECT count(*),ARRAY(SELECT id FROM hits`+order+` LIMIT `+limit+` OFFSET `+offset+`) FROM hits`, args...).Scan(&result.Total, &ids)
		where = " WHERE g.id=ANY($1::bigint[])"
		args = []any{ids}
	} else {
		err = tx.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_release_groups g`+where, args...).Scan(&result.Total)
	}
	if err != nil {
		return result, postgres.Wrap("count correspondences", err)
	}
	if result.Total <= int64(opts.Offset) {
		return result, postgres.Wrap("finish correspondence list", tx.Commit(ctx))
	}

	localeArg := bind(locale)
	page := ""
	if q == "" {
		page = " LIMIT " + bind(opts.Limit) + " OFFSET " + bind(opts.Offset)
	}
	workLabel := `CASE WHEN w.id IS NULL THEN '' ELSE ` + catalog.TitleLabel(localeArg, "NULL") + ` END`

	listSQL := `SELECT g.id,g.scope,g.scope_key,g.work_id,COALESCE(w.media_type,''),` + workLabel + `,
COALESCE(w.imdb_id,''),COALESCE(w.tmdb_id,''),g.match_rule,g.match_key,g.confidence,
g.canonical_size,g.canonical_title,g.member_count,g.provider_count,g.enriched_count,
COALESCE(ARRAY(SELECT DISTINCT m.provider_id FROM aiosources.aio_release_group_members m WHERE m.group_id=g.id ORDER BY m.provider_id),ARRAY[]::text[]),
g.propagated_audio,g.propagated_subtitles,g.updated_at` + from + where + `
ORDER BY g.enriched_count DESC,g.updated_at DESC,g.id DESC` + page

	rows, err := tx.Query(ctx, listSQL, args...)
	if err != nil {
		return result, postgres.Wrap("list correspondences", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item model.ReleaseCorrespondenceGroup
		if err = rows.Scan(
			&item.ID, &item.Scope, &item.ScopeKey, &item.WorkID, &item.WorkType, &item.WorkTitle,
			&item.IMDb, &item.TMDB, &item.MatchRule, &item.MatchKey, &item.Confidence,
			&item.CanonicalSize, &item.CanonicalTitle, &item.MemberCount, &item.ProviderCount, &item.EnrichedCount,
			&item.Providers, &item.PropagatedAudio, &item.PropagatedSubtitles, &item.UpdatedAt,
		); err != nil {
			return result, postgres.Wrap("read correspondence group", err)
		}
		result.Items = append(result.Items, item)
	}
	if err = rows.Err(); err != nil {
		return result, postgres.Wrap("list correspondences", err)
	}
	return result, postgres.Wrap("finish correspondence list", tx.Commit(ctx))
}

func (s *Store) ReleaseCorrespondenceDetail(ctx context.Context, groupID int64, locale string) (model.ReleaseCorrespondenceDetail, error) {
	var detail model.ReleaseCorrespondenceDetail
	if groupID < 1 {
		return detail, model.ErrNotFound
	}
	if locale == "" {
		locale = "en"
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return detail, postgres.Wrap("begin correspondence detail", err)
	}
	defer postgres.Rollback(tx)

	workLabel := `CASE WHEN w.id IS NULL THEN '' ELSE ` + catalog.TitleLabel("$2", "NULL") + ` END`
	err = tx.QueryRow(ctx, `SELECT g.id,g.scope,g.scope_key,g.work_id,COALESCE(w.media_type,''),`+workLabel+`,
COALESCE(w.imdb_id,''),COALESCE(w.tmdb_id,''),g.match_rule,g.match_key,g.confidence,
g.canonical_size,g.canonical_title,g.member_count,g.provider_count,g.enriched_count,
COALESCE(ARRAY(SELECT DISTINCT m.provider_id FROM aiosources.aio_release_group_members m WHERE m.group_id=g.id ORDER BY m.provider_id),ARRAY[]::text[]),
g.propagated_audio,g.propagated_subtitles,g.updated_at
FROM aiosources.aio_release_groups g
LEFT JOIN aiosources.aio_works w ON w.id=g.work_id
WHERE g.id=$1`, groupID, locale).Scan(
		&detail.Group.ID, &detail.Group.Scope, &detail.Group.ScopeKey, &detail.Group.WorkID,
		&detail.Group.WorkType, &detail.Group.WorkTitle, &detail.Group.IMDb, &detail.Group.TMDB,
		&detail.Group.MatchRule, &detail.Group.MatchKey, &detail.Group.Confidence,
		&detail.Group.CanonicalSize, &detail.Group.CanonicalTitle,
		&detail.Group.MemberCount, &detail.Group.ProviderCount, &detail.Group.EnrichedCount,
		&detail.Group.Providers, &detail.Group.PropagatedAudio, &detail.Group.PropagatedSubtitles,
		&detail.Group.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return detail, model.ErrNotFound
	}
	if err != nil {
		return detail, postgres.Wrap("read correspondence detail", err)
	}

	detail.Members = []model.ReleaseCorrespondenceMember{}
	rows, err := tx.Query(ctx, `SELECT m.group_id,t.occurrence_id,m.provider_id,m.source_id,m.fingerprint,
COALESCE(t.fields->>'title',''),COALESCE(t.search_info_hash,''),
CASE WHEN t.search_size>=0 AND t.search_size<=9223372036854775807 THEN t.search_size::bigint ELSE 0 END,
m.match_rule,m.own_audio,m.own_subtitles,m.contributed_audio,m.contributed_subtitles
FROM aiosources.aio_release_group_members m
JOIN aiosources.torrents t USING(provider_id,source_id)
WHERE m.group_id=$1
ORDER BY m.provider_id,m.source_id`, groupID)
	if err != nil {
		return detail, postgres.Wrap("read correspondence members", err)
	}
	for rows.Next() {
		var m model.ReleaseCorrespondenceMember
		if err = rows.Scan(
			&m.GroupID, &m.OccurrenceID, &m.ProviderID, &m.SourceID, &m.Fingerprint,
			&m.Title, &m.Hash, &m.Size, &m.MatchRule,
			&m.OwnAudio, &m.OwnSubtitles, &m.ContributedAudio, &m.ContributedSubtitles,
		); err != nil {
			rows.Close()
			return detail, postgres.Wrap("scan correspondence member", err)
		}
		detail.Members = append(detail.Members, m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return detail, postgres.Wrap("read correspondence members", err)
	}

	exRows, err := tx.Query(ctx, `SELECT t.occurrence_id,e.provider_id,e.source_id,COALESCE(t.fields->>'title',''),e.created_at
FROM aiosources.aio_release_correspondence_exclusions e
JOIN aiosources.torrents t USING(provider_id,source_id)
WHERE e.match_key=$1
ORDER BY e.created_at DESC,e.provider_id,e.source_id`, detail.Group.MatchKey)
	if err != nil {
		return detail, postgres.Wrap("read correspondence exclusions", err)
	}
	if detail.Exclusions, err = pgx.CollectRows(exRows, scanCorrespondenceExclusion); err != nil {
		return detail, postgres.Wrap("read correspondence exclusions", err)
	}
	return detail, postgres.Wrap("finish correspondence detail", tx.Commit(ctx))
}

func (s *Store) UnlinkReleaseCorrespondenceMember(ctx context.Context, groupID int64, occurrenceID string, build CorrespondenceBuilder) (int64, error) {
	if groupID < 1 || !ValidOccurrenceID(occurrenceID) || build == nil {
		return 0, model.ErrInvalid
	}
	var nextGroupID int64
	err := postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		nextGroupID = 0
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin unlink correspondence", err)
		}
		defer postgres.Rollback(tx)
		if _, err = tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR SHARE`); err != nil {
			return postgres.Wrap("lock unlink correspondence", err)
		}
		var scope, scopeKey string
		err = tx.QueryRow(ctx, `SELECT g.scope,g.scope_key
FROM aiosources.aio_release_groups g
JOIN aiosources.aio_release_group_members m ON m.group_id=g.id
JOIN aiosources.torrents t USING(provider_id,source_id)
WHERE g.id=$1 AND t.occurrence_id=$2`, groupID, occurrenceID).Scan(&scope, &scopeKey)
		if errors.Is(err, pgx.ErrNoRows) {
			return model.ErrNotFound
		}
		if err != nil {
			return postgres.Wrap("load correspondence member for unlink", err)
		}
		// Match ProcessCorrespondenceBatch: lock candidate torrents FOR KEY SHARE
		// in canonical (provider_id, source_id) order before locking aio_release_groups.
		if err = lockCorrespondenceCandidatesTx(ctx, tx, []model.CorrespondenceScope{{Scope: scope, ScopeKey: scopeKey}}); err != nil {
			return err
		}
		var lockedScope, lockedScopeKey, matchKey, providerID, sourceID, fingerprint string
		err = tx.QueryRow(ctx, `SELECT g.scope,g.scope_key,g.match_key,m.provider_id,m.source_id,t.fields_fingerprint
FROM aiosources.aio_release_groups g
JOIN aiosources.aio_release_group_members m ON m.group_id=g.id
JOIN aiosources.torrents t USING(provider_id,source_id)
WHERE g.id=$1 AND t.occurrence_id=$2 FOR UPDATE OF g`, groupID, occurrenceID).Scan(&lockedScope, &lockedScopeKey, &matchKey, &providerID, &sourceID, &fingerprint)
		if errors.Is(err, pgx.ErrNoRows) {
			return model.ErrNotFound
		}
		if err != nil {
			return postgres.Wrap("load correspondence member for unlink", err)
		}
		if lockedScope != scope || lockedScopeKey != scopeKey {
			return model.ErrConflict
		}
		if _, err = tx.Exec(ctx, `INSERT INTO aiosources.aio_release_correspondence_exclusions(provider_id,source_id,match_key,fingerprint,reason)
VALUES($1,$2,$3,$4,'manually unlinked')
ON CONFLICT(provider_id,source_id,match_key) DO UPDATE SET fingerprint=EXCLUDED.fingerprint,reason=EXCLUDED.reason,created_at=now()`, providerID, sourceID, matchKey, fingerprint); err != nil {
			return postgres.Wrap("save correspondence exclusion", err)
		}
		var displaced []correspondenceKey
		if _, _, _, displaced, err = recomputeCorrespondenceScopeTx(ctx, tx, scope, scopeKey, build); err != nil {
			return err
		}
		if err = enqueueDisplacedCorrespondencesTx(ctx, tx, displaced); err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, `SELECT id FROM aiosources.aio_release_groups WHERE match_key=$1`, matchKey).Scan(&nextGroupID); errors.Is(err, pgx.ErrNoRows) {
			nextGroupID = 0
		} else if err != nil {
			return postgres.Wrap("read updated correspondence group", err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO aiosources.activity_logs(event_id,level,kind,message,provider_id,service,data)
VALUES('correspondence-unlink-'||gen_random_uuid()::text,'info','metadata.correspondence_unlinked','Release unlinked from cross-source correspondence.',$2,'',jsonb_build_object('match_key',$3::text,'occurrence_id',$1::text))`, occurrenceID, providerID, matchKey); err != nil {
			return postgres.Wrap("record correspondence unlink", err)
		}
		return postgres.Wrap("commit correspondence unlink", tx.Commit(ctx))
	})
	if err != nil {
		return 0, err
	}
	return nextGroupID, nil
}

// ListReleaseCorrespondenceExclusions lists the unlinked torrents. Unlinking the
// last pair of a group removes the group, so this is the only view of them.
func (s *Store) ListReleaseCorrespondenceExclusions(ctx context.Context, opts model.ListOptions) (model.List[model.ReleaseCorrespondenceExclusion], error) {
	opts = postgres.PageOptions(opts)
	result := model.List[model.ReleaseCorrespondenceExclusion]{Items: []model.ReleaseCorrespondenceExclusion{}, Limit: opts.Limit, Offset: opts.Offset}
	if !catalog.ValidSearchText(opts.Query, 200) {
		return result, model.ErrInvalid
	}
	search := ""
	if q := strings.ToLower(strings.TrimSpace(opts.Query)); q != "" {
		search = "%" + catalog.EscapeSearchFragment.Replace(q) + "%"
	}
	const excluded = ` FROM (
 SELECT DISTINCT ON (e.provider_id,e.source_id) t.occurrence_id,e.provider_id,e.source_id,COALESCE(t.fields->>'title','') AS title,e.created_at
 FROM aiosources.aio_release_correspondence_exclusions e JOIN aiosources.torrents t USING(provider_id,source_id)
 WHERE ($1='' OR e.provider_id=ANY(string_to_array($1,',')))
  AND ($2='' OR lower(COALESCE(t.fields->>'title','')) LIKE $2 ESCAPE '\' OR lower(e.source_id) LIKE $2 ESCAPE '\' OR t.search_info_hash LIKE $2 ESCAPE '\')
 ORDER BY e.provider_id,e.source_id,e.created_at DESC
) excluded`
	if err := s.pool.QueryRow(ctx, `SELECT count(*)`+excluded, opts.ProviderID, search).Scan(&result.Total); err != nil {
		return result, postgres.Wrap("count correspondence exclusions", err)
	}
	rows, err := s.pool.Query(ctx, `SELECT *`+excluded+` ORDER BY created_at DESC,provider_id,source_id LIMIT $3 OFFSET $4`, opts.ProviderID, search, opts.Limit, opts.Offset)
	if err != nil {
		return result, postgres.Wrap("list correspondence exclusions", err)
	}
	result.Items, err = pgx.CollectRows(rows, scanCorrespondenceExclusion)
	return result, postgres.Wrap("list correspondence exclusions", err)
}

func scanCorrespondenceExclusion(row pgx.CollectableRow) (model.ReleaseCorrespondenceExclusion, error) {
	var e model.ReleaseCorrespondenceExclusion
	err := row.Scan(&e.OccurrenceID, &e.ProviderID, &e.SourceID, &e.Title, &e.CreatedAt)
	return e, err
}

// RestoreReleaseCorrespondence forgets every unlink of a torrent, computes its
// groups again and returns the one it joined, if any.
func (s *Store) RestoreReleaseCorrespondence(ctx context.Context, occurrenceID string, build CorrespondenceBuilder) (int64, error) {
	if !ValidOccurrenceID(occurrenceID) || build == nil {
		return 0, model.ErrInvalid
	}
	var groupID int64
	err := postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		groupID = 0
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin restore correspondence", err)
		}
		defer postgres.Rollback(tx)
		if _, err = tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR SHARE`); err != nil {
			return postgres.Wrap("lock restore correspondence", err)
		}
		var providerID, sourceID, hash string
		var workID *int64
		err = tx.QueryRow(ctx, `SELECT t.provider_id,t.source_id,COALESCE(t.search_info_hash,''),(SELECT m.work_id FROM aiosources.aio_matches m
 WHERE m.provider_id=t.provider_id AND m.source_id=t.source_id AND m.status='matched')
FROM aiosources.torrents t WHERE t.occurrence_id=$1`, occurrenceID).Scan(&providerID, &sourceID, &hash, &workID)
		if errors.Is(err, pgx.ErrNoRows) {
			return model.ErrNotFound
		}
		if err != nil {
			return postgres.Wrap("load excluded torrent", err)
		}
		// Work groups claim their members before hash groups.
		scopes := []model.CorrespondenceScope{}
		if workID != nil {
			scopes = append(scopes, model.CorrespondenceScope{Scope: "work", ScopeKey: strconv.FormatInt(*workID, 10)})
		}
		scopes = append(scopes, model.CorrespondenceScope{Scope: "hash", ScopeKey: hash})
		if err = lockCorrespondenceCandidatesTx(ctx, tx, scopes); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM aiosources.aio_release_correspondence_exclusions WHERE provider_id=$1 AND source_id=$2`, providerID, sourceID)
		if err != nil {
			return postgres.Wrap("delete correspondence exclusions", err)
		}
		if tag.RowsAffected() == 0 {
			return model.ErrNotFound
		}
		displaced := []correspondenceKey{}
		for _, item := range scopes {
			_, _, _, old, err := recomputeCorrespondenceScopeTx(ctx, tx, item.Scope, item.ScopeKey, build)
			if err != nil {
				return err
			}
			displaced = append(displaced, old...)
		}
		if err = enqueueDisplacedCorrespondencesTx(ctx, tx, displaced); err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT group_id FROM aiosources.aio_release_group_members WHERE provider_id=$1 AND source_id=$2),0)`, providerID, sourceID).Scan(&groupID); err != nil {
			return postgres.Wrap("read restored correspondence group", err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO aiosources.activity_logs(event_id,level,kind,message,provider_id,service,data)
VALUES('correspondence-restore-'||gen_random_uuid()::text,'info','metadata.correspondence_restored','Release returned to automatic cross-source correspondence.',$2,'',jsonb_build_object('occurrence_id',$1::text))`, occurrenceID, providerID); err != nil {
			return postgres.Wrap("record correspondence restore", err)
		}
		return postgres.Wrap("commit correspondence restore", tx.Commit(ctx))
	})
	return groupID, err
}
