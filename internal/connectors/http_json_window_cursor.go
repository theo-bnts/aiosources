package connectors

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func (c *windowJSONConnector) initialState() windowCursor {
	t := c.provider.Traversal
	state := windowCursor{Version: 3, Phase: "root", Page: c.provider.Pagination.Start, Ends: make([]int, len(t.Partitions)), Totals: make([]int64, len(t.Scopes))}
	for i := range state.Totals {
		state.Totals[i] = -1
	}
	year := time.Now().UTC().Year()
	for i, partition := range t.Partitions {
		state.Ends[i], _ = windowPartitionEnd(partition, year)
	}
	return state
}

func (c *windowJSONConnector) validState(state windowCursor) bool {
	t := c.provider.Traversal
	if state.Version < 1 || state.Version > 3 || state.Round < 0 || state.Round > 3 || state.CatchupRound < 0 || state.CatchupRound > 3 || state.Scope < 0 || state.Scope > len(t.Scopes) || state.Page < c.provider.Pagination.Start || state.Page-c.provider.Pagination.Start >= t.WindowPages || len(state.Ends) != len(t.Partitions) || len(state.Totals) != len(t.Scopes) || state.Partition < 0 || state.Partition > len(t.Partitions) || state.Variant < -1 || state.Variant > len(t.QueryVariants) || state.Option < 0 || state.Option > len(state.Options) || state.NextID < 0 || state.MaxID < 0 {
		return false
	}
	for _, indexes := range [][]int{state.Refresh, state.Contracted} {
		for _, index := range indexes {
			if index < 0 || index >= len(t.Scopes) {
				return false
			}
		}
	}
	if state.Generation < 0 {
		return false
	}
	if state.RecheckAfter < 0 || state.RecheckAfter > state.MaxID || state.RecheckID < 0 || (state.RecheckID > 0 && (state.RecheckID <= state.RecheckAfter || state.RecheckID > state.MaxID || (state.Phase != "resolve" && state.Phase != "detail"))) {
		return false
	}
	if len(state.CatchupDeficits) != 0 && len(state.CatchupDeficits) != len(t.Scopes) {
		return false
	}
	for _, deficit := range state.CatchupDeficits {
		if deficit < 0 {
			return false
		}
	}
	for i, end := range state.Ends {
		if end < t.Partitions[i].Start || (t.Partitions[i].End != nil && end != *t.Partitions[i].End) {
			return false
		}
	}
	for _, total := range state.Totals {
		if total < -1 || (state.Phase != "root" && total < 0) {
			return false
		}
	}
	if state.Phase == "partition" && state.Partition < len(t.Partitions) && (state.Value < t.Partitions[state.Partition].Start || state.Value > state.Ends[state.Partition]) {
		return false
	}
	if state.Phase == "variant" && state.Variant < 0 {
		return false
	}
	if state.Phase == "options_list" && state.Variant >= len(t.QueryVariants) {
		return false
	}
	switch state.Phase {
	case "root", "partition", "variant", "reconcile", "check", "done":
		return true
	case "options", "options_list":
		return t.Options != nil
	case "discover", "recheck", "resolve", "detail":
		if t.IDRecovery == nil || !state.Recovery {
			return false
		}
		return state.Phase == "discover" || state.Phase == "recheck" || (state.recoveryID() >= int64(t.IDRecovery.First) && state.recoveryID() <= state.MaxID && (state.Phase != "detail" || c.validToken(state.Pending)))
	default:
		return false
	}
}

func windowPage(checkpoint json.RawMessage, state windowCursor) model.Page {
	return model.Page{Next: checkpoint, Position: fmt.Sprintf("%s:%d:%d", state.Phase, state.Scope, state.Page), Metadata: map[string]any{"known_pages_managed": true, "traversal_phase": state.Phase}}
}

func windowFail(page model.Page, err error) (model.Page, error) {
	return failPage(page, err, "parse")
}

func windowNext(page model.Page, state windowCursor) (model.Page, error) {
	next, err := json.Marshal(state)
	if err != nil {
		return windowFail(page, errors.New("could not encode traversal continuation"))
	}
	page.Next = next
	page.Done = state.Phase == "done"
	return page, nil
}

func (c *windowJSONConnector) coverage(state windowCursor, counts map[string]int64) bool {
	for i, scope := range c.provider.Traversal.Scopes {
		if state.Totals[i] < 0 || counts[scope.ID] < state.Totals[i] || (c.provider.Traversal.TotalMode != "at_least" && counts[scope.ID] != state.Totals[i]) {
			return false
		}
	}
	return true
}

func (c *windowJSONConnector) resetPartitions(state *windowCursor) {
	state.Partition = 0
	if len(c.provider.Traversal.Partitions) > 0 {
		state.Value = c.provider.Traversal.Partitions[0].Start
	}
}

func (c *windowJSONConnector) reconcile(state *windowCursor) {
	state.Phase, state.Scope, state.Page = "reconcile", 0, c.provider.Pagination.Start
	if c.provider.Traversal.TotalMode == "at_least" {
		state.RecheckAfter = min(state.RecheckAfter, state.MaxID)
		state.Phase = "check"
	}
	state.Options, state.Pending = nil, ""
	state.Option, state.Variant = 0, 0
	state.RecheckID = 0
	state.Catchup = false
}

// seek only changes local state. Its caller either commits that state with one
// real response or emits a bodyless control page for a bounded membership batch.
func (c *windowJSONConnector) seek(state *windowCursor, counts map[string]int64) {
	t := c.provider.Traversal
	for {
		// A refresh enumerates only affected scopes. Root reconciliation
		// still checks every scope for concurrent changes.
		if (t.TotalMode != "at_least" || state.Catchup) && len(state.Refresh) > 0 && state.Scope < len(t.Scopes) && (state.Phase == "root" || state.Phase == "partition" || state.Phase == "variant" || state.Phase == "options" || state.Phase == "options_list") && !slices.Contains(state.Refresh, state.Scope) {
			state.Scope++
			state.Page, state.Option, state.Variant = c.provider.Pagination.Start, 0, 0
			state.Options = nil
			if state.Phase == "options_list" {
				state.Phase = "options"
			}
			c.resetPartitions(state)
			continue
		}
		switch state.Phase {
		case "root":
			if state.Scope < len(t.Scopes) {
				canSkip := state.Catchup && state.Page > c.provider.Pagination.Start
				if t.TotalMode == "at_least" {
					// Even archived coverage must obtain this scope's first target.
					canSkip = state.Totals[state.Scope] >= 0
				}
				if canSkip && counts[t.Scopes[state.Scope].ID] >= state.Totals[state.Scope] {
					state.Scope++
					state.Page = c.provider.Pagination.Start
					continue
				}
				return
			}
			state.Phase, state.Scope = "partition", 0
			c.resetPartitions(state)
			if state.Catchup && t.Options != nil {
				// Metadata filters can reach records absent from year partitions.
				// Try them before repeating those partitions and global sorts.
				state.Phase, state.Variant = "options", 0
			}
		case "partition":
			if len(t.Partitions) == 0 || state.Scope == len(t.Scopes) {
				state.Phase, state.Scope, state.Variant = "variant", 0, 0
				continue
			}
			if counts[t.Scopes[state.Scope].ID] >= state.Totals[state.Scope] || state.Partition == len(t.Partitions) {
				state.Scope++
				state.Page = c.provider.Pagination.Start
				c.resetPartitions(state)
				continue
			}
			return
		case "variant":
			if len(t.QueryVariants) == 0 || state.Scope == len(t.Scopes) {
				if t.Options == nil || state.Catchup {
					c.reconcile(state)
				} else {
					state.Phase, state.Scope, state.Variant = "options", 0, 0
				}
				continue
			}
			if counts[t.Scopes[state.Scope].ID] >= state.Totals[state.Scope] || state.Variant == len(t.QueryVariants) {
				state.Scope++
				state.Page, state.Variant = c.provider.Pagination.Start, 0
				continue
			}
			return
		case "options", "options_list":
			if state.Scope == len(t.Scopes) {
				if state.Catchup {
					state.Phase, state.Scope = "partition", 0
					c.resetPartitions(state)
				} else {
					c.reconcile(state)
				}
				continue
			}
			if counts[t.Scopes[state.Scope].ID] >= state.Totals[state.Scope] || (state.Phase == "options_list" && state.Option == len(state.Options)) {
				state.Scope++
				state.Phase, state.Page, state.Option, state.Variant = "options", c.provider.Pagination.Start, 0, 0
				state.Options = nil
				continue
			}
			return
		case "reconcile":
			if t.TotalMode == "at_least" || state.Scope == len(t.Scopes) {
				state.Phase = "check"
			}
			return
		case "discover":
			if t.TotalMode == "at_least" && c.coverage(*state, counts) {
				c.reconcile(state)
				continue
			}
			return
		case "resolve", "recheck":
			if c.coverage(*state, counts) {
				if state.Phase == "resolve" && state.RecheckID == 0 {
					// A fresh root can grow; do not skip the unvisited tail.
					state.MaxID = state.NextID - 1
				}
				c.reconcile(state)
				continue
			}
			return
		default:
			return
		}
	}
}
