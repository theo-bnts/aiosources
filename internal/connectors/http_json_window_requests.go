package connectors

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/theo-bnts/aiosources/internal/model"
)

func (c *windowJSONConnector) request(state windowCursor) (Request, error) {
	p, t := c.provider, c.provider.Traversal
	request := Request{Method: http.MethodGet, Headers: http.Header{"Accept": {"application/json"}}, DisableRedirects: true}
	switch state.Phase {
	case "options":
		value, err := windowURL(p, t.Options.URL, windowScopeValues(p, t.Scopes[state.Scope]))
		request.URL = value
		return request, err
	case "resolve":
		value, err := windowURL(p, t.IDRecovery.ResolveURL, map[string]string{"id": strconv.FormatInt(state.recoveryID(), 10)})
		request.Method, request.URL = http.MethodHead, value
		return request, err
	case "detail":
		value, err := windowURL(p, t.IDRecovery.DetailURL, map[string]string{"value": state.Pending})
		request.URL = value
		return request, err
	}
	request.Query = make(url.Values)
	merge := func(values map[string]any) {
		for name, value := range values {
			request.Query[name], _ = queryValues(value)
		}
	}
	merge(p.HTTP.Query)
	if state.Phase == "discover" {
		merge(t.IDRecovery.DiscoveryQuery)
	} else {
		merge(t.Scopes[state.Scope].Query)
	}
	switch state.Phase {
	case "partition":
		request.Query.Set(t.Partitions[state.Partition].Parameter, strconv.Itoa(state.Value))
	case "variant":
		merge(t.QueryVariants[state.Variant])
	case "options_list":
		if state.Variant >= 0 {
			merge(t.QueryVariants[state.Variant])
		}
		request.Query.Set(t.Options.QueryParam, state.Options[state.Option])
	}
	request.Query.Set(p.Pagination.PageParam, strconv.Itoa(state.Page))
	request.Query.Set(p.Pagination.SizeParam, strconv.Itoa(p.PageSize))
	return request, nil
}

// Consult archived, committed observations once per query, including the first
// fetch after a restart. Fingerprints remain compatible with older checkpoints;
// completeness is about distinct native IDs, not page lengths or content hashes.
func (c *windowJSONConnector) filterComplete(ctx context.Context, state windowCursor, current string) (bool, error) {
	if current == c.checkedFilterQuery {
		return false, nil
	}
	fingerprints := make([]string, state.Variant+2)
	fingerprints[len(fingerprints)-1] = current
	for variant := -1; variant < state.Variant; variant++ {
		previous := state
		previous.Variant = variant
		request, err := c.request(previous)
		if err != nil {
			return false, err
		}
		fingerprints[variant+1] = c.fingerprint(previous, request)
	}
	complete, err := c.env.FilterComplete(ctx, c.provider.Traversal.Scopes[state.Scope].ID, fingerprints)
	if err == nil && !complete {
		c.checkedFilterQuery = current
	}
	return complete, err
}

func (c *windowJSONConnector) fingerprint(state windowCursor, request Request) string {
	query := make(url.Values, len(request.Query))
	for name, values := range request.Query {
		if name != c.provider.Pagination.PageParam && name != c.provider.Pagination.SizeParam {
			query[name] = values
		}
	}
	// Scope indices and phase distinguish overlapping complete queries, while
	// all pages of one query share the repeated-page boundary.
	identity := fmt.Sprintf("%d:%d:%d:%d:%s:%t:%d:%d:%d:%d:%d:%d:%d:%d:%s:%s", state.Version, state.Generation, state.Round, state.CatchupRound, state.Phase, state.Recovery, state.Scope, state.Partition, state.Value, state.Variant, state.Option, state.NextID, state.RecheckID, state.RecheckAfter, request.URL, query.Encode())
	digest := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(digest[:])
}

func windowTotal(root any, paths []string) (int64, error) {
	for _, path := range paths {
		value, found, err := pointerValue(root, path)
		if err != nil {
			return 0, err
		}
		if !found {
			continue
		}
		total, err := integerValue(value)
		if err != nil || total < 0 {
			return 0, errors.New("first present total path must select a nonnegative integer")
		}
		return total, nil
	}
	return 0, errors.New("no configured total path is present")
}

func (c *windowJSONConnector) record(raw json.RawMessage, mapping model.Mapping) model.Record {
	id, fields, err := FieldsFromJSON(raw, mapping, c.unit)
	record := model.Record{SourceID: id, Fields: fields, Raw: raw, ContentType: "application/json"}
	if err != nil {
		record.Error = err.Error()
	} else {
		// An explicit empty set is valid negative coverage, unlike nil
		// (unspecified or invalid interpretation).
		record.CoverageScopes = []string{}
	}
	matched := false
	for _, scope := range c.provider.Traversal.Scopes {
		matches := true
		for field, expected := range scope.Match {
			if FieldString(fields[field]) != FieldString(expected) {
				matches = false
				break
			}
		}
		if matches {
			matched = true
			if err == nil {
				record.CoverageScopes = append(record.CoverageScopes, scope.ID)
			}
		}
	}
	record.Ignored = !matched
	return record
}

func (c *windowJSONConnector) list(page *model.Page, state *windowCursor, body []byte) error {
	p, t := c.provider, c.provider.Traversal
	var root any
	if err := decodeJSON(body, &root); err != nil {
		return err
	}
	selected, found, err := rawPointer(body, p.HTTP.ItemsPath)
	if err != nil {
		return err
	}
	if !found || len(bytes.TrimSpace(selected)) == 0 || bytes.TrimSpace(selected)[0] != '[' {
		return errors.New("items_path must select a JSON array")
	}
	var items []json.RawMessage
	if err := decodeJSON(selected, &items); err != nil {
		return err
	}
	page.Items = make([]model.Record, 0, len(items))
	for _, raw := range items {
		page.Items = append(page.Items, c.record(raw, p.Mapping))
	}
	total, err := windowTotal(root, t.TotalPaths)
	if err != nil {
		return err
	}
	page.Metadata["total"] = total
	if p.Pagination.CurrentPath != "" {
		value, err := requiredPointer(root, p.Pagination.CurrentPath)
		if err != nil {
			return err
		}
		current, err := boundedCount(value)
		if err != nil || current != int64(state.Page) {
			return fmt.Errorf("%w: returned position differs from requested page", model.ErrStalled)
		}
	}
	if len(items) > p.PageSize {
		return errors.New("listing exceeds the configured page size")
	}
	if state.Phase == "discover" {
		if len(items) == 0 {
			page.Metadata["recovery_discovery_error"] = "empty"
			return errors.New("ID recovery discovery returned no source IDs")
		}
		var maximum int64
		for _, record := range page.Items {
			id, err := strconv.ParseInt(record.SourceID, 10, 64)
			if err != nil || id < 1 || strconv.FormatInt(id, 10) != record.SourceID {
				page.Metadata["recovery_discovery_error"] = "noncanonical_id"
				return errors.New("ID recovery discovery requires canonical positive numeric source IDs")
			}
			maximum = max(maximum, id)
		}
		if state.MaxID == math.MaxInt64 {
			// Commit discovery observations before the final coverage check.
			c.reconcile(state)
			return nil
		}
		first := max(int64(t.IDRecovery.First), state.MaxID+1)
		last := first + min(int64(windowRecoverySpan-1), math.MaxInt64-first)
		if maximum >= first {
			last = min(last, maximum)
		}
		state.MaxID, state.NextID, state.Phase = last, first, "resolve"
		return nil
	}
	if (state.Phase == "reconcile" || (state.Phase == "root" && state.Page == p.Pagination.Start)) && (t.TotalMode != "at_least" || state.Totals[state.Scope] < 0) {
		if state.Totals[state.Scope] >= 0 && total < state.Totals[state.Scope] && !slices.Contains(state.Contracted, state.Scope) {
			state.Contracted = append(state.Contracted, state.Scope)
		}
		state.Totals[state.Scope] = total
	}
	if t.TotalMode == "at_least" && state.Phase == "root" && state.Page == p.Pagination.Start {
		if target, complete := c.completeRootTarget(page.Items, total, t.Scopes[state.Scope]); complete && target < state.Totals[state.Scope] {
			page.Metadata["coverage_scope"] = t.Scopes[state.Scope].ID
			page.Metadata["coverage_advertised_total"] = total
			page.Metadata["coverage_previous_target"] = state.Totals[state.Scope]
			page.Metadata["coverage_target"] = target
			state.Totals[state.Scope] = target
		}
	}
	if state.Phase == "reconcile" {
		state.Scope++
		return nil
	}
	pages := state.Page - p.Pagination.Start + 1
	// A capped or short page ends this query, not the overall traversal. Totals
	// may legitimately change between requests on a live listing.
	atTotal := total == 0 || int64(pages) >= (total-1)/int64(p.PageSize)+1
	if pages == t.WindowPages || len(items) < p.PageSize || atTotal {
		state.Page = p.Pagination.Start
		switch state.Phase {
		case "root":
			state.Scope++
		case "partition":
			if state.Value == state.Ends[state.Partition] {
				state.Partition++
				if state.Partition < len(t.Partitions) {
					state.Value = t.Partitions[state.Partition].Start
				}
			} else {
				state.Value++
			}
		case "variant":
			state.Variant++
		case "options_list":
			state.Variant++
			if state.Variant == len(t.QueryVariants) {
				state.Variant = -1
				state.Option++
			}
		}
	} else {
		state.Page++
	}
	return nil
}
