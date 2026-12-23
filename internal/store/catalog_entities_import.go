package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/metadata"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/settings"
	"github.com/theo-bnts/aiosources/internal/store/internal/sharing"
)

func stageCatalogEntities(ctx context.Context, tx pgx.Tx, run model.Run, supplement model.CatalogSupplement, reset bool) error {
	if !supplement.Valid(run.Config.CatalogEntities, model.CatalogProtocol, time.Now()) || (!run.Config.IsRemoteCatalog() && (len(supplement.Metadata)+len(supplement.Availability)+len(supplement.Torrents) > 0)) {
		return model.ErrInvalid
	}
	if reset {
		if _, err := tx.Exec(ctx, `DELETE FROM aiosources.run_catalog_entities WHERE run_id=$1`, run.ID); err != nil {
			return err
		}
	}
	put := func(kind, key string, data any) error {
		body, err := json.Marshal(data)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO aiosources.run_catalog_entities(run_id,kind,identity,data) VALUES($1,$2,$3,$4)
ON CONFLICT(run_id,kind,identity) DO UPDATE SET data=EXCLUDED.data
WHERE CASE WHEN EXCLUDED.kind='torrent' THEN TRUE WHEN EXCLUDED.kind='metadata' THEN (EXCLUDED.data->>'updated_at')::timestamptz>=(aiosources.run_catalog_entities.data->>'updated_at')::timestamptz
ELSE (EXCLUDED.data->>'checked_at')::timestamptz>=(aiosources.run_catalog_entities.data->>'checked_at')::timestamptz END`, run.ID, kind, key, body)
		return postgres.Wrap("stage shared data", err)
	}
	for _, m := range supplement.Metadata {
		if err := put("metadata", m.Type+":"+m.TMDB, m); err != nil {
			return err
		}
	}
	for _, a := range supplement.Availability {
		if err := put("availability", a.Service+":"+a.Hash, a); err != nil {
			return err
		}
	}
	for _, entry := range supplement.Torrents {
		if err := put("torrent", entry.ID, entry); err != nil {
			return err
		}
	}
	return nil
}

func publishCatalogEntities(ctx context.Context, tx pgx.Tx, run model.Run, state model.CatalogCursor) error {
	if state.Entities.IncludesTorrents() {
		if err := sharing.PublishCatalogTorrentDetails(ctx, tx, run); err != nil {
			return err
		}
	}
	var metadataCount, cacheCount int64
	if run.Config.CatalogEntities.Metadata {
		after := ""
		for {
			rows, err := tx.Query(ctx, `SELECT identity,data FROM aiosources.run_catalog_entities WHERE run_id=$1 AND kind='metadata' AND identity>$2 ORDER BY identity LIMIT 32`, run.ID, after)
			if err != nil {
				return err
			}
			entries := []model.CatalogMetadata{}
			for rows.Next() {
				var data []byte
				if err = rows.Scan(&after, &data); err != nil {
					rows.Close()
					return err
				}
				var m model.CatalogMetadata
				if err = json.Unmarshal(data, &m); err != nil {
					rows.Close()
					return err
				}
				entries = append(entries, m)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			if len(entries) == 0 {
				break
			}
			inputs := []AIOMetadataPublication{}
			accepted := []model.CatalogMetadata{}
			for _, m := range entries {
				var accept bool
				err = tx.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM aiosources.aio_works WHERE media_type=$1 AND tmdb_id=$2)
OR EXISTS(SELECT 1 FROM aiosources.aio_works WHERE media_type=$1 AND tmdb_id=$2 AND catalog_import_source=$3 AND catalog_import_updated_at<$4)`, m.Type, m.TMDB, run.ProviderID, m.UpdatedAt).Scan(&accept)
				if err != nil {
					return err
				}
				if !accept {
					continue
				}
				normalized := make([]string, len(m.Titles))
				for i, title := range m.Titles {
					normalized[i] = model.NormalizeTitle(title)
				}
				inputs = append(inputs, AIOMetadataPublication{Work: m.Work(), Normalized: normalized})
				accepted = append(accepted, m)
			}
			if err = metadata.SaveBatch(ctx, tx, inputs, run.ProviderID); err != nil {
				return err
			}
			for _, m := range accepted {
				if _, err = tx.Exec(ctx, `UPDATE aiosources.aio_works SET catalog_import_updated_at=$3,updated_at=$3 WHERE media_type=$1 AND tmdb_id=$2 AND catalog_import_source=$4`, m.Type, m.TMDB, m.UpdatedAt, run.ProviderID); err != nil {
					return err
				}
			}
			metadataCount += int64(len(accepted))
		}
	}
	if run.Config.CatalogEntities.Availability {
		config, err := settings.ReadAIOConfig(ctx, tx)
		if err != nil {
			return err
		}
		services := run.Config.CatalogEntities.AvailabilityServices
		if len(services) == 0 {
			services = model.CatalogCacheServices()
		}
		matchTorrent := `EXISTS(SELECT 1 FROM aiosources.torrents t WHERE t.provider_id=$2 AND t.search_info_hash=e.data->>'hash')`
		if !state.Entities.IncludesTorrents() {
			matchTorrent = `EXISTS(SELECT 1 FROM aiosources.torrents t WHERE t.search_info_hash=e.data->>'hash')`
		}
		tag, err := tx.Exec(ctx, `INSERT INTO aiosources.aio_shared_availability AS previous(service,hash,cached,checked_at,files,catalog_import_source)
SELECT e.data->>'service',e.data->>'hash',TRUE,(e.data->>'checked_at')::timestamptz,e.data->'files',$2
FROM aiosources.run_catalog_entities e CROSS JOIN aiosources.aio_cache_state s
WHERE e.run_id=$1 AND e.kind='availability' AND s.singleton AND s.cache_generation=$3
AND (e.data->>'checked_at')::timestamptz>now()-make_interval(mins=>$4)
AND (e.data->>'checked_at')::timestamptz<=now()
AND e.data->>'service'=ANY($5::text[])
AND `+matchTorrent+`
ORDER BY e.data->>'service',e.data->>'hash'
ON CONFLICT(service,hash) DO UPDATE SET cached=TRUE,checked_at=EXCLUDED.checked_at,files=EXCLUDED.files,catalog_import_source=EXCLUDED.catalog_import_source
WHERE previous.checked_at<EXCLUDED.checked_at AND (previous.catalog_import_source<>'' OR previous.checked_at<now()-make_interval(mins=>CASE WHEN previous.cached THEN $4 ELSE LEAST($4,15) END))`, run.ID, run.ProviderID, state.CacheGeneration, config.CacheMinutes, services)
		if err != nil {
			return postgres.Wrap("publish shared cache observations", err)
		}
		cacheCount = tag.RowsAffected()
	}
	if metadataCount+cacheCount > 0 {
		body, _ := json.Marshal(map[string]int64{"metadata": metadataCount, "cache_observations": cacheCount})
		if _, err := tx.Exec(ctx, `INSERT INTO aiosources.events(run_id,kind,message,data) VALUES($1,'shared_data','Shared metadata and cache observations imported',$2)`, run.ID, body); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `DELETE FROM aiosources.run_catalog_entities WHERE run_id=$1`, run.ID)
	return postgres.Wrap("release shared data staging", err)
}
