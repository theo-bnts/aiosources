package connectors

import (
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
)

// A capped/short listing is not proof. Only an entire advertised root result,
// with distinct valid native IDs and explicit classification fields, can lower
// a cumulative target. Records in another scope still retain their own identity.
func (c *windowJSONConnector) completeRootTarget(records []model.Record, total int64, scope model.JSONScope) (int64, bool) {
	if total > int64(c.provider.PageSize) || int64(len(records)) != total {
		return 0, false
	}
	seen := make(map[string]bool, len(records))
	var matched int64
	for _, record := range records {
		if record.Error != "" || record.SourceID == "" || record.Auxiliary || record.Ignored || seen[record.SourceID] || len(record.CoverageScopes) == 0 {
			return 0, false
		}
		seen[record.SourceID] = true
		for field := range scope.Match {
			if FieldString(record.Fields[field]) == "" {
				return 0, false
			}
		}
		if slices.Contains(record.CoverageScopes, scope.ID) {
			matched++
		}
	}
	return matched, true
}

func (c *windowJSONConnector) options(state *windowCursor, body []byte) error {
	var root any
	if err := decodeJSON(body, &root); err != nil {
		return err
	}
	config := c.provider.Traversal.Options
	value, err := requiredPointer(root, config.GroupsPath)
	if err != nil {
		return err
	}
	groups, ok := value.([]any)
	if !ok {
		return errors.New("options groups_path must select an array")
	}
	if config.PriorityPath != "" {
		ordered := make([]any, 0, len(groups))
		for _, priority := range []bool{true, false} {
			for _, group := range groups {
				value, _, err := pointerValue(group, config.PriorityPath)
				if err != nil {
					return err
				}
				if windowTruthy(value) == priority {
					ordered = append(ordered, group)
				}
			}
		}
		groups = ordered
	}
	values := make([]string, 0)
	seen := make(map[string]bool)
	// Option catalogs may also describe free-text controls and headings.
	// Only enumerated values with scalar identities can partition a search.
	for _, group := range groups {
		selected, _, err := pointerValue(group, config.ValuesPath)
		if err != nil {
			return err
		}
		entries, ok := selected.([]any)
		if !ok {
			continue
		}
		for _, entry := range entries {
			selected, _, err := pointerValue(entry, config.ValuePath)
			if err != nil {
				return err
			}
			text := FieldString(selected)
			if text == "" {
				continue
			}
			if len(text) > 256 || c.client.containsSecret(text) || len(values) >= 10000 {
				return errors.New("discovered option value is invalid or exceeds bounds")
			}
			if !seen[text] {
				seen[text] = true
				values = append(values, text)
			}
		}
	}
	state.Options, state.Option, state.Variant, state.Phase = values, 0, -1, "options_list"
	return nil
}

func (c *windowJSONConnector) validToken(value string) bool {
	if value == "" || value == "." || value == ".." || strings.ContainsAny(value, "/\\\r\n\x00") || c.resolver == nil || c.client.containsSecret(value) {
		return false
	}
	match := c.resolver.FindStringIndex(value)
	return match != nil && match[0] == 0 && match[1] == len(value)
}

func (c *windowJSONConnector) resolve(state *windowCursor, request Request, response Response) error {
	location := response.Header.Get("Location")
	if location == "" {
		return errors.New("ID resolver response has no Location")
	}
	base, err := c.client.target(request.URL)
	if err != nil {
		return err
	}
	reference, err := url.Parse(location)
	if err != nil {
		return errors.New("invalid resolver Location")
	}
	target := base.ResolveReference(reference)
	if !sameOrigin(c.client.origin, target) {
		return errors.New("cross-origin resolver Location refused")
	}
	path := strings.TrimRight(target.EscapedPath(), "/")
	last := path[strings.LastIndex(path, "/")+1:]
	value, err := url.PathUnescape(last)
	if err != nil || !c.validToken(value) {
		return errors.New("resolver Location does not match resolve_pattern")
	}
	state.Pending, state.Phase = value, "detail"
	return nil
}

func (state windowCursor) recoveryID() int64 {
	if state.RecheckID > 0 {
		return state.RecheckID
	}
	return state.NextID
}

func (c *windowJSONConnector) advanceID(state *windowCursor) {
	state.Pending = ""
	if state.RecheckID > 0 {
		state.RecheckAfter, state.RecheckID, state.Phase = state.RecheckID, 0, "recheck"
		return
	}
	// The three-round guard bounds reconciliation without forward progress,
	// not unrelated catalogue changes during a long numeric scan.
	state.Round = 0
	if state.NextID == state.MaxID || (state.NextID-int64(c.provider.Traversal.IDRecovery.First)+1)%windowRecoverySpan == 0 {
		// Also bound the next root refresh when resuming older checkpoints
		// whose scan limit covered the entire observed ID space.
		state.MaxID = state.NextID
		c.reconcile(state)
	} else {
		state.NextID++
		state.Phase = "resolve"
	}
}

func windowTruthy(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case string:
		return value != ""
	case json.Number:
		number, err := value.Float64()
		return err == nil && number != 0
	case []any:
		return len(value) != 0
	case map[string]any:
		return len(value) != 0
	default:
		return false
	}
}
