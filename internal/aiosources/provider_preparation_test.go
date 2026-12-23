package aiosources

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

func TestProviderPreparationIsBoundToServiceAccountAndTorrent(t *testing.T) {
	_, s, _ := testService(t)
	hash := strings.Repeat("a", 40)
	for _, service := range []string{"realdebrid", "premiumize", "debridlink", "deepbrid"} {
		token, err := s.Player.sealPreparation(service, "synthetic-account-key", hash, "17")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(token, "synthetic-account-key") {
			t.Fatal("key entered preparation")
		}
		if id, err := s.Player.openPreparation(service, "synthetic-account-key", hash, token); err != nil || id != "17" {
			t.Fatalf("continuation lost: %v", err)
		}
		for _, other := range []struct{ service, key, hash string }{{service, "other-account-key", hash}, {service, "synthetic-account-key", strings.Repeat("b", 40)}, {"torbox", "synthetic-account-key", hash}} {
			if _, err := s.Player.openPreparation(other.service, other.key, other.hash, token); err == nil {
				t.Fatal("preparation crossed its account/resource boundary")
			}
		}
		data, _ := json.Marshal(providerPreparation{service, fingerprint("synthetic-account-key"), hash, "17", time.Now().Add(-time.Second).Unix()})
		sealed, err := s.Vault.Seal("provider-preparation-v1", data)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Player.openPreparation(service, "synthetic-account-key", hash, base64.RawURLEncoding.EncodeToString(sealed)); err == nil {
			t.Fatal("expired continuation accepted")
		}
	}
}

func TestVisitorPreparationIsBoundedAndStripsDownloadCredentials(t *testing.T) {
	ctx, s, conn := testService(t)
	hash := strings.Repeat("a", 40)
	s.Debrid.rememberVisitorPreparation("deepbrid", "visitor-key", hash, "17", []model.AIOFile{{Path: "Example.mkv", Size: 100, ID: 9, Link: "https://cdn.example/visitor-private-link"}}, 1)
	item := s.Debrid.visitorPreparation("deepbrid", "visitor-key", hash)
	if len(item.Files) != 1 || item.Files[0].Link != "" || item.Files[0].ID != 0 {
		t.Fatal("account-bound link retained in visitor metadata")
	}
	if s.Debrid.visitorPreparation("deepbrid", "other-key", hash).ID != "" {
		t.Fatal("visitor account crossover")
	}
	for i := range 520 {
		s.Debrid.rememberVisitorPreparation("deepbrid", itoa64(int64(i)), hash, "17", nil, 0)
	}
	if len(s.Debrid.visitorPreparations) > 512 {
		t.Fatal("visitor state grew without a bound")
	}
	var count int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_preparations`).Scan(&count); err != nil || count != 0 {
		t.Fatal("visitor preparation persisted in PostgreSQL")
	}
}

func TestDeepbridPlaybackReusesTheFileNamesAlreadyRead(t *testing.T) {
	for _, public := range []bool{false, true} {
		t.Run(fmt.Sprintf("public=%t", public), func(t *testing.T) {
			ctx, s, _ := testService(t)
			hash := strings.Repeat("a", 40)
			var generated atomic.Int32
			s.Providers = extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/torrents/info" {
					fmt.Fprint(w, `{"error":0,"id":"17","status":"downloaded","filename":"Example.S01","links":["https://www.deepbrid.example/file/1","https://www.deepbrid.example/file/2","https://www.deepbrid.example/file/3"]}`)
					return
				}
				generated.Add(1)
				_ = r.ParseForm()
				episode := strings.TrimPrefix(r.Form.Get("link"), "https://www.deepbrid.example/file/")
				fmt.Fprintf(w, `{"error":0,"filename":"Example.S01E0%s.mkv","size":"100 MB","link":"https://files.example/%s"}`, episode, episode)
			})
			if public {
				s.Debrid.rememberVisitorPreparation("deepbrid", "synthetic-key", hash, "17", nil, 0)
			} else if err := s.DB.Availability.SaveAIOPreparation(ctx, "deepbrid", fingerprint("synthetic-key"), hash, "17"); err != nil {
				t.Fatal(err)
			}
			generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
			for attempt, want := range []int32{3, 1, 1} {
				generated.Store(0)
				r, _ := release.ParseID(fmt.Sprintf("tt1234567:1:%d", attempt+1), "series")
				link, err := s.Player.prepareProvider(ctx, "deepbrid", "synthetic-key", model.AIORecord{Hash: hash}, "unused", r, true, playbackPolicy{}, generation, public)
				if err != nil || link != fmt.Sprintf("https://files.example/%d", attempt+1) || generated.Load() != want {
					t.Fatalf("playback %d: %q after %d link requests, %v", attempt+1, link, generated.Load(), err)
				}
			}
		})
	}
}
