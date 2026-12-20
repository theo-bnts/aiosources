package connectors

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/diagnostics"
	"github.com/theo-bnts/aiosources/internal/model"
)

func validateWindowJSON(p model.Provider) error {
	t := p.Traversal
	if t == nil {
		return errors.New("bounded JSON traversal configuration is required")
	}
	if !p.IsJSON() || p.HTTP.Catalog || p.HTTP.Method != http.MethodGet || p.HTTP.Body != nil || p.Pagination.Type != "page" || p.Pagination.In != "query" || p.Pagination.NextPath != "" {
		return errors.New("bounded traversal requires native GET JSON with query page pagination and no next_path")
	}
	if t.WindowPages < 1 || p.Pagination.Start < 0 || t.WindowPages > math.MaxInt-p.Pagination.Start || p.PageSize < 1 || p.Pagination.PageParam == "" || p.Pagination.SizeParam == "" {
		return errors.New("bounded traversal requires a finite positive page window and page size")
	}
	if len(t.TotalPaths) == 0 || len(t.Scopes) == 0 {
		return errors.New("bounded traversal requires total_paths and scopes")
	}
	if t.MinimumTotal < 0 {
		return errors.New("minimum_total must be nonnegative")
	}
	if t.TotalMode != "" && t.TotalMode != "strict" && t.TotalMode != "at_least" {
		return errors.New("total_mode must be strict or at_least")
	}
	if t.IncrementalOrder != "" && t.IncrementalOrder != "id" && t.IncrementalOrder != "published_at" {
		return errors.New("incremental_order must be id or published_at")
	}
	if t.IncrementalOrder != "" && t.IDRecovery == nil {
		return errors.New("incremental_order requires id_recovery")
	}
	if t.IncrementalOrder == "published_at" {
		if _, mapped := p.Mapping.Fields["published_at"]; !mapped {
			return errors.New("publication-ordered incremental requires mapped published_at")
		}
	}
	for _, path := range t.TotalPaths {
		if path == "" {
			return errors.New("bounded traversal total_paths must select counts")
		}
		if _, err := pointerTokens(path); err != nil {
			return err
		}
	}
	if err := windowMapping(p.Mapping); err != nil {
		return err
	}
	if err := windowQuery(p, p.HTTP.Query); err != nil {
		return err
	}
	base, err := url.Parse(p.URL)
	if err != nil || !validHTTPURL(base) {
		return errors.New("bounded traversal requires an absolute HTTP(S) source URL")
	}
	for name := range base.Query() {
		if err := windowParameter(p, name); err != nil {
			return err
		}
	}
	seen := make(map[string]bool, len(t.Scopes))
	for _, scope := range t.Scopes {
		if !safeIdentifier.MatchString(scope.ID) || seen[scope.ID] || len(scope.Match) == 0 {
			return errors.New("bounded traversal scopes require unique safe IDs and mapped scalar matches")
		}
		seen[scope.ID] = true
		if err := windowQuery(p, scope.Query); err != nil {
			return err
		}
		for field, value := range scope.Match {
			if _, ok := p.Mapping.Fields[field]; !ok || FieldString(value) == "" {
				return errors.New("scope matches must name mapped scalar fields with nonempty scalar values")
			}
		}
	}
	for _, partition := range t.Partitions {
		if err := windowParameter(p, partition.Parameter); err != nil {
			return err
		}
		if _, err := windowPartitionEnd(partition, time.Now().UTC().Year()); err != nil {
			return err
		}
	}
	for _, variant := range t.QueryVariants {
		if len(variant) == 0 {
			return errors.New("query variants must contain query parameters")
		}
		if err := windowQuery(p, variant); err != nil {
			return err
		}
	}
	if options := t.Options; options != nil {
		if err := windowParameter(p, options.QueryParam); err != nil {
			return err
		}
		for _, path := range []string{options.GroupsPath, options.ValuesPath, options.ValuePath, options.PriorityPath} {
			if _, err := pointerTokens(path); err != nil {
				return err
			}
		}
		for _, scope := range t.Scopes {
			if _, err := windowURL(p, options.URL, windowScopeValues(p, scope)); err != nil {
				return err
			}
		}
	}
	if recovery := t.IDRecovery; recovery != nil {
		if recovery.First < 1 || len(recovery.DiscoveryQuery) == 0 {
			return errors.New("ID recovery requires a positive first ID and a discovery query")
		}
		if err := windowQuery(p, recovery.DiscoveryQuery); err != nil {
			return err
		}
		if strings.Count(recovery.ResolveURL, "{id}") != 1 || strings.Count(recovery.DetailURL, "{value}") != 1 {
			return errors.New("ID recovery URLs require exactly one {id} or {value} placeholder respectively")
		}
		if _, err := windowURL(p, recovery.ResolveURL, map[string]string{"id": "1"}); err != nil {
			return err
		}
		if _, err := windowURL(p, recovery.DetailURL, map[string]string{"value": "fixture"}); err != nil {
			return err
		}
		pattern, err := regexp.Compile(recovery.ResolvePattern)
		if err != nil || !strings.HasPrefix(recovery.ResolvePattern, "^") || !strings.HasSuffix(recovery.ResolvePattern, "$") || pattern.MatchString("") {
			return errors.New("resolve_pattern must be a nonempty anchored regular expression")
		}
		if _, err := pointerTokens(recovery.DetailPath); err != nil {
			return err
		}
		if err := windowMapping(recovery.Mapping); err != nil {
			return err
		}
		for _, scope := range t.Scopes {
			for field := range scope.Match {
				if _, ok := recovery.Mapping.Fields[field]; !ok {
					return errors.New("detail mapping must include every scope match field")
				}
			}
		}
	}
	if len(t.EnrichFields) > 0 {
		_, listHash := p.Mapping.Fields["info_hash"]
		if t.IDRecovery == nil || !listHash {
			return errors.New("JSON metadata collection requires ID recovery and mapped listing and detail info_hash")
		}
		if _, detailHash := t.IDRecovery.Mapping.Fields["info_hash"]; !detailHash {
			return errors.New("JSON metadata collection requires ID recovery and mapped listing and detail info_hash")
		}
		fields := make(map[string]bool, len(t.EnrichFields))
		for _, field := range t.EnrichFields {
			_, mapped := t.IDRecovery.Mapping.Fields[field]
			if !diagnostics.ValidField(field) || fields[field] || !mapped {
				return errors.New("enrich_fields must name unique safe fields present in the detail mapping")
			}
			fields[field] = true
		}
	}
	return nil
}

func windowMapping(mapping model.Mapping) error {
	if mapping.ID == "" {
		return errors.New("bounded traversal requires an explicit source-ID mapping")
	}
	if _, err := pointerTokens(mapping.ID); err != nil {
		return err
	}
	for name, path := range mapping.Fields {
		if !diagnostics.ValidField(name) {
			return errors.New("mapping field names must be safe identifiers")
		}
		if _, err := pointerTokens(path); err != nil {
			return err
		}
	}
	return nil
}

func windowParameter(p model.Provider, name string) error {
	if !diagnostics.ValidField(name) || sensitiveName(name) || (p.Auth.Name != "" && strings.EqualFold(name, p.Auth.Name)) {
		return errors.New("traversal query parameters must be safe non-credential names")
	}
	for _, reserved := range []string{p.Pagination.PageParam, p.Pagination.SizeParam, p.Pagination.OffsetParam, p.Pagination.CursorParam} {
		if reserved != "" && strings.EqualFold(name, reserved) {
			return errors.New("traversal queries cannot overwrite pagination parameters")
		}
	}
	return nil
}

func windowQuery(p model.Provider, query map[string]any) error {
	for name, value := range query {
		if err := windowParameter(p, name); err != nil {
			return err
		}
		if _, err := queryValues(value); err != nil {
			return err
		}
	}
	return nil
}

func windowPartitionEnd(partition model.JSONPartition, year int) (int, error) {
	if (partition.End == nil) == (partition.EndYearOffset == nil) {
		return 0, errors.New("partitions require exactly one end or end_year_offset")
	}
	end := 0
	if partition.End != nil {
		end = *partition.End
	} else {
		offset := *partition.EndYearOffset
		if offset > math.MaxInt-year {
			return 0, errors.New("partition end_year_offset overflows")
		}
		end = year + offset
	}
	if end < partition.Start {
		return 0, errors.New("partition end must not precede start")
	}
	return end, nil
}

var windowPlaceholder = regexp.MustCompile(`\{([^{}]+)\}`)

// Substitutions are data, never URL syntax; path and query values use their
// respective encodings before the ordinary same-origin client sees the URL.
func windowURL(p model.Provider, template string, values map[string]string) (string, error) {
	if template == "" {
		return "", errors.New("traversal URL template is required")
	}
	parts := strings.SplitN(template, "?", 2)
	missing := false
	for i := range parts {
		parts[i] = windowPlaceholder.ReplaceAllStringFunc(parts[i], func(token string) string {
			value, found := values[token[1:len(token)-1]]
			if !found || value == "" {
				missing = true
			}
			if i == 1 {
				return url.QueryEscape(value)
			}
			return url.PathEscape(value)
		})
	}
	text := strings.Join(parts, "?")
	if missing || strings.ContainsAny(text, "{}") {
		return "", errors.New("traversal URL template contains an unknown or empty placeholder")
	}
	base, _ := url.Parse(p.URL)
	target, err := url.Parse(text)
	if err != nil || base == nil {
		return "", errors.New("invalid traversal URL template")
	}
	if !target.IsAbs() {
		if !strings.HasPrefix(text, "/") || strings.HasPrefix(text, "//") {
			return "", errors.New("traversal URLs must be absolute or root-relative")
		}
		target = base.ResolveReference(target)
	}
	if !sameOrigin(base, target) {
		return "", errors.New("cross-origin traversal URL refused")
	}
	for name := range target.Query() {
		if err := windowParameter(p, name); err != nil {
			return "", err
		}
	}
	return target.String(), nil
}

func windowScopeValues(p model.Provider, scope model.JSONScope) map[string]string {
	values := make(map[string]string, len(p.HTTP.Query)+len(scope.Query))
	for key, value := range p.HTTP.Query {
		values[key] = FieldString(value)
	}
	for key, value := range scope.Query {
		values[key] = FieldString(value)
	}
	return values
}
