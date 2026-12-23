package model

import (
	"strings"
	"testing"
)

func TestTruncateUTF8(t *testing.T) {
	// 499 ASCII bytes + a 3-byte euro sign ('€') straddling the 500-byte boundary.
	input := strings.Repeat("a", 499) + "€tail"
	got := TruncateUTF8(input, 500)
	if len(got) != 499 || got != strings.Repeat("a", 499) {
		t.Fatalf("TruncateUTF8 split multi-byte rune: len=%d", len(got))
	}
	// Invalid UTF-8 bytes are stripped cleanly.
	invalid := "ok\xff\xfeend"
	if got := TruncateUTF8(invalid, 100); got != "okend" {
		t.Fatalf("TruncateUTF8 invalid bytes = %q, want %q", got, "okend")
	}
}
