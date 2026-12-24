package jobs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sort"
	"time"

	"github.com/theo-bnts/aiosources/internal/connectors"
	"github.com/theo-bnts/aiosources/internal/diagnostics"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store"
)

const cleanupTimeout = 15 * time.Second

const coverageFailureMessage = "Source-ID coverage could not be verified against refreshed source totals; review scope counts and the minimum total in run events"

func sourceFailureMessage(page model.Page) string {
	if incomplete, _ := page.Metadata["coverage_incomplete"].(bool); incomplete {
		return coverageFailureMessage
	}
	if reason, ok := page.Metadata["failure_reason"].(string); ok {
		if message := diagnostics.FailureReasonMessage(reason); message != "" {
			return message + "; checkpoint unchanged; review run events for details"
		}
	}
	// Only connector-owned reason codes become public text, never source
	// messages, record values, URLs or credentials.
	switch page.Metadata["recovery_discovery_error"] {
	case "empty":
		return "ID recovery discovery returned no source IDs"
	case "noncanonical_id":
		return "ID recovery discovery returned an invalid numeric source ID"
	}
	if code, _ := page.Metadata["failure_code"].(string); code != "unknown" && diagnostics.ValidFailureCode(code) {
		message := diagnostics.FailureMessage(code)
		if status, ok := page.Metadata["http_status"].(int); ok && status >= 100 && status <= 599 {
			message += fmt.Sprintf(" (HTTP %d)", status)
		}
		return message + ". The last checkpoint is unchanged."
	}
	return "Source response could not be processed"
}

func (m *Manager) worker() {
	defer m.workers.Done()
	backoff := 250 * time.Millisecond
	lastErr := ""
	for {
		if m.ctx.Err() != nil {
			return
		}
		// Capture the generation before claiming, so an enqueue between the
		// empty claim and waiting cannot be lost.
		m.mu.Lock()
		wake := m.work
		m.mu.Unlock()
		if release, ok := m.beginDBWork(); ok {
			run, attempt, err := m.claimNext()
			release()
			if err != nil {
				if m.ctx.Err() != nil {
					return
				}
				detail := store.ErrorDetail(err)
				if detail != lastErr {
					slog.Warn("Could not claim next collection; backing off", "error", detail)
					lastErr = detail
				}
				timer := time.NewTimer(backoff)
				select {
				case <-timer.C:
				case <-m.ctx.Done():
					timer.Stop()
					return
				}
				if backoff < 15*time.Second {
					backoff = min(backoff*2, 15*time.Second)
				}
				continue
			}
			backoff = 250 * time.Millisecond
			lastErr = ""
			if run != nil {
				m.workers.Add(1)
				go func() {
					defer m.workers.Done()
					m.runClaim(*run, attempt)
				}()
				continue
			}
		}
		select {
		case <-m.ctx.Done():
			return
		case <-wake:
		}
	}
}

// claimNext registers the attempt at once: maintenance waits for this call, then
// relies on the registered attempts.
func (m *Manager) claimNext() (*model.Run, *activeAttempt, error) {
	m.mu.Lock()
	held := m.metadataHolds > 0
	m.mu.Unlock()
	claim := m.db.ClaimNext
	if held {
		claim = m.db.ClaimNextImport
	}
	run, err := claim(m.ctx)
	if err != nil || run == nil {
		return nil, nil, err
	}
	return run, m.register(*run), nil
}

func (m *Manager) register(run model.Run) *activeAttempt {
	ctx, cancel := context.WithCancelCause(m.ctx)
	attempt := &activeAttempt{ctx: ctx, cancel: cancel, metadata: run.Mode == model.ModeMetadata, done: make(chan struct{})}
	m.mu.Lock()
	m.active[run.ID] = attempt
	if !m.connected {
		cancel(errNotifications)
	}
	m.mu.Unlock()
	return attempt
}

func (m *Manager) runClaim(run model.Run, attempt *activeAttempt) {
	ctx := attempt.ctx
	defer func() {
		attempt.cancel(nil)
		m.mu.Lock()
		if m.active[run.ID] == attempt {
			delete(m.active, run.ID)
		}
		m.mu.Unlock()
		close(attempt.done)
	}()

	status, message, reason := func() (status model.RunStatus, message string, reason model.PauseReason) {
		// Even an unexpected adapter panic must release the provider lock.
		defer func() {
			if value := recover(); value != nil {
				slog.Error("Collection adapter panic", "run_id", run.ID, "provider_id", run.ProviderID, "panic_type", fmt.Sprintf("%T", value))
				status, message, reason = model.StatusFailed, "Collection adapter failed unexpectedly", ""
			}
		}()
		return m.collect(ctx, run)
	}()
	if ctx.Err() != nil {
		status, message, reason = interrupted(ctx)
	}
	var err error
	recoveryAttempted := false
	if status == model.StatusSucceeded {
		// Publishing a full catalogue is collection work, not bounded cleanup.
		// Keep it cancellable without imposing the shutdown cleanup deadline.
		_, err = m.db.FinishRun(ctx, run.ID, status, message, reason)
		if err != nil && ctx.Err() != nil {
			// FinishRun rolled back and released its lease. Recover the durable
			// checkpoint so shutdown/cancellation cannot strand a running row.
			recoveryAttempted = true
			cleanup, release := context.WithTimeout(context.Background(), cleanupTimeout)
			err = m.recoverInterrupted(cleanup)
			release()
		}
	} else {
		cleanup, release := context.WithTimeout(context.Background(), cleanupTimeout)
		_, err = m.db.FinishRun(cleanup, run.ID, status, message, reason)
		release()
	}
	if err != nil && m.ctx.Err() == nil {
		// FinishRun releases its owned advisory connection even on failure.
		// Schedule non-blocking recovery for interrupted/transient failures, or
		// mark deterministic finalization failures on this run instead of stopping the service.
		detail := store.ErrorDetail(err)
		if recoveryAttempted || store.IsTransientError(err) {
			slog.Warn("Could not finalize collection; scheduling recovery",
				"run_id", run.ID, "provider_id", run.ProviderID, "error", detail)
			m.signalDelayedRecovery()
		} else {
			slog.Error("Could not finalize collection; marking run failed",
				"run_id", run.ID, "provider_id", run.ProviderID, "error", detail)
			cleanup, release := context.WithTimeout(context.Background(), cleanupTimeout)
			failErr := m.db.Runs.FailOrphanedRun(cleanup, run.ID, "Collection could not be finalized; review logs and resume")
			release()
			if failErr != nil {
				m.signalDelayedRecovery()
			}
		}
	}
	if err == nil && errors.Is(context.Cause(ctx), errNotifications) {
		// Reconnection may have recovered before this attempt released its
		// provider lease. Reconcile once more after its durable finish; the
		// observer retains this wake-up while its subscription is reconnecting.
		m.signalRecovery()
	} else if err == nil && reason == model.PauseInterrupted && m.ctx.Err() == nil {
		// The change subscription survived, so nothing else would resume this run.
		m.signalDelayedRecovery()
	}
	m.notifyRun(run.ID)
}

func (m *Manager) collect(ctx context.Context, run model.Run) (status model.RunStatus, message string, reason model.PauseReason) {
	run, err := m.applyDefinition(ctx, run)
	if err != nil {
		return stopReason(ctx, err)
	}
	attempt := &collectionAttempt{m: m, run: run, policy: run.EffectivePolicy()}
	if attempt.policy.MaxDurationSeconds > 0 {
		attempt.deadline = time.Now().Add(time.Duration(attempt.policy.MaxDurationSeconds) * time.Second)
	}
	if err := m.checkControl(ctx, attempt.run.ID, true); err != nil {
		return stopReason(ctx, err)
	}
	if attempt.run.TraversalDone {
		// The final page and staging committed before a previous attempt
		// stopped. Publish that checkpoint rather than fetching it again.
		return model.StatusSucceeded, "", ""
	}
	if attempt.run.Mode == model.ModeMetadata && len(attempt.run.MetadataFields()) == 0 {
		// The empty detail selection is still a completed durable traversal.
		// Commit it before FinishRun, without requesting discarded information.
		if _, err := m.db.SavePage(ctx, attempt.run, model.Page{Done: true, Next: attempt.run.Cursor}, ""); err != nil {
			return stopReason(ctx, attempt.persistenceFailure(ctx, err))
		}
		return model.StatusSucceeded, "", ""
	}
	resolved, err := m.secrets(ctx, attempt.run.Config)
	if err != nil {
		if eventErr := m.event(ctx, attempt.run.ID, "source_error", "Source credentials are unavailable", map[string]any{"failure_code": "configuration"}); eventErr != nil {
			return stopReason(ctx, eventErr)
		}
		return stopReason(ctx, err)
	}
	environment, err := attempt.buildEnvironment(ctx, resolved)
	if err != nil {
		return stopReason(ctx, err)
	}
	retryAt, err := m.db.Runs.RunRetryAt(ctx, attempt.run.ID)
	if err != nil {
		return stopReason(ctx, attempt.persistenceFailure(ctx, err))
	}
	// Explicit Resume accepts the existing cooldown; the long-wait threshold
	// applies only to newly received quota responses, not this durable hold.
	if err := m.waitRateLimit(ctx, attempt.run.ID, retryAt, attempt.deadline); err != nil {
		return stopReason(ctx, err)
	}
	source, err := connectors.New(ctx, attempt.run.ConnectorConfig(), attempt.run.Mode, environment)
	if err != nil {
		if source != nil {
			_ = source.Close()
		}
		if attempt.responseErr != nil {
			return stopReason(ctx, attempt.responseErr)
		}
		if attempt.boundaryErr != nil {
			return stopReason(ctx, attempt.boundaryErr)
		}
		code := connectors.FailureCode(err)
		if code == "unknown" {
			code = "configuration"
		}
		if eventErr := m.event(ctx, attempt.run.ID, "source_error", "Source initialization failed", map[string]any{"failure_code": code}); eventErr != nil {
			return stopReason(ctx, eventErr)
		}
		return stopReason(ctx, errors.New("Source initialization failed"))
	}
	defer func() {
		if err := source.Close(); err != nil && (status == model.StatusSucceeded || status == model.StatusPaused) {
			status, message, reason = model.StatusFailed, "Source resources could not be released", ""
		}
	}()
	if err := m.event(ctx, attempt.run.ID, "started", "Collection attempt started", map[string]any{
		"mode": attempt.run.Mode, "committed_pages": attempt.run.Pages, "max_pages": attempt.run.MaxPages,
	}); err != nil {
		return stopReason(ctx, err)
	}

	for {
		status, message, reason = m.traverse(ctx, attempt, source)
		if status != model.StatusFailed {
			break
		}
		// One failing detail must not end the enrichment of the torrents that
		// follow it.
		more, err := attempt.deferDetail(ctx, message)
		if err != nil {
			return stopReason(ctx, err)
		}
		if !more {
			return status, message, reason
		}
	}
	if status == model.StatusSucceeded && attempt.detailFailure != "" && !attempt.detailSaved {
		return model.StatusFailed, attempt.detailFailure, ""
	}
	return status, message, reason
}

// traverse fetches and commits pages until the attempt ends or a page fails.
func (m *Manager) traverse(ctx context.Context, attempt *collectionAttempt, source connectors.Connector) (model.RunStatus, string, model.PauseReason) {
	knownPages := attempt.run.KnownPageStreak
	for {
		if err := m.checkAttempt(ctx, attempt.run.ID, attempt.pageDeadline()); err != nil {
			return stopReason(ctx, err)
		}
		page, fetchErr := source.Fetch(ctx, attempt.run.Cursor)
		if attempt.responseErr != nil {
			return stopReason(ctx, attempt.responseErr)
		}
		if attempt.boundaryErr != nil {
			if attempt.pendingResponse.StatusCode != 0 {
				attempt.applyResponseMetadata(&page)
				if err := m.archiveFailure(ctx, attempt.run, page, "Source request stopped at a response boundary", connectors.FailureCode(fetchErr)); err != nil {
					return stopReason(ctx, err)
				}
			}
			return stopReason(ctx, attempt.boundaryErr)
		}
		attempt.applyResponseMetadata(&page)
		if fetchErr != nil || page.Error != "" || ctx.Err() != nil {
			code := connectors.FailureCode(fetchErr)
			if metadataCode, ok := page.Metadata["failure_code"].(string); code == "unknown" && ok && diagnostics.ValidFailureCode(metadataCode) {
				code = metadataCode
			}
			if page.Metadata == nil {
				page.Metadata = make(map[string]any)
			}
			page.Metadata["failure_code"] = code
			failure := sourceFailureMessage(page)
			if ctx.Err() != nil {
				failure = "Source request was interrupted"
			}
			if err := m.archiveFailure(ctx, attempt.run, page, failure, code); err != nil {
				return stopReason(ctx, err)
			}
			return stopReason(ctx, errors.New(failure))
		}
		if len(page.Next) > 0 && !json.Valid(page.Next) {
			if err := m.archiveFailure(ctx, attempt.run, page, "Source returned an invalid continuation checkpoint", "parse"); err != nil {
				return stopReason(ctx, err)
			}
			return model.StatusFailed, "Source returned an invalid continuation checkpoint", ""
		}
		if !page.Done && !advances(attempt.run.Cursor, page.Next) {
			if err := m.archiveFailure(ctx, attempt.run, page, "Pagination did not advance", "stalled"); err != nil {
				return stopReason(ctx, err)
			}
			return model.StatusFailed, "Pagination did not advance", ""
		}

		fingerprint, ids, completeIDs := pageFingerprint(page)
		var err error
		knownPages, err = attempt.updateKnownPageStreak(ctx, &page, ids, completeIDs, knownPages)
		if err != nil {
			return stopReason(ctx, err)
		}
		if err := m.checkControl(ctx, attempt.run.ID, false); err != nil {
			if archiveErr := m.archiveFailure(ctx, attempt.run, page, "Collection was interrupted before checkpoint commit", "unknown"); archiveErr != nil {
				return stopReason(ctx, archiveErr)
			}
			return stopReason(ctx, err)
		}
		// Persist preview completion with its last budgeted page. A crash
		// between SavePage and FinishRun must not fetch a fourth page.
		if attempt.run.Mode == model.ModePreview && attempt.run.MaxPages > 0 && attempt.pages+1 >= attempt.run.MaxPages {
			for _, record := range page.Items {
				if !record.Auxiliary {
					page.Done = true
					break
				}
			}
		}
		committed, err := m.db.SavePage(ctx, attempt.run, page, fingerprint)
		if errors.Is(err, model.ErrStalled) {
			// Store has already retained this rejected response as an errored
			// attempt without advancing its successful checkpoint.
			return model.StatusFailed, "Pagination repeated source identities", ""
		}
		if err != nil {
			return stopReason(ctx, attempt.persistenceFailure(ctx, err))
		}
		if attempt.run.Mode == model.ModeMetadata && committed.Errors > attempt.run.Errors {
			return model.StatusFailed, "Metadata records could not be represented in database fields; correct the source data before resuming", ""
		}
		if attempt.run.Config.IsRemoteCatalog() && committed.Errors > attempt.run.Errors {
			return model.StatusFailed, "Remote catalogue records could not be retained faithfully", ""
		}
		if attempt.run.Mode == model.ModeFull && committed.Errors > attempt.run.Errors && (!attempt.run.Config.RejectsInvalidHTMLRecords() || committed.Pages == attempt.run.Pages) {
			return model.StatusFailed, "Full catalogue records could not be retained faithfully; correct the source data before resuming", ""
		}
		attempt.pages += committed.Pages - attempt.run.Pages
		attempt.run, attempt.pageSaved = committed, true
		if attempt.detail != nil {
			attempt.detail, attempt.detailSaved, attempt.detailFailures = nil, true, 0
		}
		attempt.pendingResponse = connectors.Response{}
		m.Notify("run", attempt.run.ID)
		if done, s, msg, r := attempt.postCommitDecision(ctx, page.Done); done {
			return s, msg, r
		}
	}
}

func (m *Manager) checkControl(ctx context.Context, id string, pauseBoundary bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	run, err := m.db.Runs.GetRun(ctx, id)
	if err != nil {
		return persistenceFailure(ctx, err, "run_id", id)
	}
	if run.CancelRequested || run.Status != model.StatusRunning {
		return errCancelled
	}
	if !pauseBoundary {
		return nil
	}
	if run.PauseRequested {
		return errPaused
	}
	if run.Mode == model.ModeMetadata && !m.wantsMetadata(run) {
		return errNotWanted
	}
	if _, changed := m.changedDefinition(run); changed {
		return errYielded
	}
	if run.Mode == model.ModeMetadata {
		yields, err := m.db.Runs.MetadataYields(ctx, run.ProviderID)
		if err != nil {
			return persistenceFailure(ctx, err, "run_id", id)
		}
		if yields {
			return errYielded
		}
	}
	return nil
}

// Duration limits stop only at committed boundaries; they never cancel the
// request that is producing the next archive or atomic catalogue publication.
func (m *Manager) checkAttempt(ctx context.Context, id string, deadline time.Time) error {
	if err := m.checkControl(ctx, id, true); err != nil {
		return err
	}
	if !deadline.IsZero() && !time.Now().Before(deadline) {
		return errDuration
	}
	return nil
}

// Response cooldown is a committed boundary, not an in-flight request:
// Pause must remain responsive, and Resume reuses the archived deadline.
func (m *Manager) waitRateLimit(ctx context.Context, id string, until, deadline time.Time) error {
	if err := m.checkAttempt(ctx, id, deadline); err != nil {
		return err
	}
	if !until.After(time.Now()) {
		return nil
	}
	wake := until
	if !deadline.IsZero() && deadline.Before(wake) {
		wake = deadline
	}
	timer := time.NewTimer(time.Until(wake))
	defer timer.Stop()
	// Local Pause/Cancel and cross-process LISTEN/NOTIFY wake waitRateLimit
	// immediately via controlSignal; a coarse fallback ticker covers edge cases
	// when LISTEN is reconnecting.
	fallback := time.NewTicker(2 * time.Second)
	defer fallback.Stop()
	for {
		controlCh := m.controlSignal()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return m.checkAttempt(ctx, id, deadline)
		case <-controlCh:
			if err := m.checkAttempt(ctx, id, deadline); err != nil {
				return err
			}
		case <-fallback.C:
			if err := m.checkAttempt(ctx, id, deadline); err != nil {
				return err
			}
		}
	}
}

func (m *Manager) archiveFailure(ctx context.Context, run model.Run, page model.Page, message, code string) error {
	if !diagnostics.ValidFailureCode(code) {
		code = "unknown"
	}
	if page.Metadata == nil {
		page.Metadata = make(map[string]any)
	}
	if page.Metadata["coverage_incomplete"] == true || page.Metadata["recovery_discovery_error"] == "empty" || page.Metadata["recovery_discovery_error"] == "noncanonical_id" {
		message = sourceFailureMessage(page)
	}
	page.Metadata["failure_code"] = code
	page.Error = message
	page.Next = run.Cursor
	page.Done = false
	page.KnownPageStreak = nil
	// Retain the failed observation and diagnostics before acknowledging
	// cancellation, without persisting its payload or advancing the checkpoint.
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), cleanupTimeout)
		defer cancel()
	}
	if len(page.Body) == 0 && len(page.Items) == 0 {
		data := map[string]any{"failure_code": code}
		diagnostics.CopyFailureDiagnostics(data, page.Metadata)
		if incomplete, _ := page.Metadata["coverage_incomplete"].(bool); incomplete {
			data["coverage_incomplete"] = true
			// These maps contain connector-produced counts only, not upstream
			// messages or arbitrary metadata. Scope IDs came from the validated
			// source configuration.
			for _, key := range []string{"coverage_expected", "coverage_observed"} {
				if counts, ok := page.Metadata[key].(map[string]int64); ok && run.Config.Traversal != nil {
					safe := make(map[string]int64, len(counts))
					for _, scope := range run.Config.Traversal.Scopes {
						if count, exists := counts[scope.ID]; exists && count >= 0 {
							safe[scope.ID] = count
						}
					}
					data[key] = safe
				}
			}
			if run.Config.Traversal != nil && run.Config.Traversal.MinimumTotal > 0 {
				data["minimum_total"] = run.Config.Traversal.MinimumTotal
			}
			return m.event(ctx, run.ID, "source_error", message, data)
		}
		if data["failure_reason"] != nil || code != "unknown" {
			return m.event(ctx, run.ID, "source_error", sourceFailureMessage(page), data)
		}
		return m.event(ctx, run.ID, "source_error", "Source request failed before a response could be retained", data)
	}
	if _, err := m.db.SavePage(ctx, run, page, ""); err != nil {
		return persistenceFailure(ctx, err, "run_id", run.ID, "provider_id", run.ProviderID)
	}
	m.Notify("run", run.ID)
	return nil
}

func (m *Manager) event(ctx context.Context, id, kind, message string, data map[string]any) error {
	if _, err := m.db.Runs.AddEvent(ctx, id, kind, message, data); err != nil {
		return persistenceFailure(ctx, err, "run_id", id)
	}
	m.Notify("run", id)
	return nil
}

// persistenceFailure logs the safe detail of a database error, which the run
// history never shows. It separates an outage, which automatic recovery can
// outlast, from an error that every new attempt would meet again.
func persistenceFailure(ctx context.Context, err error, attributes ...any) error {
	if ctx.Err() != nil {
		return errPersistence
	}
	slog.Warn("Collection database operation failed", append(attributes, "error", store.ErrorDetail(err))...)
	if store.IsTransientError(err) || errors.Is(err, model.ErrBusy) || errors.Is(err, model.ErrConflict) {
		return errPersistence
	}
	return errUnsaved
}

func interrupted(ctx context.Context) (model.RunStatus, string, model.PauseReason) {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errCancelled):
		return model.StatusCancelled, "", ""
	case errors.Is(cause, errYielded):
		return model.StatusQueued, "", ""
	case errors.Is(cause, errNotifications), errors.Is(cause, errPersistence):
		return model.StatusPaused, "Collection persistence was interrupted", model.PauseInterrupted
	default:
		return model.StatusPaused, "Collection interrupted; resume from the last committed checkpoint", model.PauseInterrupted
	}
}

func stopReason(ctx context.Context, err error) (model.RunStatus, string, model.PauseReason) {
	if ctx.Err() != nil {
		return interrupted(ctx)
	}
	switch {
	case errors.Is(err, errCancelled):
		return model.StatusCancelled, "", ""
	case errors.Is(err, errYielded):
		return model.StatusQueued, "", ""
	case errors.Is(err, errNotWanted):
		return model.StatusSucceeded, "", ""
	case errors.Is(err, errPaused):
		return model.StatusPaused, "Collection manually paused; resume from the last committed checkpoint", model.PauseManual
	case errors.Is(err, errQuotaPaused):
		return model.StatusPaused, "Source quota wait exceeds the automatic limit; resume to honor the remaining cooldown", model.PauseQuota
	case errors.Is(err, errSyncRetries):
		return model.StatusPaused, err.Error(), model.PauseBudget
	case errors.Is(err, errDuration):
		return model.StatusPaused, "Attempt duration budget reached; resume to continue the traversal", model.PauseBudget
	case errors.Is(err, errNoProgress):
		return model.StatusPaused, "Useful-progress threshold reached; review run events before resuming", model.PauseNoProgress
	case errors.Is(err, errSecrets):
		return model.StatusFailed, "A required secret is unavailable", ""
	case errors.Is(err, errPersistence):
		return model.StatusPaused, "Collection persistence was interrupted", model.PauseInterrupted
	default:
		// The only other inputs are fixed messages constructed inside this package.
		return model.StatusFailed, err.Error(), ""
	}
}

func advances(previous, next json.RawMessage) bool {
	next = bytes.TrimSpace(next)
	if len(next) == 0 || bytes.Equal(next, []byte("null")) {
		return false
	}
	var oldState, newState any
	decode := func(raw json.RawMessage, state *any) error {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		return decoder.Decode(state)
	}
	if decode(next, &newState) != nil {
		return false
	}
	if len(previous) == 0 || decode(previous, &oldState) != nil {
		return true
	}
	return !reflect.DeepEqual(oldState, newState)
}

// Identity sets, not counts, item order, output projection or volatile fields,
// define repeats. Explicit adapter scopes distinguish independent traversals.
func pageFingerprint(page model.Page) (string, []string, bool) {
	identities := make(map[string]struct{}, len(page.Items))
	complete := true
	identified := true
	for _, item := range page.Items {
		if item.Auxiliary {
			continue
		}
		if item.SourceID == "" {
			complete = false
			identified = false
			continue
		}
		identities[item.SourceID] = struct{}{}
		if item.Error != "" {
			complete = false
		}
	}
	ids := make([]string, 0, len(identities))
	for id := range identities {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if len(ids) == 0 || !identified {
		if page.FallbackFingerprint != "" {
			scope, _ := page.Metadata["fingerprint_scope"].(string)
			return "fallback:" + scope + ":" + page.FallbackFingerprint, ids, complete
		}
		return "", ids, complete
	}
	hash := sha256.New()
	var length [8]byte
	writePart := func(value string) {
		binary.BigEndian.PutUint64(length[:], uint64(len(value)))
		_, _ = hash.Write(length[:])
		_, _ = hash.Write([]byte(value))
	}
	scope, _ := page.Metadata["fingerprint_scope"].(string)
	writePart(scope)
	for _, id := range ids {
		writePart(id)
	}
	return hex.EncodeToString(hash.Sum(nil)), ids, complete
}
