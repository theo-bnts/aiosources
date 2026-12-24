package diagnostics

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
)

func TestFailureDiagnosticsRejectNonFiniteAndPrivateContext(t *testing.T) {
	unsafe := map[string]any{
		"failure_reason": "credential-secret", "expected_total": "credential-secret",
		"actual_total": json.Number("9007199254740993"), "expected_position": -1,
		"actual_position": math.NaN(), "offset": 1.5, "page": math.Inf(1), "http_status": 999,
		"requested_page": "credential-secret", "record_index": json.Number("9007199254740993"),
		"Authorization": "credential-secret",
		"field_name":    "credential-secret",
	}
	public := make(map[string]any)
	CopyFailureDiagnostics(public, unsafe)
	if len(public) != 0 {
		t.Fatalf("unsafe diagnostics accepted: %+v", public)
	}
	SanitizeFailureDiagnostics(unsafe)
	if !reflect.DeepEqual(unsafe, map[string]any{"Authorization": "credential-secret"}) {
		t.Fatalf("diagnostic namespace not sanitized: %+v", unsafe)
	}
	CopyFailureDiagnostics(public, map[string]any{"failure_reason": "total_changed", "expected_total": json.Number("9007199254740991"), "actual_total": float64(0), "offset": int64(3), "http_status": 200})
	want := map[string]any{"failure_reason": "total_changed", "expected_total": int64(9007199254740991), "actual_total": int64(0), "offset": int64(3), "http_status": int64(200)}
	if !reflect.DeepEqual(public, want) {
		t.Fatalf("safe boundary diagnostics changed: %+v", public)
	}
}

func TestHTMLFieldDiagnosticsExposeOnlyAValidatedFieldName(t *testing.T) {
	data := map[string]any{"failure_reason": "html_field_invalid", "field_name": "info_hash", "record_index": 3, "field_value": "private-credential"}
	public := make(map[string]any)
	CopyFailureDiagnostics(public, data)
	want := map[string]any{"failure_reason": "html_field_invalid", "field_name": "info_hash", "record_index": int64(3)}
	if !reflect.DeepEqual(public, want) {
		t.Fatalf("HTML field diagnostics lost context or retained a value: %+v", public)
	}
	data["field_name"] = "https://private.example/?token=private-credential"
	SanitizeFailureDiagnostics(data)
	if data["field_name"] != nil {
		t.Fatal("HTML diagnostic field name retained untrusted text")
	}
}
