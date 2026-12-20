package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"

	"github.com/theo-bnts/aiosources/internal/model"
)

// Refresh root totals between finite numeric ranges, even when the listing
// cannot expose its largest ID. Range exhaustion is never proof of completion.
const windowRecoverySpan = 1000

// Each checkpoint names the next network operation. In particular a successful
// resolver response is committed before its detail request can begin.
type windowCursor struct {
	Version         int      `json:"version"`
	Phase           string   `json:"phase"`
	Scope           int      `json:"scope,omitempty"`
	Page            int      `json:"page,omitempty"`
	Partition       int      `json:"partition,omitempty"`
	Value           int      `json:"value,omitempty"`
	Variant         int      `json:"variant,omitempty"`
	Option          int      `json:"option,omitempty"`
	Options         []string `json:"options,omitempty"`
	Ends            []int    `json:"ends"`
	Totals          []int64  `json:"totals"`
	Recovery        bool     `json:"recovery,omitempty"`
	NextID          int64    `json:"next_id,omitempty"`
	MaxID           int64    `json:"max_id,omitempty"`
	RecheckAfter    int64    `json:"recheck_after,omitempty"`
	RecheckID       int64    `json:"recheck_id,omitempty"`
	Pending         string   `json:"pending,omitempty"`
	Round           int      `json:"round,omitempty"`
	Refresh         []int    `json:"refresh,omitempty"`
	Contracted      []int    `json:"contracted,omitempty"`
	Catchup         bool     `json:"catchup,omitempty"`
	CatchupRound    int      `json:"catchup_round,omitempty"`
	CatchupDeficits []int64  `json:"catchup_deficits,omitempty"`
	Attempt         string   `json:"attempt,omitempty"`
	Generation      int64    `json:"generation,omitempty"`
}

type windowJSONConnector struct {
	provider           model.Provider
	client             *Client
	env                Environment
	unit               string
	resolver           *regexp.Regexp
	checkedFilterQuery string
}

func newWindowJSON(ctx context.Context, p model.Provider, mode model.RunMode, env Environment) (Connector, error) {
	p = providerDefaults(p)
	if err := validateWindowJSON(p); err != nil {
		return nil, err
	}
	ordered := mode == model.ModeIncremental && p.Traversal.IDRecovery != nil && p.Schedule.KnownPages > 0
	if mode == model.ModeMetadata && env.MetadataCandidates == nil {
		return nil, errors.New("JSON metadata collection requires published catalogue candidates")
	}
	if ordered && env.KnownIDs == nil {
		return nil, errors.New("ordered JSON incremental requires prior-run source-ID membership")
	}
	if !ordered && mode != model.ModeMetadata {
		if env.ScopeCounts == nil || env.ObservedIDs == nil {
			return nil, errors.New("bounded JSON traversal requires committed scope counts and source-ID membership")
		}
		if p.Traversal.IDRecovery != nil && env.NextRefreshID == nil {
			return nil, errors.New("numeric JSON recovery requires committed scope refresh candidates")
		}
		if p.Traversal.Options != nil && len(p.Traversal.QueryVariants) > 0 && env.FilterComplete == nil {
			return nil, errors.New("option query variants require committed filter coverage")
		}
	}
	client, err := NewClient(ctx, p, env)
	if err != nil {
		return nil, err
	}
	// Preserve every HTTP response boundary, including quota failures.
	client.returnEveryResponse = true
	unit, _ := publishedAtUnit(p)
	c := &windowJSONConnector{provider: p, client: client, env: env, unit: unit}
	if p.Traversal.IDRecovery != nil {
		resolver, err := regexp.Compile(p.Traversal.IDRecovery.ResolvePattern)
		if err != nil {
			_ = client.Close()
			return nil, errors.New("traversal.id_recovery.resolve_pattern must be a valid regular expression")
		}
		c.resolver = resolver
	}
	if mode == model.ModeMetadata {
		return &metadataJSONConnector{windowJSONConnector: c}, nil
	}
	if ordered {
		return &orderedJSONConnector{windowJSONConnector: c}, nil
	}
	return c, nil
}

func (c *windowJSONConnector) Close() error { return c.client.Close() }

func (c *windowJSONConnector) Fetch(ctx context.Context, checkpoint json.RawMessage) (model.Page, error) {
	var state windowCursor
	if len(checkpoint) == 0 {
		state = c.initialState()
	} else {
		if err := decodeJSON(checkpoint, &state); err != nil || !c.validState(state) {
			return model.Page{}, errors.New("invalid bounded JSON continuation state")
		}
	}
	if state.Recovery && state.NextID > 0 && state.NextID < state.MaxID && (state.Phase == "reconcile" || state.Phase == "check" || state.Phase == "discover") {
		// Older checkpoints kept the unvisited range end after an early
		// coverage match. Do not skip that tail if refreshed totals grow.
		state.MaxID = state.NextID - 1
		if c.provider.Traversal.TotalMode == "at_least" {
			state.RecheckAfter = min(state.RecheckAfter, state.MaxID)
		}
	}
	if state.Version < 3 && state.Phase != "detail" {
		// Finish an already-resolved detail before upgrading its checkpoint.
		// Older recovery loops never tried additive catch-up; recheck roots
		// once and keep only the completed portion of an active numeric range.
		if state.Phase == "resolve" && state.RecheckID == 0 {
			state.MaxID = state.NextID - 1
		}
		state.Version = 3
		if state.Recovery {
			state.Round = 0
		}
		if state.Recovery || state.Phase == "reconcile" || state.Phase == "check" {
			c.reconcile(&state)
		}
	}
	if c.env.CoverageAttempt != "" && state.Attempt != c.env.CoverageAttempt {
		state.Attempt = c.env.CoverageAttempt
		state.Generation++
		if state.Generation <= 0 {
			return model.Page{}, errors.New("bounded JSON continuation generation exhausted")
		}
		state.Round = 0
		state.CatchupRound, state.CatchupDeficits = 0, nil
		if state.Phase == "check" || state.Phase == "reconcile" {
			state.Contracted, state.Refresh = nil, nil
			state.RecheckAfter = 0
			c.reconcile(&state)
		}
	}
	page := windowPage(checkpoint, state)
	if state.Phase == "done" {
		page.Done = true
		return page, nil
	}
	counts, err := c.env.ScopeCounts(ctx)
	if err != nil {
		return windowFail(page, err)
	}
	// Old checkpoints may already be scanning numeric IDs for a category whose
	// whole response fits on one page. Recheck that response before continuing
	// the scan; an upstream reclassification can make its old target impossible.
	if c.provider.Traversal.TotalMode == "at_least" && state.Recovery && state.CatchupRound == 0 && (state.Phase == "resolve" || state.Phase == "recheck" || state.Phase == "discover") {
		for i, scope := range c.provider.Traversal.Scopes {
			if state.Totals[i] <= int64(c.provider.PageSize) && counts[scope.ID] < state.Totals[i] {
				c.reconcile(&state)
				break
			}
		}
	}
	c.seek(&state, counts)
	page = windowPage(checkpoint, state)
	if state.Phase == "check" {
		expected, observed := make(map[string]int64), make(map[string]int64)
		atLeast := c.provider.Traversal.TotalMode == "at_least"
		// A resumed root sweep may carry an unfinished numeric range. Only
		// its visited prefix may seed the next bounded discovery range.
		if atLeast && state.Recovery && state.NextID > 0 && state.NextID < state.MaxID {
			state.MaxID = state.NextID - 1
			state.RecheckAfter = min(state.RecheckAfter, state.MaxID)
		}
		complete := c.coverage(state, counts)
		var invalidated []int
		if !atLeast {
			invalidated = append(invalidated, state.Contracted...)
		}
		// Strict reconciliation can repeat affected listing views. at_least
		// keeps accepted evidence and checks small roots before numeric recovery.
		var missing []int
		minimumRemaining := int64(c.provider.Traversal.MinimumTotal)
		for i, scope := range c.provider.Traversal.Scopes {
			expected[scope.ID], observed[scope.ID] = state.Totals[i], counts[scope.ID]
			if !atLeast && observed[scope.ID] > expected[scope.ID] && !slices.Contains(invalidated, i) {
				invalidated = append(invalidated, i)
			}
			if observed[scope.ID] < expected[scope.ID] && (!atLeast || (c.provider.Traversal.IDRecovery != nil && expected[scope.ID] <= int64(c.provider.PageSize))) {
				missing = append(missing, i)
			}
			if minimumRemaining > 0 {
				if expected[scope.ID] >= minimumRemaining {
					minimumRemaining = 0
				} else {
					minimumRemaining -= expected[scope.ID]
				}
			}
		}
		page.Metadata["coverage_expected"], page.Metadata["coverage_observed"] = expected, observed
		if minimumRemaining > 0 {
			page.Metadata["minimum_total"] = c.provider.Traversal.MinimumTotal
			page.Metadata["coverage_incomplete"] = true
			return windowFail(page, fmt.Errorf("%w: root totals are below the configured visibility minimum", model.ErrStalled))
		}
		if complete && len(invalidated) == 0 {
			state.Phase = "done"
			return windowNext(page, state)
		}
		enumerate := invalidated
		catchup := len(invalidated) == 0
		if catchup {
			for _, index := range missing {
				gap := state.Totals[index] - counts[c.provider.Traversal.Scopes[index].ID]
				if c.provider.Traversal.IDRecovery == nil || len(state.CatchupDeficits) == 0 || state.CatchupDeficits[index] == 0 || gap < state.CatchupDeficits[index] {
					enumerate = append(enumerate, index)
				}
			}
		}
		roundAvailable := state.Round < 3
		if catchup {
			roundAvailable = state.CatchupRound < 3
		}
		if len(enumerate) > 0 && roundAvailable {
			// Contraction/excess retires stale evidence. A deficit instead
			// gets a bounded additive pass before numeric recovery, including
			// filters skipped when an older root total appeared satisfied.
			state.Catchup = catchup
			if catchup {
				state.CatchupRound++
				if len(state.CatchupDeficits) == 0 {
					state.CatchupDeficits = make([]int64, len(state.Totals))
				}
				for _, index := range enumerate {
					state.CatchupDeficits[index] = state.Totals[index] - counts[c.provider.Traversal.Scopes[index].ID]
				}
				page.Metadata["coverage_catchup_round"] = state.CatchupRound
			} else {
				state.Round++
			}
			state.Refresh, state.Contracted = enumerate, nil
			state.Phase, state.Scope, state.Page = "root", 0, c.provider.Pagination.Start
			// Re-enumeration invalidates only these scopes, not the numeric
			// frontier. Revisit their older candidates separately.
			if !catchup {
				state.RecheckAfter, state.RecheckID = 0, 0
			}
			state.Options, state.Pending = nil, ""
			state.Option, state.Variant = 0, 0
			c.resetPartitions(&state)
			var catchupScopes []string
			for _, index := range enumerate {
				id := c.provider.Traversal.Scopes[index].ID
				if slices.Contains(invalidated, index) {
					page.RefreshScopes = append(page.RefreshScopes, id)
				} else {
					catchupScopes = append(catchupScopes, id)
				}
			}
			if len(page.RefreshScopes) > 0 {
				page.Metadata["coverage_refresh_scopes"] = page.RefreshScopes
			}
			if len(catchupScopes) > 0 {
				page.Metadata["coverage_catchup_scopes"] = catchupScopes
			}
			page.Metadata["coverage_round"] = state.Round
			return windowNext(page, state)
		}
		coverageMismatch := "source-ID coverage differs from refreshed root totals"
		if atLeast {
			coverageMismatch = "source-ID coverage is below the initial root targets"
		}
		if len(invalidated) > 0 || c.provider.Traversal.IDRecovery == nil {
			page.Metadata["coverage_incomplete"] = true
			return windowFail(page, fmt.Errorf("%w: %s", model.ErrStalled, coverageMismatch))
		}
		if state.Recovery && state.RecheckAfter < state.MaxID {
			state.Phase = "recheck"
			return windowNext(page, state)
		}
		if state.Recovery && state.MaxID == math.MaxInt64 {
			page.Metadata["coverage_incomplete"] = true
			return windowFail(page, fmt.Errorf("%w: %s", model.ErrStalled, coverageMismatch))
		}
		// Numeric progress is not a retry of the same reconciliation. A
		// listing maximum is only a hint: missing IDs can lie beyond it,
		// even when root totals are unchanged and refresh rounds are spent.
		state.Phase, state.Recovery = "discover", true
		return windowNext(page, state)
	}
	if state.Phase == "recheck" {
		after := max(state.RecheckAfter, int64(c.provider.Traversal.IDRecovery.First)-1)
		id, err := c.env.NextRefreshID(ctx, after, state.MaxID)
		if err != nil {
			return windowFail(page, err)
		}
		if id == 0 {
			state.RecheckAfter, state.Phase = state.MaxID, "check"
			return windowNext(page, state)
		}
		if id <= after || id > state.MaxID {
			return windowFail(page, errors.New("invalid scope refresh identity"))
		}
		state.RecheckID, state.Phase = id, "resolve"
	}
	if state.Phase == "resolve" && state.RecheckID == 0 {
		// This fixed-size lookup never becomes a checkpoint-sized ID collection.
		const batchSize = 100
		n := state.MaxID - state.NextID + 1
		if n > batchSize {
			n = batchSize
		}
		ids := make([]string, int(n))
		for i := range ids {
			ids[i] = strconv.FormatInt(state.NextID+int64(i), 10)
		}
		known, err := c.env.ObservedIDs(ctx, ids)
		if err != nil {
			return windowFail(page, err)
		}
		skipped := 0
		for _, id := range ids {
			if !known[id] {
				break
			}
			skipped++
			c.advanceID(&state)
			if state.Phase != "resolve" {
				break
			}
		}
		if state.Phase != "resolve" || skipped == len(ids) {
			return windowNext(page, state)
		}
	}
	request, err := c.request(state)
	if err != nil {
		return windowFail(page, err)
	}
	fingerprint := c.fingerprint(state, request)
	if state.Phase == "options_list" && c.env.FilterComplete != nil {
		complete, err := c.filterComplete(ctx, state, fingerprint)
		if err != nil {
			return windowFail(page, err)
		}
		if complete {
			page.Metadata["coverage_option_complete"] = state.Options[state.Option]
			page.Metadata["coverage_option_scope"] = c.provider.Traversal.Scopes[state.Scope].ID
			state.Option++
			state.Variant, state.Page = -1, c.provider.Pagination.Start
			return windowNext(page, state)
		}
	}
	if state.Phase == "resolve" || state.Phase == "detail" {
		page.Position = state.Phase + ":" + strconv.FormatInt(state.recoveryID(), 10)
		page.Metadata["recovery_id"] = state.recoveryID()
		if state.RecheckID > 0 {
			page.Metadata["recovery_recheck"] = true
		}
	}
	response, requestErr := c.client.Do(ctx, request)
	page.Body, page.ContentType = response.Body, response.Header.Get("Content-Type")
	page.Metadata["http_status"] = response.StatusCode
	page.Metadata["fingerprint_scope"] = fingerprint
	if state.Phase == "options" || state.Phase == "resolve" {
		// Discovery metadata and ID resolution do not return catalogue records.
		page.Metadata["auxiliary_response"] = true
	}
	// Not-found responses are holes only for the numeric recovery resources,
	// and only when the failure really is the HTTP status (not a body read).
	hole := (state.Phase == "resolve" || state.Phase == "detail") && (response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusGone) && FailureCode(requestErr) == "http"
	if requestErr != nil && !hole {
		return windowFail(page, requestErr)
	}
	if hole {
		page.Metadata["recovery_hole"] = true
		c.advanceID(&state)
		return windowNext(page, state)
	}
	if state.Phase != "resolve" && (response.StatusCode < 200 || response.StatusCode >= 300) {
		return windowFail(page, httpFailure(response.StatusCode))
	}
	if state.Phase == "resolve" && response.StatusCode >= 200 && response.StatusCode < 300 && response.Header.Get("Location") == "" {
		page.Metadata["recovery_unresolved"] = true
		c.advanceID(&state)
		return windowNext(page, state)
	}
	switch state.Phase {
	case "root", "partition", "variant", "options_list", "reconcile", "discover":
		err = c.list(&page, &state, response.Body)
	case "options":
		err = c.options(&state, response.Body)
	case "resolve":
		err = c.resolve(&state, request, response)
	case "detail":
		recovery := c.provider.Traversal.IDRecovery
		if err := validateJSONBody(response.Body); err != nil {
			return windowFail(page, err)
		}
		var raw json.RawMessage
		var found bool
		raw, found, err = rawPointer(response.Body, recovery.DetailPath)
		if err == nil && !found {
			err = errors.New("detail_path is missing")
		}
		if err == nil {
			page.Items = []model.Record{c.record(raw, recovery.Mapping)}
			c.advanceID(&state)
		}
	default:
		err = errors.New("invalid traversal phase")
	}
	if err != nil {
		return windowFail(page, err)
	}
	return windowNext(page, state)
}
