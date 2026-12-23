// Package diagnostics defines safe source failure codes and public event fields.
package diagnostics

import (
	"encoding/json"
	"math"
	"regexp"
)

var safeField = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,127}$`)

func ValidField(name string) bool { return safeField.MatchString(name) }

func ValidFailureCode(code string) bool {
	switch code {
	case "authentication", "certificate", "network", "timeout", "http", "parse", "stalled", "configuration", "unknown":
		return true
	}
	return false
}

// FailureMessage only exposes fixed text for known categories.
func FailureMessage(code string) string {
	switch code {
	case "authentication":
		return "Source authentication was rejected"
	case "certificate":
		return "Source certificate verification failed"
	case "network":
		return "Source network request failed"
	case "timeout":
		return "Source request timed out"
	case "http":
		return "Source returned an unsuccessful HTTP response"
	case "parse":
		return "Source response could not be parsed"
	case "stalled":
		return "Source pagination did not advance"
	case "configuration":
		return "Source configuration is invalid"
	default:
		return "Source operation failed"
	}
}

// FailureReasonMessage accepts only connector-owned reason codes. Never use an
// upstream error string as a reason, even when the response was HTTP 200.
func FailureReasonMessage(reason string) string {
	switch reason {
	case "catalog_selection_mismatch":
		return "No catalog data matches. Check Shared data and debrid services on both instances"
	case "catalog_torrents_required":
		return "The remote catalog uses an older protocol that requires torrent records. Ask the owner to update it"
	case "catalog_protocol_unsupported":
		return "The remote catalog uses an incompatible protocol. Update both instances"
	case "catalog_permissions_changed":
		return "The remote catalog changed its shared data during the sync. Start a new sync"
	case "invalid_position":
		return "Source pagination position is missing or is not a nonnegative integer"
	case "position_mismatch":
		return "Source returned a different pagination position than requested"
	case "invalid_total":
		return "Source pagination total is missing or is not a nonnegative integer"
	case "total_changed":
		return "Source pagination total changed beyond this run's allowed policy"
	case "records_exceed_total":
		return "Source records extend beyond the advertised total"
	case "empty_before_total":
		return "Source returned an empty page before the advertised total"
	case "invalid_continuation":
		return "Source continuation is missing, invalid or outside the allowed origin"
	case "continuation_repeated":
		return "Source repeated its previous continuation"
	case "continuation_mismatch":
		return "Source next position skips or repeats records"
	case "premature_end":
		return "Source pagination ended before the advertised total"
	case "unexpected_continuation":
		return "Source continuation contradicts page completion or disabled pagination"
	case "pagination_overflow":
		return "Source pagination position exceeds the supported integer range"
	case "publication_order_invalid":
		return "Source publication dates are not in descending order"
	case "torznab_api_error":
		return "Source reported a Torznab API error. Check the indexer URL, status and limits"
	case "html_listing_missing":
		return "Source listing was not found. Check the HTML page selector, authentication and Preview"
	case "html_content_type":
		return "Source did not return an HTML page. Check the source URL and Accept header, or use the JSON source type"
	case "html_document_limit":
		return "Source HTML page is too large to process. Request fewer records per page"
	case "html_empty_unconfirmed":
		return "Source listing has no confirmed results. Check the HTML row and empty-result selectors"
	case "html_field_invalid":
		return "Source HTML field is missing or invalid. Check its selector, attribute and format in Preview"
	case "html_identity_invalid":
		return "Source HTML record has a missing, duplicate or unsafe native identity"
	case "html_detail_missing":
		return "Source HTML detail page or link was not found. Check its selectors and authentication"
	case "html_torrent_invalid":
		return "Source did not return valid torrent metadata. Check the torrent-file selector and authentication"
	case "html_page_limit":
		return "Source HTML listing exceeds the supported 10000 records per page"
	case "html_fields_limit":
		return "Source HTML fields exceed the page text limit. Reduce the page size or field selection"
	default:
		return ""
	}
}

var diagnosticCountKeys = [...]string{"expected_total", "actual_total", "expected_position", "actual_position", "offset", "page", "requested_page", "record_index", "listing_index", "listing_count", "http_status", "api_error_code"}

// SanitizeFailureDiagnostics removes unsafe values in the diagnostic namespace
// without changing unrelated page metadata or historical event contracts.
func SanitizeFailureDiagnostics(data map[string]any) {
	if reason, ok := data["failure_reason"].(string); !ok || FailureReasonMessage(reason) == "" {
		delete(data, "failure_reason")
	}
	if _, ok := diagnosticField(data); !ok {
		delete(data, "field_name")
	}
	for _, key := range diagnosticCountKeys {
		if value, ok := diagnosticInteger(data[key]); !ok || key == "http_status" && (value < 100 || value > 599) {
			delete(data, key)
		}
	}
}

// CopyFailureDiagnostics is the allowlist shared by retained events and public
// responses. Counts must be exact in both Go and the browser; strings, fractions,
// negative values and out-of-range integers are deliberately omitted.
func CopyFailureDiagnostics(dst, src map[string]any) {
	if reason, ok := src["failure_reason"].(string); ok && FailureReasonMessage(reason) != "" {
		dst["failure_reason"] = reason
	}
	if name, ok := diagnosticField(src); ok {
		dst["field_name"] = name
	}
	for _, key := range diagnosticCountKeys {
		if value, ok := diagnosticInteger(src[key]); ok {
			if key != "http_status" || value >= 100 && value <= 599 {
				dst[key] = value
			}
		}
	}
}

func diagnosticField(data map[string]any) (string, bool) {
	reason, _ := data["failure_reason"].(string)
	name, ok := data["field_name"].(string)
	return name, ok && safeField.MatchString(name) && (reason == "html_field_invalid" || reason == "html_torrent_invalid" || reason == "html_fields_limit")
}

func diagnosticInteger(value any) (int64, bool) {
	const maxSafe = int64(1<<53 - 1)
	var count int64
	switch value := value.(type) {
	case int:
		count = int64(value)
	case int64:
		count = value
	case json.Number:
		var err error
		count, err = value.Int64()
		if err != nil {
			return 0, false
		}
	case float64:
		if math.IsNaN(value) || value < 0 || value > float64(maxSafe) || math.Trunc(value) != value {
			return 0, false
		}
		count = int64(value)
	default:
		return 0, false
	}
	return count, count >= 0 && count <= maxSafe
}
