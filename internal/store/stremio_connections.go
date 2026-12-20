package store

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/sharing"
)

// StremioConnection returns settings only after verifying the independent key.
// Reading it creates no admission or visitor record and never retains the key.
func (s *Store) StremioConnection(ctx context.Context, id, key string) (model.Share, error) {
	var zero model.Share
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(key)
	if err != nil || len(decoded) != 32 || len(key) != 43 || len(id) != 36 {
		return zero, ErrCatalogAuthentication
	}
	var hash []byte
	var unexpired bool
	value, err := sharing.ScanShare(s.pool.QueryRow(ctx, "SELECT "+sharing.ShareColumns+`,password_hash,expires_at IS NULL OR expires_at>clock_timestamp() FROM aiosources.shares WHERE id=$1 AND format='stremio'`, id), &hash, &unexpired)
	if errors.Is(err, pgx.ErrNoRows) {
		return zero, ErrCatalogAuthentication
	}
	if err != nil {
		return zero, postgres.Wrap("verify Stremio access", err)
	}
	candidate := sharing.SharingPasswordHash(id, key)
	if !value.Enabled || !unexpired || subtle.ConstantTimeCompare(hash, candidate[:]) != 1 {
		return zero, ErrCatalogAuthentication
	}
	return value, nil
}

func (s *Store) BeginStremioRequest(ctx context.Context, id, key string) (*CatalogDownload, error) {
	return s.beginShareRequest(ctx, id, key, "stremio")
}

// RenewPlayback keeps a named connection's concurrency slot while video flows.
// A short lease frees capacity even if the instance stops mid-transfer.
func (d *CatalogDownload) RenewPlayback(ctx context.Context) error {
	if d.format != "stremio" {
		return model.ErrInvalid
	}
	result, err := d.store.pool.Exec(ctx, `UPDATE aiosources.share_requests r
SET lease_until=clock_timestamp()+interval '90 seconds'
FROM aiosources.shares s WHERE s.id=r.share_id AND s.id=$1 AND s.enabled AND s.revision=$2
AND (s.expires_at IS NULL OR s.expires_at>clock_timestamp()) AND r.id=$3 AND r.lease_until>clock_timestamp()`, d.shareID, d.revision, d.id)
	if err != nil {
		return postgres.Wrap("renew Stremio playback", err)
	}
	if result.RowsAffected() == 0 {
		return ErrCatalogAuthentication
	}
	return nil
}
