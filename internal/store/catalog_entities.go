package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func catalogEntitiesJSON(value model.CatalogEntities) []byte {
	data, _ := json.Marshal(value)
	return data
}

func lockCatalogEntityWrites(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT aiosources.lock_catalog_entity_writes()`)
	return postgres.Wrap("lock shared data publication", err)
}

// lockCatalogPolicy serializes catalog export policy changes after native
// publication (3) and before recipient rows or metadata entity writes (9).
func lockCatalogPolicy(ctx context.Context, tx pgx.Tx, operation string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1,$2), pg_advisory_xact_lock($1,$3)`,
		migrationLockNamespace, catalogPublicationLockID, catalogPolicyLockID)
	return postgres.Wrap(operation, err)
}

func seedCatalogEntities(ctx context.Context, tx pgx.Tx, share model.Share) error {
	if share.Format != "catalog" || !share.Enabled || !share.CatalogEntities.Metadata {
		return nil
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1,$2)`, migrationLockNamespace, catalogEntityIndexLockID); err != nil {
		return postgres.Wrap("lock shared metadata initialization", err)
	}
	var sample int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM aiosources.aio_works WHERE media_type IN ('movie','tv') LIMIT 2501) s`).Scan(&sample); err != nil {
		return postgres.Wrap("estimate shared metadata initialization", err)
	}
	if sample > 2500 {
		_, err := tx.Exec(ctx, `UPDATE aiosources.catalog_tracking SET entity_seed_pending=TRUE,entity_seed_work_id=0 WHERE singleton`)
		return postgres.Wrap("schedule shared metadata initialization", err)
	}
	_, err := tx.Exec(ctx, `INSERT INTO aiosources.catalog_entity_changes(kind,identity,changed_tx)
SELECT 'metadata',w.media_type||':'||w.tmdb_id,pg_current_xact_id()::text::bigint FROM aiosources.aio_works w
WHERE w.catalog_import_source='' AND w.media_type IN ('movie','tv') AND EXISTS(SELECT 1 FROM aiosources.aio_matches m JOIN aiosources.torrents t USING(provider_id,source_id)
WHERE m.work_id=w.id AND `+aioPublishedMatch+` AND ($1 OR t.provider_id=ANY($2::text[]))) ON CONFLICT DO NOTHING`, share.Scope == "all", share.SourceIDs)
	return postgres.Wrap("initialize shared metadata", err)
}

// Metadata updates have their own delta, including when no torrent
// changed. Only committed transactions below snapshot xmin are acknowledged:
// an older still-running writer can never publish behind the checkpoint.
func catalogEntityPage(ctx context.Context, tx pgx.Tx, share model.Share, state *catalogToken, result *model.CatalogEnvelope) (bool, error) {
	limit := min(state.Limit, 100)
	rows, err := tx.Query(ctx, `SELECT c.kind,c.identity,c.changed_tx FROM aiosources.catalog_entity_changes c
WHERE c.changed_tx>$1 AND c.changed_tx<=$2 AND (c.changed_tx,c.kind||':'||c.identity)>($3,$4)
AND (c.kind='metadata' AND $5 AND EXISTS(SELECT 1 FROM aiosources.aio_works w
 WHERE w.media_type=split_part(c.identity,':',1) AND w.tmdb_id=split_part(c.identity,':',2) AND w.catalog_import_source='' AND EXISTS(
 SELECT 1 FROM aiosources.aio_matches m JOIN aiosources.torrents t USING(provider_id,source_id) WHERE m.work_id=w.id AND `+aioPublishedMatch+` AND ($6 OR t.provider_id=ANY($7::text[])))))
ORDER BY c.changed_tx,c.kind||':'||c.identity LIMIT $8`, state.AuxLow, state.AuxUpper, state.AuxAfter, state.AuxIdentity, state.Entities.Metadata, share.Scope == "all", share.SourceIDs, limit+1)
	if err != nil {
		return false, postgres.Wrap("read shared data changes", err)
	}
	type entry struct {
		kind, key string
		tx        int64
	}
	entries := []entry{}
	for rows.Next() {
		var e entry
		if err = rows.Scan(&e.kind, &e.key, &e.tx); err != nil {
			rows.Close()
			return false, postgres.Wrap("read shared metadata supplement", err)
		}
		entries = append(entries, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, postgres.Wrap("read shared metadata supplement", err)
	}
	more := len(entries) > limit
	if more {
		entries = entries[:limit]
	}
	metaKeys := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.kind == "metadata" {
			metaKeys = append(metaKeys, e.key)
		}
	}
	worksByKey := make(map[string]model.CatalogMetadata, len(metaKeys))
	if len(metaKeys) > 0 {
		workRows, err := tx.Query(ctx, `SELECT `+aioWorkColumns+`,w.updated_at FROM aiosources.aio_works w WHERE (w.media_type||':'||w.tmdb_id)=ANY($1::text[]) AND w.catalog_import_source=''`, metaKeys)
		if err != nil {
			return false, postgres.Wrap("read shared metadata works", err)
		}
		for workRows.Next() {
			var updated time.Time
			w, scanErr := scanAIOWork(workRows, &updated)
			if scanErr != nil {
				workRows.Close()
				return false, postgres.Wrap("read shared metadata work", scanErr)
			}
			worksByKey[w.Type+":"+w.TMDB] = model.CatalogWork(w, updated)
		}
		if err = workRows.Err(); err != nil {
			workRows.Close()
			return false, postgres.Wrap("read shared metadata works", err)
		}
		workRows.Close()
	}
	bytes := 0
	now := time.Now()
	for _, e := range entries {
		if e.kind == "metadata" {
			if m, found := worksByKey[e.key]; found && m.Valid(now) {
				data, _ := json.Marshal(m)
				if bytes+len(data) > 6<<20 {
					return true, nil
				}
				bytes += len(data)
				result.Supplement.Metadata = append(result.Supplement.Metadata, m)
			}
		}
		state.AuxAfter, state.AuxIdentity = e.tx, e.kind+":"+e.key
	}
	return more, nil
}
