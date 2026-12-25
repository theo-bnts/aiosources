package metadata

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const clearMusicDumpCheckpointSQL = `dump_snapshot='',dump_step='',dump_tables_done='{}'::text[],dump_table='',dump_line=0,dump_schema_sequence=0,dump_replication_sequence=0,dump_timestamp=NULL,project_after=0,pruned_generation=0`

const musicStatusSQL = `SELECT complete,works,releases,artists,labels,covers,imported,position,filtered,skipped,
 phase,selection,snapshot,snapshot_at,replication_sequence,schema_sequence,generation,
 dump_snapshot,dump_step,dump_tables_done,dump_table,dump_line,dump_schema_sequence,dump_replication_sequence,dump_timestamp,project_after,pruned_generation,
 last_import,last_sync,changes_through,last_packet_at,needs_export,recovery_reason,schema_unsupported,retry_at,provider_retry_at,error
 FROM aiosources.mb_state WHERE singleton`

func scanMusicStatus(row pgx.Row) (model.MusicStatus, error) {
	var v model.MusicStatus
	err := row.Scan(
		&v.Complete, &v.Works, &v.Releases, &v.Artists, &v.Labels, &v.Covers, &v.Imported, &v.Position, &v.Filtered, &v.Skipped,
		&v.Phase, &v.Selection, &v.Snapshot, &v.SnapshotAt, &v.ReplicationSequence, &v.SchemaSequence, &v.Generation,
		&v.DumpSnapshot, &v.DumpStep, &v.DumpTablesDone, &v.DumpTable, &v.DumpLine, &v.DumpSchemaSequence, &v.DumpReplicationSequence, &v.DumpTimestamp, &v.ProjectAfter, &v.PrunedGeneration,
		&v.LastImport, &v.LastSync, &v.ChangesThrough, &v.LastPacketAt, &v.NeedsExport, &v.RecoveryReason,
		&v.SchemaUnsupported, &v.RetryAt, &v.ProviderRetryAt, &v.Error,
	)
	return v, err
}

func (s *Music) MusicStatus(ctx context.Context) (model.MusicStatus, error) {
	v, err := scanMusicStatus(s.pool.QueryRow(ctx, musicStatusSQL))
	return v, postgres.Wrap("read music information status", err)
}

func (s *Music) NextMusicUpdate(ctx context.Context, minutes int, live bool) (time.Time, error) {
	if minutes < 15 || minutes > 1440 {
		return time.Time{}, model.ErrInvalid
	}
	var next time.Time
	// An export-only catalog follows the bulk polling interval until it has
	// both a Live Data Feed token and a published replication sequence.
	err := s.pool.QueryRow(ctx, `SELECT GREATEST(retry_at,provider_retry_at,
 CASE WHEN NOT complete OR needs_export OR dump_snapshot<>'' OR sync_failures>0
  OR EXISTS(SELECT 1 FROM aiosources.mb_replication_queue)
  OR EXISTS(SELECT 1 FROM aiosources.mb_replication_deletes) THEN now()
      WHEN $2 AND replication_sequence>0 THEN COALESCE(GREATEST(last_sync,checked_at)+make_interval(mins=>$1),now())
      ELSE COALESCE(GREATEST(last_sync,checked_at)+make_interval(mins=>GREATEST($1,360)),now())
 END) FROM aiosources.mb_state WHERE singleton`, minutes, live).Scan(&next)
	return next, postgres.Wrap("read music update schedule", err)
}

func (s *Music) MusicDue(ctx context.Context, minutes int, live bool) (bool, error) {
	next, err := s.NextMusicUpdate(ctx, minutes, live)
	if err != nil {
		return false, err
	}
	return !next.After(time.Now()), nil
}

func PrepareMusicImportTx(ctx context.Context, tx pgx.Tx, c model.AIOConfig) error {
	key := music.SelectionFromConfig(c).Key()
	if _, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_replication_queue`); err != nil {
		return postgres.Wrap("prepare music catalog filters", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM aiosources.mb_replication_deletes`); err != nil {
		return postgres.Wrap("prepare music catalog filters", err)
	}
	_, err := tx.Exec(ctx, `UPDATE aiosources.mb_state SET selection=$1,complete=FALSE,`+clearMusicDumpCheckpointSQL+`,`+catalogSettledSQL+` WHERE singleton`, key)
	return postgres.Wrap("prepare music catalog filters", err)
}

func (s *Music) TouchMusicCheck(ctx context.Context) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.mb_state SET phase='idle',checked_at=now(),`+catalogSettledSQL+` WHERE singleton`)
	return postgres.Wrap("record music check time", err)
}

func (s *Music) BeginMusicSync(ctx context.Context) (int, error) {
	var attempt int
	err := s.worker.QueryRow(ctx, `UPDATE aiosources.mb_state SET `+catalogAttemptSQL+` WHERE singleton RETURNING sync_failures`).Scan(&attempt)
	return attempt, postgres.Wrap("start music information update", err)
}

// BeginMusicDump starts a new snapshot import or resumes an interrupted one
// for the same snapshot and catalog selection without discarding committed
// dump tables, lines or projected release groups.
func (s *Music) BeginMusicDump(ctx context.Context, snapshot string, sel music.ImportSelection, recoveryReason string) (model.MusicStatus, error) {
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return model.MusicStatus{}, postgres.Wrap("begin music catalog import", err)
	}
	defer postgres.Rollback(tx)

	var gen int64
	var curSel, curSnapshot, curStep string
	if err = tx.QueryRow(ctx, `SELECT generation,selection,dump_snapshot,dump_step FROM aiosources.mb_state WHERE singleton FOR UPDATE`).Scan(&gen, &curSel, &curSnapshot, &curStep); err != nil {
		return model.MusicStatus{}, postgres.Wrap("begin music catalog import", err)
	}
	selKey := sel.Key()
	if snapshot != "" && curSnapshot == snapshot && curStep != "" && gen > 0 && (curSel == "" || curSel == selKey) {
		phase := curStep
		if phase == "dump" && recoveryReason != "" {
			phase = "recovery"
		}
		if _, err = tx.Exec(ctx, `UPDATE aiosources.mb_state SET phase=$1,
 complete=complete AND (selection='' OR selection=$2),selection=$2,
 needs_export=TRUE,recovery_reason=CASE WHEN $3<>'' THEN $3 ELSE recovery_reason END,
 schema_unsupported=FALSE,error='',checked_at=now()
 WHERE singleton`, phase, selKey, recoveryReason); err != nil {
			return model.MusicStatus{}, postgres.Wrap("resume music catalog import", err)
		}
	} else {
		if _, err = tx.Exec(ctx, `DELETE FROM aiosources.mb_replication_queue`); err != nil {
			return model.MusicStatus{}, postgres.Wrap("begin music catalog import", err)
		}
		if _, err = tx.Exec(ctx, `DELETE FROM aiosources.mb_replication_deletes`); err != nil {
			return model.MusicStatus{}, postgres.Wrap("begin music catalog import", err)
		}
		phase := "dump"
		if recoveryReason != "" {
			phase = "recovery"
		}
		if _, err = tx.Exec(ctx, `UPDATE aiosources.mb_state SET generation=generation+1,phase=$1,
 complete=complete AND (selection='' OR selection=$2),selection=$2,
 imported=0,position=0,filtered=0,skipped=0,needs_export=TRUE,
 recovery_reason=$3,schema_unsupported=FALSE,error='',checked_at=now(),
 dump_snapshot=$4,dump_step='dump',dump_tables_done='{}'::text[],dump_table='',dump_line=0,
 dump_schema_sequence=0,dump_replication_sequence=0,dump_timestamp=NULL,project_after=0,pruned_generation=0
 WHERE singleton`, phase, selKey, recoveryReason, snapshot); err != nil {
			return model.MusicStatus{}, postgres.Wrap("begin music catalog import", err)
		}
	}
	state, err := scanMusicStatus(tx.QueryRow(ctx, musicStatusSQL))
	if err != nil {
		return model.MusicStatus{}, postgres.Wrap("read music dump checkpoint", err)
	}
	return state, postgres.Wrap("begin music catalog import", tx.Commit(ctx))
}

// RestartMusicDump drops an unfinished snapshot checkpoint so the next attempt
// starts cleanly from the latest published fullexport.
func (s *Music) RestartMusicDump(ctx context.Context) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.mb_state SET `+clearMusicDumpCheckpointSQL+` WHERE singleton`)
	return postgres.Wrap("restart music dump checkpoint", err)
}

func (s *Music) CompleteMusicCoreDump(ctx context.Context, generation int64, header music.DumpHeader, includeCovers bool) error {
	nextStep := "projecting"
	if includeCovers {
		nextStep = "covers"
	}
	var ts *time.Time
	if !header.Timestamp.IsZero() {
		t := header.Timestamp
		ts = &t
	}
	tag, err := s.worker.Exec(ctx, `UPDATE aiosources.mb_state SET
 dump_step=$1,phase=$1,dump_tables_done='{}'::text[],dump_table='',dump_line=0,
 dump_schema_sequence=$2,dump_replication_sequence=$3,dump_timestamp=$4
 WHERE singleton AND generation=$5`, nextStep, header.SchemaSequence, header.ReplicationSequence, ts, generation)
	if err != nil {
		return postgres.Wrap("complete music core dump", err)
	}
	if tag.RowsAffected() != 1 {
		return model.ErrConflict
	}
	return nil
}

func (s *Music) CompleteMusicCoverDump(ctx context.Context, generation int64) error {
	tag, err := s.worker.Exec(ctx, `UPDATE aiosources.mb_state SET
 dump_step='projecting',phase='projecting',dump_tables_done='{}'::text[],dump_table='',dump_line=0
 WHERE singleton AND generation=$1`, generation)
	if err != nil {
		return postgres.Wrap("complete music cover dump", err)
	}
	if tag.RowsAffected() != 1 {
		return model.ErrConflict
	}
	return nil
}

func (s *Music) SetMusicDumpStep(ctx context.Context, generation int64, step string) error {
	tag, err := s.worker.Exec(ctx, `UPDATE aiosources.mb_state SET dump_step=$1,phase=$1 WHERE singleton AND generation=$2`, step, generation)
	if err != nil {
		return postgres.Wrap("update music dump step", err)
	}
	if tag.RowsAffected() != 1 {
		return model.ErrConflict
	}
	return nil
}

func (s *Music) SetMusicPhase(ctx context.Context, phase string) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.mb_state SET phase=$1 WHERE singleton`, phase)
	return postgres.Wrap("update music import phase", err)
}

func (s *Music) MarkMusicNeedsExport(ctx context.Context, reason, message string, schemaUnsupported bool, retryAt time.Time) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.mb_state SET phase='idle',needs_export=TRUE,recovery_reason=$1,schema_unsupported=$2,error=$3,retry_at=$4,sync_failures=0,checked_at=now(),`+clearMusicDumpCheckpointSQL+` WHERE singleton`,
		reason, schemaUnsupported, message, retryAt)
	return postgres.Wrap("mark music recovery needed", err)
}

func (s *Music) FailMusicUpdate(ctx context.Context, message string, retryAt time.Time, requested bool) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.mb_state SET phase='idle',checked_at=now(),`+catalogFailureSQL+` WHERE singleton`, message, retryAt, requested)
	return postgres.Wrap("retain music update retry", err)
}

// RecordMusicInformationActivity reports skipped records only for the update
// that read them.
func (s *Music) RecordMusicInformationActivity(ctx context.Context, updateErr error, message string, processed int64, imported bool) error {
	level, kind := "info", "musicbrainz.sync_completed"
	if updateErr != nil {
		level, kind = failedInformationActivity("musicbrainz", updateErr)
	} else {
		state, err := s.MusicStatus(ctx)
		if err != nil {
			return err
		}
		switch {
		case state.SchemaUnsupported:
			level, kind, message = "error", "musicbrainz.schema_unsupported", "MusicBrainz updated its database schema. Update AIOSources to resume music updates."
		case state.NeedsExport:
			level, kind, message = "warn", "musicbrainz.recovery_pending", "A newer MusicBrainz export is needed to recover missing changes. Existing music information is preserved."
		case imported && state.Skipped > 0:
			level, kind, message = "warn", "musicbrainz.records_skipped", "Music information updated. Unreadable or oversized export records were skipped; review the update history."
		default:
			message = "Music information is up to date."
		}
	}
	return s.recordInformationActivity(ctx, level, kind, message, "Music information update", "musicbrainz", "record music information activity", processed)
}
