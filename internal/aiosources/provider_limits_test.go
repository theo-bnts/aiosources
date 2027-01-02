package aiosources

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
)

func TestAccountLimitStopsAllDebridBatchWithoutNegativeCacheOrUserDeletion(t *testing.T) {
	ctx, s, _ := testService(t)
	hashes := make([]string, 80)
	for i := range hashes {
		hashes[i] = fmt.Sprintf("%040x", i+1)
	}
	var requests atomic.Int32
	p := providerTest(t, func(w http.ResponseWriter, r *http.Request) {
		// Requests are paced, but different response goroutines can overlap.
		switch r.URL.Path {
		case "/v4.1/magnet/status":
			fmt.Fprint(w, `{"status":"success","data":{"magnets":[]}}`)
		case "/v4/magnet/upload":
			fmt.Fprint(w, `{"status":"success","data":{"magnets":[{"error":{"code":"MAGNET_TOO_MANY"}}]}}`)
		default:
			t.Error("account magnets were deleted to free capacity")
			w.WriteHeader(500)
		}
	})
	// Count actual transport calls without sharing an unsynchronized handler counter.
	p.Client.Transport = providerCountingTransport{base: p.Client.Transport, count: &requests}
	s.Providers = p
	c, _ := s.DB.AIOConfig(ctx)
	if err := s.Debrid.checkResourceTriggered(ctx, "alldebrid", "synthetic-key", "movie:tt1234567", hashes, c, "playback"); !debrid.StopChecks(err) || debrid.FailureCode(err) != "account_limit" {
		t.Fatal("full-account failure did not stop the batch", err)
	}
	if requests.Load() > 12 {
		t.Fatalf("continued probing a full account: %d calls", requests.Load())
	}
	availability, err := s.DB.Availability.AIOAvailability(ctx, "alldebrid", fingerprint("synthetic-key"), hashes, model.AvailabilityWindow{After: time.Now().Add(-time.Hour)})
	if err != nil || len(availability) != 0 {
		t.Fatal("quota failure became uncached availability", err)
	}
	before := requests.Load()
	if err := s.Debrid.checkResourceTriggered(ctx, "alldebrid", "synthetic-key", "movie:tt1234567", hashes, c, "playback"); err != nil || requests.Load() != before {
		t.Fatal("durable retry delay was bypassed", err)
	}
	runs, err := s.DB.Operations.ListOperations(ctx, model.OperationFilter{Kind: "cache"})
	if err != nil || runs.Total != 1 || !strings.Contains(runs.Items[0].Error, "limit") {
		t.Fatal("quota absent from operation history", runs, err)
	}
	encoded, _ := json.Marshal(runs)
	if strings.Contains(string(encoded), "synthetic-key") {
		t.Fatal("provider key retained in history")
	}
}

func TestProviderLimitPreservesCachedResultsAndRecoversAfterSavedRetryDelay(t *testing.T) {
	for _, service := range []string{"alldebrid", "torbox"} {
		t.Run(service, func(t *testing.T) {
			ctx, s, _ := testService(t)
			const key = "synthetic-key"
			known, pending := strings.Repeat("a", 40), strings.Repeat("b", 40)
			c, err := s.DB.AIOConfig(ctx)
			if err != nil {
				t.Fatal(err)
			}
			c.CacheMinutes = 60
			generation, err := s.DB.Availability.AIOCacheGeneration(ctx)
			if err != nil {
				t.Fatal(err)
			}
			resource := model.AIOResource{Generation: generation, Service: service, Account: fingerprint(key), Key: "movie:example", Hashes: []string{known, pending}, CheckedAt: time.Now(), LastAttempt: time.Now().Add(-20 * time.Minute), Retry: 1}
			if err := s.DB.Availability.SaveAIOResource(ctx, resource); err != nil {
				t.Fatal(err)
			}
			if err := s.DB.Availability.SaveAIOAvailability(ctx, service, resource.Account, model.AIOAvailability{Generation: generation, Hash: known, Cached: true, CheckedAt: resource.CheckedAt}); err != nil {
				t.Fatal(err)
			}
			var blocked atomic.Bool
			blocked.Store(true)
			var requests atomic.Int32
			p := providerTest(t, func(w http.ResponseWriter, r *http.Request) {
				if blocked.Load() {
					w.WriteHeader(http.StatusTooManyRequests)
					if service == "alldebrid" {
						fmt.Fprint(w, `{"status":"error","error":{"code":"MAGNET_TOO_MANY_ACTIVE"}}`)
					} else {
						fmt.Fprint(w, `{"success":false,"error":"ACTIVE_LIMIT","data":null}`)
					}
					return
				}
				switch r.URL.Path {
				case "/v4.1/magnet/status":
					fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":7,"hash":"%s","statusCode":4}]}}`, pending)
				case "/v4/magnet/files":
					fmt.Fprint(w, `{"status":"success","data":{"magnets":[{"id":7,"files":[{"n":"Example.mp4","s":100,"l":"https://files.example/item"}]}]}}`)
				case "/torrents/checkcached":
					if r.URL.Query().Get("hash") != pending {
						t.Error("retry included previously confirmed cached results")
					}
					fmt.Fprintf(w, `{"success":true,"data":{"%s":{"hash":"%s","name":"Example","size":100,"files":[]}}}`, pending, pending)
				default:
					t.Error("retry created or deleted a personal torrent")
					w.WriteHeader(500)
				}
			})
			p.Client.Transport = providerCountingTransport{base: p.Client.Transport, count: &requests}
			s.Providers = p
			if err := s.Debrid.checkResourceTriggered(ctx, service, key, resource.Key, resource.Hashes, c, "playback"); !debrid.StopChecks(err) {
				t.Fatal("provider limit did not stop verification", err)
			}
			values, err := s.DB.Availability.AIOAvailability(ctx, service, resource.Account, resource.Hashes, model.AvailabilityWindow{After: time.Now().Add(-time.Hour)})
			if err != nil || len(values) != 1 || !values[0].Cached || values[0].Hash != known {
				t.Fatal("quota failure changed saved availability", values, err)
			}
			before := requests.Load()
			if err := s.Debrid.checkResourceTriggered(ctx, service, key, resource.Key, resource.Hashes, c, "playback"); err != nil || requests.Load() != before {
				t.Fatal("provider limit bypassed the saved retry delay", err)
			}
			resource, found, err := s.DB.Availability.AIOResource(ctx, service, resource.Account, resource.Key)
			if err != nil || !found {
				t.Fatal("retry checkpoint lost", err)
			}
			policy, err := s.DB.Runtime.RuntimeValues(ctx, "debrid_retries")
			if err != nil {
				t.Fatal(err)
			}
			delay := model.RetryBackoff(resource.Retry-1, time.Duration(policy["delay_minutes"])*time.Minute, time.Duration(policy["maximum_hours"])*time.Hour)
			resource.LastAttempt = time.Now().Add(-delay - time.Minute)
			resource.Generation = generation
			if err := s.DB.Availability.SaveAIOResource(ctx, resource); err != nil {
				t.Fatal(err)
			}
			blocked.Store(false)
			if err := s.Debrid.checkResourceTriggered(ctx, service, key, resource.Key, resource.Hashes, c, "playback"); err != nil || requests.Load() <= before {
				t.Fatal("next due check did not recover", err)
			}
			values, err = s.DB.Availability.AIOAvailability(ctx, service, resource.Account, resource.Hashes, model.AvailabilityWindow{After: time.Now().Add(-time.Hour)})
			if err != nil || len(values) != 2 || !values[0].Cached || !values[1].Cached {
				t.Fatal("recovered check lost availability", values, err)
			}
			runs, err := s.DB.Operations.ListOperations(ctx, model.OperationFilter{Kind: "cache"})
			if err != nil || runs.Total != 2 || runs.Items[0].Status != "succeeded" || runs.Items[1].Status != "failed" {
				t.Fatal("failure and recovery missing from history", runs, err)
			}
		})
	}
}

type providerCountingTransport struct {
	base  http.RoundTripper
	count *atomic.Int32
}

func (p providerCountingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	p.count.Add(1)
	return p.base.RoundTrip(r)
}
