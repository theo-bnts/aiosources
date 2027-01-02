package metadata

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

type catalogProjectionTarget struct {
	mediaType    string
	reviewKeyCol string
}

var (
	gameProjectionTarget     = catalogProjectionTarget{mediaType: "game", reviewKeyCol: "igdb_id"}
	musicProjectionTarget    = catalogProjectionTarget{mediaType: "music", reviewKeyCol: "musicbrainz_id"}
	softwareProjectionTarget = catalogProjectionTarget{mediaType: "software", reviewKeyCol: "software_key"}
)

type catalogTitleRow struct {
	WorkID     int64  `json:"work_id"`
	Title      string `json:"title"`
	Normalized string `json:"normalized"`
}

// catalogWorkSignature adds the fields that internal/matching reads to the
// common ones. A field left out is still saved, but its changes keep existing
// matches: pass every field that a new matching rule uses, and no other.
func catalogWorkSignature(w model.AIOWork, decision ...any) string {
	aliases := make([]string, 0, len(w.Titles))
	for _, t := range w.Titles {
		aliases = append(aliases, model.NormalizeTitle(t))
	}
	data, _ := json.Marshal(decision)
	return workSignature(w, aliases) + string(data)
}

func appendNormalizedAliases(dst []string, groups ...[]string) []string {
	for _, group := range groups {
		for _, title := range group {
			if n := model.NormalizeTitle(title); n != "" {
				dst = append(dst, n)
			}
		}
	}
	return dst
}

// Game, music and software identification accept exact complete aliases only.
// Rechecking fuzzy video neighbours for every new work wastes work without
// creating a match.
func queueCatalogAliases(ctx context.Context, tx pgx.Tx, target catalogProjectionTarget, workIDs []int64, keys, aliases []string) error {
	_, err := tx.Exec(ctx, `INSERT INTO aiosources.aio_match_queue(provider_id,source_id)
 SELECT provider_id,source_id FROM (
  SELECT provider_id,source_id FROM aiosources.aio_matches WHERE work_id=ANY($1::bigint[]) OR normalized=ANY($3::text[])
  UNION SELECT provider_id,source_id FROM aiosources.aio_match_reviews WHERE active AND media_type='`+target.mediaType+`' AND `+target.reviewKeyCol+`=ANY($2::text[])
 ) affected ORDER BY provider_id,source_id
 ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`, workIDs, keys, aliases)
	return err
}

// queueWaitingTorrents identifies again the torrents whose catalog was not ready
// during its first import. Call it once this catalog is complete: until then, the
// identification gives the same answer.
func (s *repository) queueWaitingTorrents(ctx context.Context, reason string) error {
	// A search that began before the end of the import can be saved after it. The
	// new generation then keeps its torrents queued.
	if _, err := s.worker.Exec(ctx, `UPDATE aiosources.aio_state SET metadata_generation=metadata_generation+1`); err != nil {
		return postgres.Wrap("publish catalog completion", err)
	}
	return s.transact(ctx, "waiting torrents queue", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO aiosources.aio_match_queue(provider_id,source_id)
 SELECT provider_id,source_id FROM aiosources.aio_matches WHERE reason=$1 ORDER BY provider_id,source_id
 ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`, reason)
		return postgres.Wrap("queue waiting torrents", err)
	})
}

func replaceChangedCatalogTitles(ctx context.Context, tx pgx.Tx, target catalogProjectionTarget, changedIDs []int64, changedKeys, aliases []string, titleRows []catalogTitleRow) error {
	if _, err := tx.Exec(ctx, `DELETE FROM aiosources.aio_titles WHERE work_id=ANY($1::bigint[])`, changedIDs); err != nil {
		return err
	}
	if len(titleRows) > 0 {
		encoded, err := json.Marshal(titleRows)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO aiosources.aio_titles SELECT * FROM jsonb_populate_recordset(NULL::aiosources.aio_titles,$1::jsonb) ON CONFLICT DO NOTHING`, encoded); err != nil {
			return err
		}
	}
	if err := queueCatalogAliases(ctx, tx, target, changedIDs, changedKeys, aliases); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE aiosources.aio_state SET metadata_generation=metadata_generation+1`)
	return err
}

// failedInformationActivity describes an update that stopped before its end.
func failedInformationActivity(prefix string, err error) (level, kind string) {
	if errors.Is(err, context.Canceled) {
		return "warn", prefix + ".sync_interrupted"
	}
	return "error", prefix + ".sync_failed"
}

func (s *repository) recordInformationActivity(ctx context.Context, level, kind, message, title, service, op string, processed int64) error {
	id, err := postgres.NewID()
	if err != nil {
		return err
	}
	_, err = s.worker.Exec(ctx, `INSERT INTO aiosources.activity_logs(event_id,level,kind,message,title,service,data) VALUES($1,$2,$3,$4,$5,$6,jsonb_build_object('records',$7::bigint))`,
		"activity-"+id, level, kind, message, title, service, processed)
	return postgres.Wrap(op, err)
}
