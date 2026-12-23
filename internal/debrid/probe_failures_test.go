package debrid

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

func TestDebridLinkPropagatesCancellationWithoutStartingMoreChecks(t *testing.T) {
	p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("a cancelled availability check contacted the provider")
		w.WriteHeader(500)
	})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	items, err := p.DLCheck(ctx, "synthetic-key", strings.Repeat("a", 40), func(string) bool { return true })
	if !errors.Is(err, context.Canceled) || len(items) != 0 {
		t.Fatalf("cancellation was lost: items=%d code=%s", len(items), FailureCode(err))
	}
}

func TestDebridLinkRecordsUncachedOnBareHash422AndIncompletePercent(t *testing.T) {
	hashes := []string{strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)}
	calls := 0
	p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/seedbox/add" {
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		calls++
		switch calls {
		case 1:
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"success":false,"error":"notAddTorrent"}`)
		case 2:
			fmt.Fprintf(w, `{"success":true,"value":{"id":"partial","hashString":"%s","downloadPercent":42,"files":[{"name":"Example.mkv","size":100,"downloadUrl":"","downloadPercent":42}]}}`, hashes[1])
		case 3:
			fmt.Fprintf(w, `{"success":true,"value":{"id":"ready","hashString":"%s","downloadPercent":100,"files":[{"name":"Example.mkv","size":100,"downloadUrl":"https://cdn.example/video","downloadPercent":100}]}}`, hashes[2])
		}
	})
	items := []model.AIOAvailability{}
	for _, hash := range hashes {
		observed, err := p.DLCheck(t.Context(), "synthetic-key", hash, func(string) bool { return true })
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		items = append(items, observed...)
	}
	if len(items) != 3 {
		t.Fatalf("expected 3 observations (2 uncached + 1 cached), got %d: %+v", len(items), items)
	}
	if items[0].Hash != hashes[0] || items[0].Cached || !items[0].Shareable {
		t.Fatalf("expected HTTP 422 bare-hash probe to record shareable uncached, got %+v", items[0])
	}
	if items[1].Hash != hashes[1] || items[1].Cached || !items[1].Shareable {
		t.Fatalf("expected <100%% progress to record shareable uncached, got %+v", items[1])
	}
	if items[2].Hash != hashes[2] || !items[2].Cached || !items[2].Shareable || len(items[2].Files) != 1 {
		t.Fatalf("expected 100%% ready item to record shareable cached, got %+v", items[2])
	}
}

func TestDebridLinkDoesNotReadAnotherRefusalAsUncached(t *testing.T) {
	hash := strings.Repeat("d", 40)
	p := extendedProviderTest(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		fmt.Fprint(w, `{"success":false,"error":"accountLocked"}`)
	})
	items, err := p.DLCheck(t.Context(), "synthetic-key", hash, func(string) bool { return false })
	if len(items) != 0 || FailureCode(err) != "provider_error" {
		t.Fatalf("an account refusal was recorded as availability: items=%+v err=%v", items, err)
	}
	_, err = p.dlPrepare(t.Context(), "synthetic-key", hash, "magnet:?xt=urn:btih:"+hash, release.Resource{Type: "movie"}, true, "", func(string) error { return nil })
	if FailureCode(err) != "provider_error" {
		t.Fatalf("an account refusal was reported as not cached: %v", err)
	}
}

func TestDebridLinkCachedOnlyPrepareMapsBareHash422ToNotCached(t *testing.T) {
	hash := strings.Repeat("d", 40)
	p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		fmt.Fprint(w, `{"success":false,"error":"notAddTorrent"}`)
	})
	_, err := p.dlPrepare(t.Context(), "synthetic-key", hash, "magnet:?xt=urn:btih:"+hash, release.Resource{Type: "movie"}, true, "", func(string) error { return nil })
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != "not_cached" || pe.HTTPStatus() != http.StatusConflict {
		t.Fatalf("expected not_cached (409) on cached-only bare-hash 422, got %v", err)
	}
}
