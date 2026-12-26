package store

import (
	"context"
	"testing"
	"time"
)

func TestInvalidBookScheduleNeverAdmitsWork(t *testing.T) {
	db := &Store{}
	for _, minutes := range []int{0, 4, 1441} {
		if due, err := db.Metadata.Books.OpenLibraryDue(context.Background(), minutes); due || err == nil {
			t.Fatal("an invalid schedule admitted work", minutes, due, err)
		}
	}
}

func TestInformationRecoveryRefillsBoundedJobsAndKeepsAcknowledgedProgress(t *testing.T) {
	ctx, db := sharingDatabase(t)
	limit, err := db.Runtime.RuntimeValue(ctx, "metadata", "queue_batch")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.pool.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,years,updated_at)
	 SELECT 'movie',n::text,'{}',now()-interval '20 days' FROM generate_series(1,$1::int) n`, limit+1); err != nil {
		t.Fatal(err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.tmdb_state SET changes_through=now()-interval '20 days',applied_through=now()-interval '20 days'`); err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Videos.BeginAIOMetadataRecovery(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Videos.QueueAIOMetadataRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_metadata_jobs`).Scan(&count); err != nil || count != limit {
		t.Fatal("recovery ignored the saved batch limit", count, limit, err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.aio_metadata_jobs SET version=7,attempts=3,next_attempt=now()+interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Videos.QueueAIOMetadataRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	var preserved int
	err = db.pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE version=7 AND attempts=3 AND next_attempt>now()+interval '50 minutes'),count(*) FROM aiosources.aio_metadata_jobs`).Scan(&preserved, &count)
	if err != nil || preserved != limit || count != limit+1 {
		t.Fatal("refilling erased retries or duplicated jobs", preserved, count, err)
	}
	if err = db.Metadata.Videos.AIOCompletedSync(ctx, time.Now().Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	before, err := db.Metadata.Automation.AIOAutomationStatus(ctx)
	if err != nil || before.RecoveryStartedAt == nil || before.LastSync != nil || before.SyncRetryAt == nil || before.AppliedThrough == nil || time.Since(*before.AppliedThrough) < 19*24*time.Hour {
		t.Fatal("unapplied information was acknowledged", before, err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.aio_works SET updated_at=now() WHERE tmdb_id='1';
 DELETE FROM aiosources.aio_metadata_jobs WHERE tmdb_id='1';`); err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Videos.QueueAIOMetadataRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_metadata_jobs WHERE tmdb_id='1'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("completed information was downloaded again", count, err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.aio_works SET updated_at=now(); DELETE FROM aiosources.aio_metadata_jobs;`); err != nil {
		t.Fatal(err)
	}
	if err = db.Metadata.Videos.AIOCompletedSync(ctx, time.Now().Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	after, err := db.Metadata.Automation.AIOAutomationStatus(ctx)
	if err != nil || after.RecoveryStartedAt != nil || after.SyncRetryAt != nil || after.LastSync == nil || after.AppliedThrough == nil || !after.AppliedThrough.Equal(*after.ChangesThrough) {
		t.Fatal("completed recovery was not acknowledged", after, err)
	}
	if err = db.Metadata.Videos.BeginAIOMetadataRecovery(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = db.ResetVideoInformation(ctx); err != nil {
		t.Fatal(err)
	}
	after, err = db.Metadata.Automation.AIOAutomationStatus(ctx)
	if err != nil || after.RecoveryStartedAt != nil || after.AppliedThrough != nil {
		t.Fatal("explicit reset retained an obsolete recovery", after, err)
	}
}

func TestMetadataChangeReplayKeepsBackoffAndAcknowledgementVersions(t *testing.T) {
	ctx, db := sharingDatabase(t)
	day := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	open, closed := day.Add(time.Hour), day.AddDate(0, 0, 1)
	if err := db.Metadata.Videos.QueueAIOMetadataChanges(ctx, "movie", day, open, false, []string{"101", "101"}); err != nil {
		t.Fatal(err)
	}
	jobs, err := db.Metadata.Videos.AIOMetadataJobs(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].Version != 1 {
		t.Fatal("duplicate IDs created multiple jobs", jobs, err)
	}
	if err := db.Metadata.Videos.FinishAIOMetadata(ctx, jobs[0], false); err != nil {
		t.Fatal(err)
	}
	const scheduledJob = `SELECT version,attempts,next_attempt FROM aiosources.aio_metadata_jobs WHERE media_type='movie' AND tmdb_id='101'`
	var version int64
	var attempts int
	var retry time.Time
	if err := db.pool.QueryRow(ctx, scheduledJob).Scan(&version, &attempts, &retry); err != nil || attempts != 1 {
		t.Fatal("failed job was not deferred", attempts, err)
	}
	check := func(wantVersion int64) {
		t.Helper()
		var next time.Time
		if err := db.pool.QueryRow(ctx, scheduledJob).Scan(&version, &attempts, &next); err != nil || version != wantVersion || attempts != 1 || !next.Equal(retry) {
			t.Fatal("change replay altered the pending job", version, attempts, next, err)
		}
	}
	if err := db.Metadata.Videos.QueueAIOMetadataChanges(ctx, "movie", day, open.Add(time.Hour), false, []string{"101"}); err != nil {
		t.Fatal(err)
	}
	check(1)
	for range 2 {
		if err := db.Metadata.Videos.QueueAIOMetadataChanges(ctx, "movie", day, closed, true, []string{"101"}); err != nil {
			t.Fatal(err)
		}
		check(2)
	}
	if err := db.Metadata.Videos.FinishAIOMetadata(ctx, jobs[0], true); err != nil {
		t.Fatal(err)
	}
	check(2)
	if err := db.Metadata.Videos.AIOChangesThrough(ctx, closed); err != nil {
		t.Fatal(err)
	}
	var seen int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_metadata_changes`).Scan(&seen); err != nil || seen != 0 {
		t.Fatal("checkpoint did not retire the closed day", seen, err)
	}
	check(2)
}

func TestBookScheduleAndAdmissionUseTheSameDurableDeadlines(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.ol_import_state SET complete=TRUE;
 UPDATE aiosources.ol_changes_state SET bootstrap_complete=TRUE,checked_at=now();`); err != nil {
		t.Fatal(err)
	}
	next, err := db.Metadata.Books.NextOpenLibraryUpdate(ctx, 15)
	if err != nil || time.Until(next) < 14*time.Minute || time.Until(next) > 16*time.Minute {
		t.Fatal("saved interval is not displayed", next, err)
	}
	if due, err := db.Metadata.Books.OpenLibraryDue(ctx, 15); err != nil || due {
		t.Fatal("admission disagrees with the next update", due, err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.ol_change_jobs(id,revision,changed_at,next_attempt) VALUES('OL100W',1,now(),now()+interval '5 minutes')`); err != nil {
		t.Fatal(err)
	}
	next, err = db.Metadata.Books.NextOpenLibraryUpdate(ctx, 15)
	if err != nil || time.Until(next) < 4*time.Minute || time.Until(next) > 6*time.Minute {
		t.Fatal("individual retry does not wake the worker", next, err)
	}
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.ol_changes_state SET provider_retry_at=now()+interval '30 minutes'`); err != nil {
		t.Fatal(err)
	}
	next, err = db.Metadata.Books.NextOpenLibraryUpdate(ctx, 15)
	if err != nil || time.Until(next) < 29*time.Minute || time.Until(next) > 31*time.Minute {
		t.Fatal("provider cooldown was hidden by an earlier document retry", next, err)
	}
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.ol_changes_state SET retry_at=NULL,provider_retry_at=NULL; UPDATE aiosources.ol_change_jobs SET next_attempt=now()-interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	if due, err := db.Metadata.Books.OpenLibraryDue(ctx, 15); err != nil || !due {
		t.Fatal("a ready document is not admitted", due, err)
	}
	if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.ol_change_jobs;
 UPDATE aiosources.ol_changes_state SET bootstrap_complete=FALSE,needs_dump_after=now(),dump_checked_at=now(),checked_at=now()+interval '2 days'`); err != nil {
		t.Fatal(err)
	}
	next, err = db.Metadata.Books.NextOpenLibraryUpdate(ctx, 15)
	if err != nil || time.Until(next) < 23*time.Hour || time.Until(next) > 25*time.Hour {
		t.Fatal("recovery export polling is not part of the shared schedule", next, err)
	}
}
