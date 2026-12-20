package outbound

import (
	"net/http"
	"testing"
	"time"
)

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		header string
		delay  time.Duration
		valid  bool
	}{
		{"", 0, false},
		{"bad", 0, false},
		{"-1", 0, false},
		{"9223372037", 0, false},
		{" 0 ", 0, true},
		{" 17 ", 17 * time.Second, true},
		{now.Add(-time.Hour).Format(http.TimeFormat), 0, true},
		{now.Add(time.Hour).Format(http.TimeFormat), time.Hour, true},
	} {
		if delay, ok := RetryAfter(tc.header, now); delay != tc.delay || ok != tc.valid {
			t.Errorf("RetryAfter(%q) = %v, %v, want %v, %v", tc.header, delay, ok, tc.delay, tc.valid)
		}
	}
}
