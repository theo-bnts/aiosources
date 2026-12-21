package connectors

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/torznab"
)

func TestFailureCodeAndLocalRetryPolicy(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"torznab_stalled", fmt.Errorf("wrap: %w", torznab.ErrPaginationStalled), "stalled"},
		{"torznab_rate_limited", fmt.Errorf("wrap: %w", torznab.ErrRateLimited), "http"},
		{"outbound_settings", fmt.Errorf("wrap: %w", outbound.ErrSettings), "configuration"},
		{"response_limit", errResponseLimit, "parse"},
	}
	for _, tc := range cases {
		if got := FailureCode(tc.err); got != tc.want {
			t.Fatalf("%s: FailureCode()=%q, want %q", tc.name, got, tc.want)
		}
	}

	transport := &connectorTransport{
		client: &Client{
			transientFailure: func(context.Context, Response, time.Time, int, bool) error { return nil },
		},
	}
	if code := transport.readFailure(context.Background(), http.MethodGet, outbound.ErrUnavailable); code != "" {
		t.Fatalf("outbound.ErrUnavailable must not retry as remote read failure, got %q", code)
	}
	if code := transport.readFailure(context.Background(), http.MethodGet, outbound.ErrSettings); code != "" {
		t.Fatalf("outbound.ErrSettings must not retry as remote read failure, got %q", code)
	}
}
