package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/sharing"
)

func (s *Store) CatalogPage(ctx context.Context, shareID, password string, request CatalogPageRequest) (model.CatalogEnvelope, error) {
	download, err := s.BeginCatalogDownload(ctx, shareID, password)
	if err != nil {
		return model.CatalogEnvelope{}, err
	}
	defer download.Close()
	return download.Page(ctx, request)
}

func (d *CatalogDownload) Page(ctx context.Context, request CatalogPageRequest) (model.CatalogEnvelope, error) {
	if d.format != "catalog" {
		return model.CatalogEnvelope{}, ErrCatalogAuthentication
	}
	ctx, cancel := context.WithDeadline(ctx, d.deadline)
	defer cancel()
	result := model.CatalogEnvelope{Version: 1, Items: []model.CatalogItem{}}
	shareID := d.shareID
	if request.Limit < 0 || request.Limit > 1000 || (request.Cursor != "" && request.Checkpoint != "") {
		return result, ErrCatalogCursor
	}
	tx, err := d.store.pool.Begin(ctx)
	if err != nil {
		return result, postgres.Wrap("begin catalogue export", err)
	}
	defer postgres.Rollback(tx)
	share := model.Share{ID: shareID}
	var entities []byte
	// Recheck current policy for every page, including authenticated old cursors.
	// Serialize permission changes with the export, never with network writes.
	err = tx.QueryRow(ctx, `SELECT s.enabled,s.scope,s.source_ids,s.fields,s.revision,s.catalog_entities FROM aiosources.shares s JOIN aiosources.share_requests r ON r.share_id=s.id WHERE s.id=$1 AND s.enabled AND s.revision=$2 AND (s.expires_at IS NULL OR s.expires_at>clock_timestamp()) AND r.id=$3 AND r.lease_until>clock_timestamp() FOR UPDATE OF s`, shareID, d.revision, d.id).Scan(&share.Enabled, &share.Scope, &share.SourceIDs, &share.Fields, &share.Revision, &entities)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, ErrCatalogAuthentication
	}
	if err != nil {
		return result, postgres.Wrap("authorize catalogue export", err)
	}
	if err = json.Unmarshal(entities, &share.CatalogEntities); err != nil {
		return result, err
	}
	result, err = sharing.ExportPage(ctx, tx, share, share.CatalogEntities.IncludesTorrents(), request)
	if err != nil {
		return result, err
	}
	more := result.NextCursor != ""
	if _, err := tx.Exec(ctx, `UPDATE aiosources.shares SET last_access_at=clock_timestamp(),last_sync_at=CASE WHEN $2 THEN clock_timestamp() ELSE last_sync_at END WHERE id=$1`, shareID, !more && !request.Head); err != nil {
		return result, postgres.Wrap("record catalogue access", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return result, postgres.Wrap("finish catalogue export", err)
	}
	if err := d.Validate(ctx); err != nil {
		return model.CatalogEnvelope{}, err
	}
	return result, nil
}
