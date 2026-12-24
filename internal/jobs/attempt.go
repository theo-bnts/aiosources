package jobs

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/theo-bnts/aiosources/internal/connectors"
	"github.com/theo-bnts/aiosources/internal/diagnostics"
	"github.com/theo-bnts/aiosources/internal/model"
)

type collectionAttempt struct {
	m               *Manager
	run             model.Run
	policy          model.CollectionPolicy
	deadline        time.Time
	responseErr     error
	boundaryErr     error
	pendingResponse connectors.Response
	responseRetryAt time.Time
	pages           int
	pageSaved       bool
	detail          *model.MetadataCandidate
	detailSaved     bool
	detailFailures  int
	detailFailure   string
}

// maxDetailFailures ends an attempt after this many failures in a row, rather
// than asking for every waiting torrent during an outage.
const maxDetailFailures = 3

// pageDeadline lifts the duration limit until this attempt has saved a page. A
// listing and its details are only saved together, so a page longer than the
// limit would otherwise start over on every attempt. Waits that the source imposes
// keep the limit.
func (a *collectionAttempt) pageDeadline() time.Time {
	if !a.pageSaved {
		return time.Time{}
	}
	return a.deadline
}

func (a *collectionAttempt) applyResponseMetadata(page *model.Page) {
	if a.pendingResponse.StatusCode == 0 && !a.responseRetryAt.After(time.Now()) {
		return
	}
	if page.Metadata == nil {
		page.Metadata = make(map[string]any)
	}
	if a.pendingResponse.StatusCode != 0 {
		page.Metadata["http_status"] = a.pendingResponse.StatusCode
	}
	if !a.responseRetryAt.IsZero() {
		page.Metadata["retry_at"] = a.responseRetryAt.UTC().Format(time.RFC3339Nano)
	}
}

func (a *collectionAttempt) checkQuotaBoundary(ctx context.Context, retryAt time.Time) error {
	deadline := a.pageDeadline()
	if retryAt.After(time.Now()) {
		deadline = a.deadline
	}
	if err := a.m.checkAttempt(ctx, a.run.ID, deadline); err != nil {
		return err
	}
	// Even without a configured threshold, a wait beyond the longest one allowed
	// must not occupy a worker: servers can announce a reset in another unit.
	threshold := cmp.Or(a.policy.MaxQuotaWaitSeconds, model.MaxQuotaWaitSeconds)
	if time.Until(retryAt) > time.Duration(threshold)*time.Second {
		return errQuotaPaused
	}
	return nil
}

func (a *collectionAttempt) persistenceFailure(ctx context.Context, err error) error {
	return persistenceFailure(ctx, err, "run_id", a.run.ID, "provider_id", a.run.ProviderID)
}

func (a *collectionAttempt) saveResponseBoundary(ctx context.Context, page model.Page) error {
	page.Next = a.run.Cursor
	saveCtx := ctx
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		saveCtx, cancel = context.WithTimeout(context.Background(), cleanupTimeout)
		defer cancel()
	}
	saved, err := a.m.db.SavePage(saveCtx, a.run, page, "")
	if err != nil {
		return a.persistenceFailure(ctx, err)
	}
	a.run = saved
	a.pendingResponse, a.responseRetryAt = connectors.Response{}, time.Time{}
	a.m.Notify("run", a.run.ID)
	return nil
}

func (a *collectionAttempt) reserveRequestQuota(ctx context.Context, limits model.RequestLimits) error {
	for {
		if err := a.m.checkAttempt(ctx, a.run.ID, a.pageDeadline()); err != nil {
			return err
		}
		until, err := a.m.db.Runs.ReserveProviderRequest(ctx, a.run.ProviderID, limits)
		if err != nil {
			return a.persistenceFailure(ctx, err)
		}
		if until.IsZero() {
			return nil
		}
		if err := a.m.event(ctx, a.run.ID, "quota_wait", "Configured request quota reached; waiting before the next request", map[string]any{
			"retry_at": until.UTC().Format(time.RFC3339Nano),
		}); err != nil {
			return err
		}
		if err := a.m.waitRateLimit(ctx, a.run.ID, until, a.deadline); err != nil {
			return err
		}
	}
}

func (a *collectionAttempt) onCheckpoint(ctx context.Context, page model.Page) error {
	a.applyResponseMetadata(&page)
	retryAt := a.responseRetryAt
	if err := a.saveResponseBoundary(ctx, page); err != nil {
		return err
	}
	if err := a.checkQuotaBoundary(ctx, retryAt); err != nil {
		return err
	}
	if a.run.PauseReason == model.PauseNoProgress {
		return errNoProgress
	}
	return nil
}

func (a *collectionAttempt) onRateLimited(ctx context.Context, response connectors.Response, retryAt time.Time, retry bool) error {
	page := model.Page{
		Body: response.Body, ContentType: response.Header.Get("Content-Type"), Next: a.run.Cursor,
		Error: "Source rate limit reached",
		Metadata: map[string]any{
			"failure_code": "http", "http_status": response.StatusCode,
		},
	}
	if !retryAt.IsZero() {
		page.Metadata["retry_at"] = retryAt.UTC().Format(time.RFC3339Nano)
	}
	if err := a.saveResponseBoundary(ctx, page); err != nil {
		return err
	}
	if err := a.checkQuotaBoundary(ctx, retryAt); err != nil {
		return err
	}
	if !retry {
		return errQuotaRetries
	}
	return a.m.waitRateLimit(ctx, a.run.ID, retryAt, a.deadline)
}

func (a *collectionAttempt) onTransientFailure(ctx context.Context, response connectors.Response, retryAt time.Time, attempt int, retry bool) error {
	message, failureCode := fmt.Sprintf("Source returned HTTP %d on attempt %d", response.StatusCode, attempt), "http"
	if response.ReadFailure != "" {
		message, failureCode = fmt.Sprintf("%s on attempt %d", diagnostics.FailureMessage(response.ReadFailure), attempt), response.ReadFailure
	}
	if response.UnexpectedHTML {
		message, failureCode = "Source returned HTML instead of JSON after a rate limit", "parse"
	}
	if response.InvalidDocument {
		message, failureCode = fmt.Sprintf("Source HTML detail page was unavailable on attempt %d", attempt), "parse"
	}
	page := model.Page{
		Body: response.Body, ContentType: response.Header.Get("Content-Type"),
		Error: message,
		Metadata: map[string]any{
			"failure_code":  failureCode,
			"retry_attempt": attempt, "retry": retry,
		},
	}
	if response.StatusCode != 0 {
		page.Metadata["http_status"] = response.StatusCode
	}
	if response.InvalidDocument {
		page.Metadata["failure_reason"] = "html_detail_missing"
		page.Metadata["html_phase"], page.Metadata["detail_response"] = "detail", true
	}
	if !retryAt.IsZero() {
		page.Metadata["retry_at"] = retryAt.UTC().Format(time.RFC3339Nano)
	}
	if err := a.saveResponseBoundary(ctx, page); err != nil {
		return err
	}
	// A scheduled full mirror can take thousands of pages. Once its read
	// retries run out, reuse the existing budget continuation on the next
	// tick. Manual imports and an explicit zero-retry policy stay manual.
	retries := a.policy.SourceRetries.Effective().Retries
	continueSync := !retry && retries > 0 && attempt > retries && !retryAt.IsZero() &&
		a.run.Trigger == model.TriggerScheduled && a.run.Config.IsRemoteCatalog() && a.run.Pages > 0
	if !retry && !continueSync {
		if err := a.m.checkAttempt(ctx, a.run.ID, a.deadline); err != nil {
			return err
		}
		return fmt.Errorf("%w; checkpoint unchanged; resume to retry", response.TransientError(attempt))
	}
	if err := a.checkQuotaBoundary(ctx, retryAt); err != nil {
		return err
	}
	if continueSync {
		return fmt.Errorf("%w. %w", response.TransientError(attempt), errSyncRetries)
	}
	return a.m.waitRateLimit(ctx, a.run.ID, retryAt, a.deadline)
}

// deferDetail makes the detail that just failed wait, longer each time, and
// reports whether the attempt can go on with the next one. A rate limit is not
// the failure of a detail.
func (a *collectionAttempt) deferDetail(ctx context.Context, failure string) (bool, error) {
	if a.detail == nil || errors.Is(a.responseErr, errQuotaRetries) {
		return false, nil
	}
	policy, err := a.m.db.Runtime.RuntimeValues(ctx, "metadata_retries")
	if err != nil {
		return false, a.persistenceFailure(ctx, err)
	}
	delay := model.RetryBackoff(a.detail.Attempts, time.Duration(policy["detail_retry_seconds"])*time.Second, time.Duration(policy["detail_retry_max_seconds"])*time.Second)
	if err := a.m.db.Runs.DeferMetadata(ctx, a.run.ProviderID, a.detail.SourceID, delay); err != nil {
		return false, a.persistenceFailure(ctx, err)
	}
	// The archived failure changed the counters of the run.
	if a.run, err = a.m.db.Runs.GetRun(ctx, a.run.ID); err != nil {
		return false, a.persistenceFailure(ctx, err)
	}
	a.detail, a.responseErr, a.boundaryErr = nil, nil, nil
	a.pendingResponse, a.responseRetryAt = connectors.Response{}, time.Time{}
	a.detailFailures++
	a.detailFailure = cmp.Or(a.detailFailure, failure)
	return a.detailFailures < maxDetailFailures, nil
}

func (a *collectionAttempt) buildEnvironment(ctx context.Context, resolved model.SecretResolver) (connectors.Environment, error) {
	environment := connectors.Environment{
		Network:         a.m.network,
		Secrets:         resolved,
		MaxQuotaRetries: &a.policy.MaxQuotaRetries,
		SourceRetries:   a.policy.SourceRetries,
	}
	environment.KnownIDs = func(ctx context.Context, ids []string) (map[string]bool, error) {
		known, err := a.m.db.Known(ctx, a.run.ProviderID, ids, a.run.CreatedAt)
		if err != nil {
			a.boundaryErr = a.persistenceFailure(ctx, err)
		}
		return known, err
	}
	environment.ResponseObserved = func(response connectors.Response, retryAt time.Time) {
		a.pendingResponse, a.responseRetryAt = response, retryAt
	}
	environment.BeforeWait = func(ctx context.Context, until time.Time, held bool) (err error) {
		defer func() { a.boundaryErr = err }()
		deadline := a.pageDeadline()
		if held {
			deadline = a.deadline
		}
		return a.m.waitRateLimit(ctx, a.run.ID, until, deadline)
	}
	if limits := a.run.Config.RequestLimits; limits != nil {
		limitCopy := *limits
		environment.BeforeRequest = func(ctx context.Context) (err error) {
			defer func() { a.boundaryErr = err }()
			return a.reserveRequestQuota(ctx, limitCopy)
		}
	}
	environment.Checkpoint = func(ctx context.Context, page model.Page) (err error) {
		defer func() { a.boundaryErr = err }()
		return a.onCheckpoint(ctx, page)
	}
	environment.RateLimited = func(ctx context.Context, response connectors.Response, retryAt time.Time, retry bool) (err error) {
		defer func() { a.responseErr = err }()
		return a.onRateLimited(ctx, response, retryAt, retry)
	}
	environment.TransientFailure = func(ctx context.Context, response connectors.Response, retryAt time.Time, attempt int, retry bool) (err error) {
		defer func() { a.responseErr = err }()
		return a.onTransientFailure(ctx, response, retryAt, attempt, retry)
	}
	if a.run.Mode == model.ModeMetadata {
		environment.NextMetadata = func(ctx context.Context) (*model.MetadataCandidate, error) {
			var err error
			a.detail, err = a.m.db.Runs.NextMetadata(ctx, a.run.ProviderID)
			if err != nil {
				a.boundaryErr = a.persistenceFailure(ctx, err)
			}
			return a.detail, err
		}
	}
	if a.run.Config.Traversal != nil && a.run.Mode != model.ModeMetadata {
		var err error
		environment.CoverageAttempt, err = a.m.db.Runs.CoverageAttempt(ctx, a.run.ID)
		if err != nil {
			return connectors.Environment{}, a.persistenceFailure(ctx, err)
		}
		environment.ScopeCounts = func(ctx context.Context) (map[string]int64, error) {
			return a.m.db.Runs.ScopeCounts(ctx, a.run.ID)
		}
		environment.ObservedIDs = func(ctx context.Context, ids []string) (map[string]bool, error) {
			return a.m.db.Runs.ObservedIDs(ctx, a.run.ID, ids)
		}
		environment.FilterComplete = func(ctx context.Context, scope string, fingerprints []string) (bool, error) {
			return a.m.db.Runs.FilterComplete(ctx, a.run.ID, scope, fingerprints)
		}
		environment.NextRefreshID = func(ctx context.Context, after, through int64) (int64, error) {
			return a.m.db.Runs.NextRefreshID(ctx, a.run.ID, after, through)
		}
	}
	if a.run.Config.IsRemoteCatalog() {
		var err error
		environment.LocalInstanceID, err = a.m.db.Sharing.CatalogInstanceID(ctx)
		if err != nil {
			return connectors.Environment{}, a.persistenceFailure(ctx, err)
		}
	}
	return environment, nil
}

func (a *collectionAttempt) updateKnownPageStreak(ctx context.Context, page *model.Page, ids []string, completeIDs bool, knownPages int) (int, error) {
	managed, _ := page.Metadata["known_pages_managed"].(bool)
	if a.run.Mode != model.ModeIncremental || a.run.Config.Schedule.KnownPages <= 0 || managed {
		return 0, nil
	}
	allKnown := completeIDs && len(ids) > 0
	if allKnown {
		known, err := a.m.db.Known(ctx, a.run.ProviderID, ids, a.run.CreatedAt)
		if err != nil {
			if archiveErr := a.m.archiveFailure(ctx, a.run, *page, "Known-record lookup failed", "unknown"); archiveErr != nil {
				return knownPages, archiveErr
			}
			return knownPages, a.persistenceFailure(ctx, err)
		}
		for _, id := range ids {
			if !known[id] {
				allKnown = false
				break
			}
		}
	}
	if allKnown {
		knownPages++
	} else {
		knownPages = 0
	}
	page.KnownPageStreak = &knownPages
	if knownPages >= a.run.Config.Schedule.KnownPages {
		page.Done = true
	}
	return knownPages, nil
}

func (a *collectionAttempt) postCommitDecision(ctx context.Context, pageDone bool) (done bool, status model.RunStatus, message string, reason model.PauseReason) {
	if a.run.PauseRequested {
		return true, model.StatusPaused, "Collection manually paused; resume from the last committed checkpoint", model.PauseManual
	}
	if pageDone {
		return true, model.StatusSucceeded, "", ""
	}
	if a.run.PauseReason == model.PauseNoProgress {
		return true, model.StatusPaused, "Useful-progress threshold reached; review run events before resuming", model.PauseNoProgress
	}
	if err := a.checkQuotaBoundary(ctx, a.responseRetryAt); err != nil {
		status, message, reason = stopReason(ctx, err)
		return true, status, message, reason
	}
	if a.run.MaxPages > 0 && a.pages >= a.run.MaxPages {
		if a.run.Mode == model.ModePreview {
			return true, model.StatusSucceeded, "", ""
		}
		if a.run.Trigger == model.TriggerScheduled {
			return true, model.StatusPaused, "Page budget reached; the next scheduled tick will continue this traversal", model.PauseBudget
		}
		return true, model.StatusPaused, "Page budget reached; resume to continue the traversal", model.PauseBudget
	}
	return false, "", "", ""
}
