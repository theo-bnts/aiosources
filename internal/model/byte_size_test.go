package model

import (
	"math"
	"strings"
	"testing"
)

func TestByteSizesStayExactAcrossProviderAndSourceFormats(t *testing.T) {
	for _, tc := range []struct {
		value string
		bytes int64
	}{
		{"1.5 GB", 1500000000},
		{"1,5 GiB", 1610612736},
		{"1.5G", 1610612736},
		{"1 234 567", 1234567},
		{"1\u202f234\u202f567", 1234567},
		{"9223372036854775807", math.MaxInt64},
		{"0 B", 0},
		{"1,023.45 MB", 1023450000},
		{"1.023,45 MB", 1023450000},
		{"1 234,5 MB", 1234500000},
		{"1\u202f234 KB", 1234000},
		{"1,234,567.5 KB", 1234567500},
		{"1.234.567 KB", 1234567000},
		// Ambiguous: a single separator stays a decimal one.
		{"1,234 MB", 1234000},
	} {
		got, err := ParseByteSize(tc.value)
		if err != nil || got != tc.bytes {
			t.Fatalf("%q: got %d (%v), want %d", tc.value, got, err, tc.bytes)
		}
	}
	for _, value := range []string{"-1", "NaN GB", "9223372036854775808", "10 EB", "1,23.4 MB", "1 23 MB", "1,234.567,8 MB", "1.2.3 GB", ". MB", strings.Repeat("1", 257) + " GB"} {
		if _, err := ParseByteSize(value); err == nil {
			t.Fatalf("invalid or excessive size accepted: %q", value)
		}
	}
}
