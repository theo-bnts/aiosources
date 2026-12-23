package metadata

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func (s *Music) MusicStatus(ctx context.Context) (model.MusicStatus, error) {
	var v model.MusicStatus
	err := s.pool.QueryRow(ctx, `SELECT complete,works,releases,artists,labels,covers,imported,position,filtered,skipped,
 phase,selection,snapshot,snapshot_at,replication_sequence,schema_sequence,generation,last_import,last_sync,
 changes_through,last_packet_at,needs_export,recovery_reason,schema_unsupported,retry_at,provider_retry_at,error
 FROM aiosources.mb_state WHERE singleton`).Scan(
		&v.Complete, &v.Works, &v.Releases, &v.Artists, &v.Labels, &v.Covers, &v.Imported, &v.Position, &v.Filtered, &v.Skipped,
		&v.Phase, &v.Selection, &v.Snapshot, &v.SnapshotAt, &v.ReplicationSequence, &v.SchemaSequence, &v.Generation,
		&v.LastImport, &v.LastSync, &v.ChangesThrough, &v.LastPacketAt, &v.NeedsExport, &v.RecoveryReason,
		&v.SchemaUnsupported, &v.RetryAt, &v.ProviderRetryAt, &v.Error,
	)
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
 CASE WHEN NOT complete OR needs_export OR sync_failures>0 THEN now()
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
	_, err := tx.Exec(ctx, `UPDATE aiosources.mb_state SET selection=$1,complete=FALSE,`+catalogSettledSQL+` WHERE singleton`, key)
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

func (s *Music) BeginMusicDump(ctx context.Context, sel music.ImportSelection, recoveryReason string) (int64, error) {
	var gen int64
	phase := "dump"
	if recoveryReason != "" {
		phase = "recovery"
	}
	err := s.worker.QueryRow(ctx, `UPDATE aiosources.mb_state SET generation=generation+1,phase=$1,
 complete=complete AND (selection='' OR selection=$2),selection=$2,
 imported=0,position=0,filtered=0,skipped=0,needs_export=TRUE,
 recovery_reason=$3,schema_unsupported=FALSE,error='',checked_at=now()
 WHERE singleton RETURNING generation`, phase, sel.Key(), recoveryReason).Scan(&gen)
	return gen, postgres.Wrap("begin music catalog import", err)
}

func (s *Music) SetMusicPhase(ctx context.Context, phase string) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.mb_state SET phase=$1 WHERE singleton`, phase)
	return postgres.Wrap("update music import phase", err)
}

func (s *Music) MarkMusicNeedsExport(ctx context.Context, reason, message string, schemaUnsupported bool, retryAt time.Time) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.mb_state SET phase='idle',needs_export=TRUE,recovery_reason=$1,schema_unsupported=$2,error=$3,retry_at=$4,sync_failures=0,checked_at=now() WHERE singleton`,
		reason, schemaUnsupported, message, retryAt)
	return postgres.Wrap("mark music recovery needed", err)
}

func (s *Music) FailMusicUpdate(ctx context.Context, message string, retryAt time.Time, requested bool) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.mb_state SET phase='idle',checked_at=now(),`+catalogFailureSQL+` WHERE singleton`, message, retryAt, requested)
	return postgres.Wrap("retain music update retry", err)
}

func (s *Music) RecordMusicInformationActivity(ctx context.Context, updateErr error, processed int64) error {
	level, kind, message := "info", "musicbrainz.sync_completed", "Music information is up to date."
	if updateErr != nil {
		level, kind, message = "error", "musicbrainz.sync_failed", "Music information update failed. Saved progress is preserved."
		if errors.Is(updateErr, context.Canceled) {
			level, kind, message = "warn", "musicbrainz.sync_interrupted", "Music information update interrupted. Saved progress is preserved."
		}
	} else {
		state, err := s.MusicStatus(ctx)
		if err != nil {
			return err
		}
		if state.SchemaUnsupported {
			level, kind, message = "error", "musicbrainz.schema_unsupported", "MusicBrainz updated its database schema. Update AIOSources to resume music updates."
		} else if state.NeedsExport {
			level, kind, message = "warn", "musicbrainz.recovery_pending", "A newer MusicBrainz export is needed to recover missing changes. Existing music information is preserved."
		} else if state.Skipped > 0 {
			level, kind, message = "warn", "musicbrainz.records_skipped", "Music information updated. Unreadable or oversized export records were skipped; review the update history."
		}
	}
	return s.recordInformationActivity(ctx, level, kind, message, "Music information update", "musicbrainz", "record music information activity", processed)
}
