package aiosources

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

type videoSync struct {
	*serviceRuntime
	TMDBBase, ExportBase string
	MetadataHTTP         *http.Client
	metadataRate         metadataRequestLimiter
}

func (s *videoSync) Sync(ctx context.Context, c model.AIOConfig) error {
	return s.syncMetadata(ctx, c, false)
}

func (s *videoSync) syncMetadata(ctx context.Context, c model.AIOConfig, automatic bool) (syncErr error) {
	release, locked, err := s.DB.AIOLock(ctx, "metadata")
	if err != nil {
		return err
	}
	if !locked {
		return model.ErrBusy
	}
	defer release()
	stage := "configuration"
	attempted := false
	defer func() {
		if errors.Is(syncErr, model.ErrBusy) || (!attempted && syncErr == nil) {
			return
		}
		logCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		diagnostic := metadataDiagnostic(stage, syncErr)
		if syncErr != nil && diagnostic.FailureCode != "interrupted" {
			slog.Error(diagnostic.Message(), "service", "tmdb", "operation", stage, "failure_code", diagnostic.FailureCode, "status_code", diagnostic.StatusCode)
		}
		if err := s.DB.Activity.RecordInformationActivity(logCtx, diagnostic, 0); err != nil {
			slog.Error("Could not save the TMDB update diagnostic", "service", "tmdb", "operation", stage)
		}
	}()
	if automatic {
		// A second instance or an edited configuration may have changed the
		// clock since polling. Recheck admission while holding the worker lock.
		c, err = s.DB.AIOConfig(ctx)
		if err != nil {
			return err
		}
		status, err := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
		if err != nil {
			return err
		}
		if AutomationPlan(c, status, false, false, time.Now()).Updates != "due" {
			return nil
		}
	}
	attempt, err := s.DB.Metadata.Automation.AIOBeginSync(ctx)
	if err != nil {
		return err
	}
	attempted = true
	defer func() {
		if syncErr == nil {
			return
		}
		// Shutdown cannot cancel publishing the retry clock. Never persist the
		// provider error text: it may contain a credential-bearing URL.
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		message := metadataDiagnostic(stage, syncErr).Message()
		_ = s.DB.Metadata.Automation.AIOFailedSync(recovery, time.Now().Add(s.updateRetryDelay(recovery, attempt)), message)
	}()
	trigger := "manual"
	if automatic {
		trigger = "automatic"
	}
	history, err := s.beginOperation(ctx, "metadata", "tmdb", trigger, "", "metadata")
	if err != nil {
		return err
	}
	defer func() { history.run.Phase = stage; history.finish(ctx, syncErr) }()
	key, err := s.key(ctx, c.TMDBSecret)
	if err != nil {
		return err
	}
	if key == "" {
		return outbound.ErrAuth
	}
	defer func() {
		code := metadataDiagnostic(stage, syncErr).FailureCode
		if code != "interrupted" && code != "storage" {
			s.observe("tmdb", syncErr)
		}
	}()
	s.metadataRate.setRate(c.TMDBRequestsPerSecond)
	stage = "storage"
	status, err := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	stage = "changes"
	history.checkpoint(ctx, stage)
	if status.ProviderRetryAt != nil && status.ProviderRetryAt.After(now) {
		return &metadataError{code: "cooldown", retryAt: *status.ProviderRetryAt}
	}
	start := now.Add(-24 * time.Hour)
	if status.ChangesThrough != nil {
		start = *status.ChangesThrough
		if now.Sub(start) > 14*24*time.Hour {
			if err = s.DB.Metadata.Videos.BeginAIOMetadataRecovery(ctx, now); err != nil {
				return metadataStorageError(err)
			}
			status.RecoveryStartedAt = &now
			start = now.Add(-24 * time.Hour)
		}
	}
	if status.ChangesThrough == nil {
		if err = s.DB.Metadata.Videos.AIOChangesThrough(ctx, start); err != nil {
			return metadataStorageError(err)
		}
	}
	changesThrough, err := s.syncChanges(ctx, key, start, now)
	if err != nil {
		if isBlockingMetadataError(ctx, err) {
			return err
		}
		return s.drainAfterFeedFailure(ctx, key, c, status, history, &stage, "changes", err)
	}
	date := now.Add(-24 * time.Hour).Format("2006-01-02")
	if status.InventoryDate != date {
		stage = "inventory"
		history.checkpoint(ctx, stage)
		for _, typ := range []string{"movie", "tv"} {
			if err = s.inventory(ctx, typ, date); err != nil {
				if isBlockingMetadataError(ctx, err) {
					return err
				}
				return s.drainAfterFeedFailure(ctx, key, c, status, history, &stage, "inventory", err)
			}
		}
		if err = s.DB.Metadata.Videos.ReconcileAIOInventory(ctx, date); err != nil {
			return metadataStorageError(err)
		}
		if err = s.DB.Metadata.Videos.AIOInventoryDate(ctx, date); err != nil {
			return metadataStorageError(err)
		}
	}
	stage = "storage"
	if err = s.DB.Metadata.Videos.QueueAIORefresh(ctx); err != nil {
		return metadataStorageError(err)
	}
	syncInterval := time.Duration(max(1, c.SyncMinutes)) * time.Minute
	lastChangesCheck := now
	progress := metadataProgress{}
	var feedErr error
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		stage = "storage"
		jobs, err := s.nextMetadataJobs(ctx, status.RecoveryStartedAt != nil)
		if err != nil {
			return err
		}
		if len(jobs) == 0 {
			break
		}
		stage = "details"
		history.checkpoint(ctx, stage)
		if err = s.processMetadataJobs(ctx, key, jobs, history, &progress, c.AutoMatch); err != nil {
			return err
		}
		if time.Since(lastChangesCheck) > syncInterval {
			stage = "changes"
			history.checkpoint(ctx, stage)
			end := time.Now().UTC()
			if end.Sub(changesThrough) > 14*24*time.Hour {
				if feedErr != nil {
					return feedErr
				}
				return &metadataError{code: "change_gap", cause: outbound.ErrInvalidResponse}
			}
			lastChangesCheck = end
			nextThrough, err := s.syncChanges(ctx, key, changesThrough, end)
			changesThrough = nextThrough
			if err != nil {
				if isBlockingMetadataError(ctx, err) {
					return err
				}
				feedErr = err
			} else {
				feedErr = nil
			}
		}
	}
	if progress.saved == 0 && progress.deferred > 0 {
		stage = "details"
		return progress.firstDeferred
	}
	if progress.deferred > 0 {
		_ = s.DB.Activity.RecordInformationActivity(ctx, metadataDiagnostic("details", progress.firstDeferred), progress.deferred)
	}
	if feedErr != nil {
		stage = "changes"
		return feedErr
	}
	stage = "storage"
	return s.DB.Metadata.Videos.AIOCompletedSync(ctx, time.Now().Add(syncInterval))
}

// drainAfterFeedFailure keeps an unavailable change list or export from starving
// details already saved in the queue: they are fetched for one bounded slice, and
// the update still fails without advancing the checkpoint of that feed.
func (s *videoSync) drainAfterFeedFailure(ctx context.Context, key string, c model.AIOConfig, status model.AIOStatus, history *operationHistory, stage *string, failed string, feedErr error) error {
	deadline := time.Now().Add(feedFailureDrainWindow(c.SyncMinutes))
	progress := metadataProgress{}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		*stage = "storage"
		jobs, err := s.nextMetadataJobs(ctx, status.RecoveryStartedAt != nil)
		if err != nil {
			return err
		}
		if len(jobs) == 0 {
			break
		}
		*stage = "details"
		history.checkpoint(ctx, *stage)
		if err = s.processMetadataJobs(ctx, key, jobs, history, &progress, c.AutoMatch); err != nil {
			return err
		}
		if !time.Now().Before(deadline) {
			break
		}
	}
	if progress.deferred > 0 {
		_ = s.DB.Activity.RecordInformationActivity(ctx, metadataDiagnostic("details", progress.firstDeferred), progress.deferred)
	}
	*stage = failed
	return feedErr
}

var errMetadataStorage = errors.New("metadata storage unavailable")
