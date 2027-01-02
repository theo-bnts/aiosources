package metadata

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

type staleWorkQuerySpec struct {
	label      string
	selectSQL  string
	confirmSQL string
	deleteSQL  string
}

var (
	staleMusicWorksSpec = staleWorkQuerySpec{
		label: "stale music works",
		selectSQL: `SELECT id FROM aiosources.aio_works
 WHERE media_type='music' AND musicbrainz_id<>'' AND mb_generation<>$1
 ORDER BY id LIMIT $2`,
		confirmSQL: `SELECT id FROM aiosources.aio_works
 WHERE id=ANY($1::bigint[]) AND media_type='music' AND musicbrainz_id<>'' AND mb_generation<>$2`,
	}
	staleSoftwareWorksSpec = staleWorkQuerySpec{
		label: "stale software works",
		selectSQL: `SELECT id FROM aiosources.aio_works w
 WHERE w.media_type='software' AND w.software_key<>'' AND w.sw_generation<>$1
  AND NOT EXISTS(SELECT 1 FROM aiosources.aio_match_reviews rev WHERE rev.active AND rev.media_type='software' AND rev.software_key=w.software_key)
 ORDER BY w.id LIMIT $2`,
		confirmSQL: `SELECT id FROM aiosources.aio_works w
 WHERE w.id=ANY($1::bigint[]) AND w.media_type='software' AND w.software_key<>'' AND w.sw_generation<>$2
  AND NOT EXISTS(SELECT 1 FROM aiosources.aio_match_reviews rev WHERE rev.active AND rev.media_type='software' AND rev.software_key=w.software_key)`,
	}
	staleGameWorksSpec = staleWorkQuerySpec{
		label: "stale game works",
		selectSQL: `SELECT id FROM aiosources.aio_works
 WHERE media_type='game' AND igdb_id<>'' AND igdb_generation<>$1
 ORDER BY id LIMIT $2`,
		confirmSQL: `SELECT id FROM aiosources.aio_works
 WHERE id=ANY($1::bigint[]) AND media_type='game' AND igdb_id<>'' AND igdb_generation<>$2`,
		deleteSQL: `WITH kinds AS (
 DELETE FROM aiosources.aio_works WHERE id=ANY($1::bigint[])
 RETURNING lower(trim(game_data->>'kind')) AS kind, -1 AS delta
), counts AS (` + gameKindTotals + `)
UPDATE aiosources.igdb_state s SET works=s.works+counts.works,main_games=s.main_games+counts.main_games,
 dlc=s.dlc+counts.dlc,expansions=s.expansions+counts.expansions FROM counts WHERE singleton`,
	}
)

// pruneStaleCatalogWorks deletes works that were not seen in the completed
// catalog generation using bounded short transactions so aio_state FOR UPDATE
// is never held across a large full-catalog cleanup.
func (s *repository) pruneStaleCatalogWorks(ctx context.Context, generation int64, spec staleWorkQuerySpec) error {
	const staleBatch = 1000
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		staleRows, err := s.worker.Query(ctx, spec.selectSQL, generation, staleBatch)
		if err != nil {
			return postgres.Wrap("scan "+spec.label, err)
		}
		staleIDs, err := pgx.CollectRows(staleRows, pgx.RowTo[int64])
		if err != nil {
			return postgres.Wrap("scan "+spec.label, err)
		}
		if len(staleIDs) == 0 {
			return nil
		}
		var confirmed []int64
		if err = s.publish(ctx, spec.label+" cleanup", func(tx pgx.Tx) error {
			confirmRows, err := tx.Query(ctx, spec.confirmSQL, staleIDs, generation)
			if err != nil {
				return err
			}
			if confirmed, err = pgx.CollectRows(confirmRows, pgx.RowTo[int64]); err != nil || len(confirmed) == 0 {
				return err
			}
			if err = queueAliases(ctx, tx, confirmed, nil); err != nil {
				return err
			}
			deleteSQL := spec.deleteSQL
			if deleteSQL == "" {
				deleteSQL = `DELETE FROM aiosources.aio_works WHERE id=ANY($1::bigint[])`
			}
			if _, err = tx.Exec(ctx, deleteSQL, confirmed); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE aiosources.aio_state SET metadata_generation=metadata_generation+1`)
			return err
		}); err != nil {
			return err
		}
		if len(confirmed) == 0 || len(staleIDs) < staleBatch {
			return nil
		}
	}
}
