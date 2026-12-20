package outbound

import (
	"context"
	"errors"
	"net/http"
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
