package runs

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/scheduling"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// ApplyDefinition gives a claimed run the current settings of its source. An
// import continues from its checkpoint while these settings read the same
// records, and starts over otherwise. A manual run keeps its own page budget.
func (s *Queue) ApplyDefinition(ctx context.Context, id string, provider model.Provider, revision string) (model.Run, error) {
	schedule, err := scheduling.Settings(provider)
	if err != nil {
		return model.Run{}, err
	}
	provider.RequestTimeout = cmp.Or(provider.RequestTimeout, model.DefaultRequestTimeout)
	var applied model.Run
	err = postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin source settings update", err)
		}
		defer postgres.Rollback(tx)
		run, err := LockRunInQueue(ctx, tx, id, "read collection settings")
		if err != nil {
			return err
		}
		if run.Status != model.StatusRunning {
			return model.ErrConflict
		}
		previous := run.Config.Schedule
		restart := run.Mode != model.ModeMetadata && !scheduling.SameSelection(run.Config, provider)
		run.Config = provider
		run.Config.Schedule = previous
		if run.Trigger == model.TriggerScheduled {
			run.Config.Schedule = schedule
			if run.Mode != model.ModeMetadata {
				run.MaxPages = schedule.MaxPages
			}
		}
		message := "Collection continues with the current settings of the source"
		if restart {
			if run.Pages > 0 {
				message = "Collection starts over because the settings of the source now select other data"
			}
			if err := restartRun(ctx, tx, &run); err != nil {
				return err
			}
		} else {
			// The checkpoint counts its known pages against this limit.
			run.Config.Schedule.KnownPages = previous.KnownPages
		}
		config, err := json.Marshal(run.Config)
		if err != nil {
			return errors.New("cannot encode provider snapshot")
		}
		run, err = Scan(tx.QueryRow(ctx, `UPDATE aiosources.runs SET provider_name=$2,config=$3,revision=$4,max_pages=$5
WHERE id=$1 RETURNING `+Columns, id, provider.Name, config, revision, run.MaxPages))
		if err != nil {
			return postgres.Wrap("save source settings", err)
		}
		if err := LifecycleEvent(ctx, tx, id, "source_changed", message); err != nil {
			return postgres.Wrap("record source settings update", err)
		}
		if err := postgres.Notify(ctx, tx); err != nil {
			return postgres.Wrap("notify source settings update", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return postgres.Wrap("commit source settings update", err)
		}
		applied = run
		return nil
	})
	if err != nil {
		return model.Run{}, err
	}
	return applied, nil
}

// restartRun removes the progress of an import whose configuration changed. A
// remote catalog may lose its baseline with its address and then needs a Full.
func restartRun(ctx context.Context, tx pgx.Tx, run *model.Run) error {
	if err := discardPreparedState(ctx, tx, run.ID); err != nil {
		return err
	}
	mode, initial, err := initialCollectionMode(ctx, tx, run.Config, run.Mode)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE aiosources.runs SET mode=$2,initial_full=initial_full OR $3,cursor=NULL,traversal_done=FALSE,
pages=0,records=0,distinct_records=0,known_page_streak=0,requests_without_new_ids=0,progress_warning_sent=FALSE,rejected_primary=FALSE
WHERE id=$1`, run.ID, mode, initial); err != nil {
		return postgres.Wrap("restart collection", err)
	}
	run.Mode, run.InitialFull, run.Cursor = mode, initial, nil
	if err := initialFullEvent(ctx, tx, *run); err != nil {
		return err
	}
	return InitializeRemoteCursor(ctx, tx, *run)
}
