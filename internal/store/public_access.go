package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/auditlog"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func (s *Store) PublicAccessCached(ctx context.Context) (model.PublicAccess, error) {
	return s.publicCache.Get(ctx, time.Second, s.PublicAccess)
}

func (s *Store) PublicAccess(ctx context.Context) (model.PublicAccess, error) {
	var out model.PublicAccess
	err := s.pool.QueryRow(ctx, `SELECT revision,enabled,generation,torznab_enabled,torznab_generation,trending_enabled,search_enabled,seeders_enabled,stremio_enabled,stremio_generation,catalog_enabled,catalog_generation,use_instance_debrid,use_instance_announces FROM aiosources.aio_public_access WHERE singleton`).Scan(&out.Revision, &out.Enabled, &out.Generation, &out.TorznabEnabled, &out.TorznabGeneration, &out.TrendingEnabled, &out.SearchEnabled, &out.SeedersEnabled, &out.StremioEnabled, &out.StremioGeneration, &out.CatalogEnabled, &out.CatalogGeneration, &out.UseInstanceDebrid, &out.UseInstanceAnnounces)
	return out, postgres.Wrap("read public access", err)
}
func (s *Store) SetPublicAccess(ctx context.Context, value model.PublicAccess) error {
	// Peek whether catalog export availability (enabled, catalog_enabled) is
	// actually changing so edits to unrelated toggles (search, trending,
	// Stremio, Torznab) never queue behind active torrent publications on lock 3.
	var curEnabled, curCatalog bool
	if err := s.pool.QueryRow(ctx, `SELECT enabled,catalog_enabled FROM aiosources.aio_public_access WHERE singleton`).Scan(&curEnabled, &curCatalog); err != nil {
		return postgres.Wrap("read public access before change", err)
	}
	catalogPolicyChange := curEnabled != value.Enabled || curCatalog != value.CatalogEnabled

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin public access change", err)
	}
	defer postgres.Rollback(tx)
	if catalogPolicyChange {
		// Match named catalog policy changes: publication and metadata fences precede
		// the policy row, including when enabling or revoking public catalog access.
		if err = postgres.LockCatalogPolicy(ctx, tx, "lock public catalog publication policy"); err != nil {
			return err
		}
	}
	var previous, previousTorznab, previousTrending, previousSearch, previousSeeders, previousStremio, previousCatalog, previousDebrid, previousAnnounces bool
	err = tx.QueryRow(ctx, `SELECT enabled,torznab_enabled,trending_enabled,search_enabled,seeders_enabled,stremio_enabled,catalog_enabled,use_instance_debrid,use_instance_announces FROM aiosources.aio_public_access WHERE singleton AND revision=$1 FOR UPDATE`, value.Revision).Scan(&previous, &previousTorznab, &previousTrending, &previousSearch, &previousSeeders, &previousStremio, &previousCatalog, &previousDebrid, &previousAnnounces)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.ErrConflict
	}
	if err != nil {
		return postgres.Wrap("lock public access", err)
	}
	if !catalogPolicyChange && (previous != value.Enabled || previousCatalog != value.CatalogEnabled) {
		return model.ErrConflict
	}
	tag, err := tx.Exec(ctx, `UPDATE aiosources.aio_public_access SET revision=revision+1,enabled=$1,
 generation=generation+CASE WHEN enabled<>$1 OR use_instance_debrid<>$7 OR use_instance_announces<>$8 THEN 1 ELSE 0 END,
 torznab_enabled=$3,torznab_generation=torznab_generation+CASE WHEN torznab_enabled<>$3 THEN 1 ELSE 0 END,
 trending_enabled=$9,search_enabled=$4,seeders_enabled=$10,stremio_enabled=$5,stremio_generation=stremio_generation+CASE WHEN stremio_enabled<>$5 THEN 1 ELSE 0 END,
 catalog_enabled=$6,catalog_generation=catalog_generation+CASE WHEN catalog_enabled<>$6 THEN 1 ELSE 0 END,
 use_instance_debrid=$7,use_instance_announces=$8 WHERE singleton AND revision=$2`, value.Enabled, value.Revision, value.TorznabEnabled, value.SearchEnabled, value.StremioEnabled, value.CatalogEnabled, value.UseInstanceDebrid, value.UseInstanceAnnounces, value.TrendingEnabled, value.SeedersEnabled)
	if err != nil {
		return postgres.Wrap("save public access", err)
	}
	if tag.RowsAffected() != 1 {
		return model.ErrConflict
	}
	toggles := []struct {
		before, after   bool
		enabled, offKey string
	}{
		{previous, value.Enabled, "security.public_access_enabled", "security.public_access_disabled"},
		{previousTorznab, value.TorznabEnabled, "security.public_torznab_enabled", "security.public_torznab_disabled"},
		{previousTrending, value.TrendingEnabled, "security.public_trending_enabled", "security.public_trending_disabled"},
		{previousSeeders, value.SeedersEnabled, "security.public_seeders_enabled", "security.public_seeders_disabled"},
		{previousSearch, value.SearchEnabled, "security.public_search_enabled", "security.public_search_disabled"},
		{previousStremio, value.StremioEnabled, "security.public_stremio_enabled", "security.public_stremio_disabled"},
		{previousCatalog, value.CatalogEnabled, "security.public_catalog_enabled", "security.public_catalog_disabled"},
	}
	for _, toggle := range toggles {
		if toggle.before == toggle.after {
			continue
		}
		kind := toggle.offKey
		if toggle.after {
			kind = toggle.enabled
		}
		if err = auditlog.RecordAccessTx(ctx, tx, kind, "public"); err != nil {
			return err
		}
	}
	if previousDebrid != value.UseInstanceDebrid || previousAnnounces != value.UseInstanceAnnounces {
		if err = auditlog.RecordAccessTx(ctx, tx, "security.public_credentials_changed", "public"); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return postgres.Wrap("commit public access change", err)
	}
	s.publicCache.Invalidate()
	return nil
}
