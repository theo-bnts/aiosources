package outbound

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var ErrAuth = errors.New("provider refused credentials")
var ErrInvalidResponse = errors.New("unusable provider response")

// NoRedirect keeps credentials on the original request origin.
func NoRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// Wait applies a cancellable delay between outbound requests.
func Wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}

// RetryAfter parses delta seconds or an HTTP date. A valid elapsed date
// permits an immediate retry, while an invalid header leaves policy to the caller.
func RetryAfter(value string, now time.Time) (time.Duration, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		if seconds < 0 || seconds > int64((1<<63-1)/time.Second) {
			return 0, false
		}
		return time.Duration(seconds) * time.Second, true
	}
	when, err := http.ParseTime(value)
	if err != nil {
		return 0, false
	}
	return max(0, when.Sub(now)), true
}
