package debrid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

func extendedProviderTest(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	p := providerTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-key" || r.URL.Query().Has("apikey") || r.URL.Query().Has("token") {
			t.Error("provider credential transport changed")
		}
		handler(w, r)
	})
	p.RDBase, p.PMBase, p.DLBase, p.DBBase = p.ADBase, p.ADBase, p.ADBase, p.ADBase
	return p
}

func TestDuplicateFileNamesOnlyBlockTheFileTheyDescribe(t *testing.T) {
	episode, _ := release.ParseID("tt123:2:1", "series")
	for _, tc := range []struct {
		name, duplicate, code string
		resource              release.Resource
	}{
		{"accessory", "cover.jpg", "", episode},
		{"requested episode", "Example.S02E01.mkv", "provider_error", episode},
		{"requested movie", "Example.S02E01.mkv", "provider_error", release.Resource{Type: "movie"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := []model.AIOFile{
				{Path: "Example.S02E01.mkv", Size: 100, Link: "https://cdn.example/chosen"},
				{Path: tc.duplicate, Size: 100, Link: "https://cdn.example/one"},
				{Path: tc.duplicate, Size: 100, Link: "https://cdn.example/two"},
			}
			if !validProviderFiles(files) {
				t.Fatal("a repeated name rejected the whole release")
			}
			result, err := selectDirectPlayback(files, tc.resource)
			if tc.code == "" && (err != nil || result.URL != "https://cdn.example/chosen") {
				t.Fatal("an accessory blocked the requested episode", err)
			}
			if tc.code != "" && !errors.Is(err, ErrNoMatchingFile) {
				t.Fatal("one of two files with the same name was chosen silently", result.URL, err)
			}
		})
	}
}

func TestProviderFilesRejectUnsafeNames(t *testing.T) {
	for _, file := range []model.AIOFile{{Path: ""}, {Path: "Example\r\n.mkv"}, {Path: strings.Repeat("a", 4097)}, {Path: "Example.mkv", Size: -1}} {
		if validProviderFiles([]model.AIOFile{file}) {
			t.Fatalf("unsafe file accepted: %q", file.Path[:min(len(file.Path), 20)])
		}
	}
	if _, ok := tbFiles([]byte(`[{"id":1,"name":"Example\n.mkv","size":1}]`)); ok {
		t.Fatal("TorBox accepted an unsafe name")
	}
}

func TestRealDebridNamesATorrentPackedIntoOneArchive(t *testing.T) {
	for links, code := range map[int]string{1: "packed_archive", 2: "invalid_response", 3: ""} {
		var item rdTorrent
		if err := json.Unmarshal([]byte(`{"files":[{"id":1,"path":"/Example.S01E01.mkv","bytes":100,"selected":1},{"id":2,"path":"/Example.S01E02.mkv","bytes":100,"selected":1},{"id":3,"path":"/Example.S01E03.mkv","bytes":100,"selected":1}]}`), &item); err != nil {
			t.Fatal(err)
		}
		for i := range links {
			item.Links = append(item.Links, fmt.Sprintf("https://provider.example/%d", i))
		}
		if _, err := rdFiles(item, true); FailureCode(err) != code {
			t.Fatalf("%d links for 3 files: %q", links, FailureCode(err))
		}
	}
}

func TestDeepbridRequestsOneLinkOnceFilesAreKnown(t *testing.T) {
	hash := strings.Repeat("a", 40)
	order := []int{1, 2, 3, 4, 5, 6}
	generated := []string{}
	p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/torrents/info":
			links := []string{}
			for _, episode := range order {
				links = append(links, fmt.Sprintf("https://www.deepbrid.example/file/%d", episode))
			}
			body, _ := json.Marshal(map[string]any{"error": 0, "id": "17", "status": "downloaded", "filename": "Example.S01", "links": links})
			_, _ = w.Write(body)
		case "/generate/link":
			_ = r.ParseForm()
			generated = append(generated, r.Form.Get("link"))
			var episode int
			_, _ = fmt.Sscanf(r.Form.Get("link"), "https://www.deepbrid.example/file/%d", &episode)
			fmt.Fprintf(w, `{"error":0,"filename":"Example.S01E%02d.mkv","size":"100 MB","link":"https://cdn.example/%d"}`, episode, episode)
		default:
			t.Error("unexpected provider request", r.URL.Path)
		}
	})
	play := func(episode string, known []model.AIOFile) Playback {
		t.Helper()
		generated = nil
		r, _ := release.ParseID("tt123:1:"+episode, "series")
		result, err := p.Prepare(t.Context(), "deepbrid", "synthetic-key", hash, "unused", r, true, "17", known, func(string) error { return nil })
		if err != nil || result.URL != "https://cdn.example/"+episode || len(result.Files) != 6 {
			t.Fatalf("episode %s: %q with %d files, %v", episode, result.URL, len(result.Files), err)
		}
		return result
	}
	known := play("2", nil).Files
	if len(generated) != 6 {
		t.Fatal("the first playback did not read every name", len(generated))
	}
	play("5", known)
	if len(generated) != 1 {
		t.Fatal("a known release requested every link again", len(generated))
	}
	if files, err := p.DBFiles(t.Context(), "synthetic-key", "17", known); err != nil || len(files) != 6 || len(generated) != 1 {
		t.Fatal("confirming availability requested download links", len(generated), err)
	}
	slices.Reverse(order)
	play("5", known)
	if len(generated) != 7 {
		t.Fatal("reordered links were not read again", len(generated))
	}
}

func TestExtendedProviderCredentialsRequireUsablePremiumAccounts(t *testing.T) {
	for _, tc := range []struct {
		service, path, response string
		valid                   bool
	}{
		{"realdebrid", "/user", `{"type":"premium","premium":3600}`, true},
		{"realdebrid", "/user", `{"type":"free","premium":0}`, false},
		{"realdebrid", "/user", `{}`, false},
		{"premiumize", "/account/info", fmt.Sprintf(`{"status":"success","customer_id":"1","premium_until":%d}`, time.Now().Add(time.Hour).Unix()), true},
		{"premiumize", "/account/info", `{"status":"success","customer_id":"1","premium_until":null}`, false},
		{"debridlink", "/account/infos", `{"success":true,"value":{"accountType":1,"premiumLeft":3600}}`, true},
		{"debridlink", "/account/infos", `{"success":true,"value":{"accountType":2,"premiumLeft":0}}`, true},
		{"debridlink", "/account/infos", `{"success":true,"value":{"accountType":0,"premiumLeft":0}}`, false},
		{"torbox", "/user/me", `{"success":true,"data":{"id":1,"plan":2}}`, true},
		{"torbox", "/user/me", `{"success":true,"data":{"id":1}}`, true},
		{"torbox", "/user/me", `{"success":true,"data":{"id":1,"plan":0}}`, false},
		{"deepbrid", "/user", `{"type":"premium"}`, true},
		{"deepbrid", "/user", `{"type":"free"}`, false},
		{"deepbrid", "/user", `{"error":401,"message":"do not expose upstream-private-data"}`, false},
	} {
		t.Run(tc.service+tc.response, func(t *testing.T) {
			p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path || r.Method != "GET" {
					t.Error("wrong account endpoint")
				}
				fmt.Fprint(w, tc.response)
			})
			err := p.ValidateKey(context.Background(), tc.service, "synthetic-key")
			if (err == nil) != tc.valid {
				t.Fatalf("unexpected account validation: %v", err)
			}
			if err != nil && strings.Contains(err.Error(), "private-data") {
				t.Fatal("upstream error leaked")
			}
		})
	}
}

func TestExtendedProviderErrorsRetainCategoriesAndRetryHints(t *testing.T) {
	for _, tc := range []struct {
		service, raw, category string
		status                 int
	}{
		{"realdebrid", `{"error_code":8,"error":"private upstream detail"}`, "authentication", 401},
		{"realdebrid", `{"error_code":21,"error":"private upstream detail"}`, "account_limit", 403},
		{"realdebrid", `{"error_code":21,"error":"private upstream detail"}`, "account_limit", 503},
		{"realdebrid", `{"error_code":21,"error":"private upstream detail"}`, "account_limit", 509},
		{"realdebrid", `{"error_code":7,"error":"private upstream detail"}`, "provider_unavailable", 503},
		{"realdebrid", `{"error_code":19,"error":"private upstream detail"}`, "transfer_failed", 503},
		{"realdebrid", `{"error_code":24,"error":"private upstream detail"}`, "transfer_failed", 503},
		{"realdebrid", `{"error_code":25,"error":"private upstream detail"}`, "provider_unavailable", 503},
		{"realdebrid", `{"error_code":22,"error":"private upstream detail"}`, "address_blocked", 403},
		{"realdebrid", `{"error_code":34,"error":"private upstream detail"}`, "rate_limit", 429},
		{"realdebrid", `{"error_code":30,"error":"private upstream detail"}`, "invalid_torrent", 400},
		{"debridlink", `{"success":false,"error":"badToken"}`, "authentication", 401},
		{"debridlink", `{"success":false,"error":"maxTorrent"}`, "account_limit", 429},
		{"debridlink", `{"success":false,"error":"torrentTooBig"}`, "file_too_large", 400},
		{"debridlink", `{"success":false,"error":"notAddTorrent"}`, "invalid_torrent", 422},
		{"debridlink", `{"success":false,"error":"floodDetected"}`, "rate_limit", 400},
		{"premiumize", `{"status":"error","code":"authentication_failed","message":"private upstream detail"}`, "authentication", 200},
		{"premiumize", `{"status":"error","code":"account_limit_reached"}`, "account_limit", 200},
		{"premiumize", `{"status":"error","code":"not_found"}`, "not_found", 200},
		{"premiumize", `{"status":"error","code":"semi_permanent_error","message":"private upstream detail"}`, "account_limit", 200},
		{"premiumize", `{"status":"error","code":"permanent_error","message":"private upstream limit"}`, "provider_error", 200},
		{"premiumize", `{"status":"error","code":"invalid_request","message":"private upstream premium"}`, "provider_error", 200},
		{"premiumize", `{"status":"error","code":"service_unsupported","message":"private upstream torrent"}`, "provider_error", 200},
		{"premiumize", `{"status":"error","code":"link_generation_failed","message":"private upstream detail"}`, "provider_error", 200},
		{"premiumize", `{"status":"error","code":"transient_error","message":"private upstream detail"}`, "provider_error", 200},
		{"premiumize", `{"status":"error","code":"service_down","message":"private upstream detail"}`, "provider_unavailable", 200},
		{"deepbrid", `{"error":2,"message":"private upstream detail"}`, "subscription", 200},
		{"deepbrid", `{"error":429}`, "rate_limit", 429},
		{"deepbrid", `{"error":503}`, "provider_unavailable", 503},
	} {
		t.Run(fmt.Sprint(tc.service, tc.category, tc.status), func(t *testing.T) {
			p := extendedProviderTest(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "27")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.raw)
			})
			var out any
			err := p.providerJSON(context.Background(), tc.service, "synthetic-key", "GET", "test", nil, &out)
			if FailureCode(err) != tc.category {
				t.Fatalf("wrong failure: %v", err)
			}
			if strings.Contains(err.Error(), "private upstream") {
				t.Fatal("upstream error retained")
			}
			var failure *Error
			if (tc.category == "rate_limit" || tc.category == "provider_unavailable") && (!errors.As(err, &failure) || failure.RetryAfter != 27) {
				t.Fatalf("lost retry deadline: %v", err)
			}
		})
	}
}

func TestPremiumizeListingFailureStopsTheBatchOnlyWhenItConcernsTheService(t *testing.T) {
	hashes := []string{strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)}
	const usable = `{"status":"success","content":[{"path":"Example.S01E02.mkv","size":100,"link":"https://cdn.example/two.mkv"}]}`
	for _, tc := range []struct {
		name, first, second string
		calls, items        int
		code                string
	}{
		{"account limit", `{"status":"error","code":"rate_limit_reached"}`, usable, 1, 1, "rate_limit"},
		{"outage", `{"status":"error","code":"service_down"}`, usable, 1, 1, "provider_unavailable"},
		{"unusable listing", `{"status":"success","content":[{"path":"Example.S01E02.mkv","size":100}]}`, usable, 2, 2, ""},
		{"refused torrent", `{"status":"error","code":"link_generation_failed"}`, usable, 2, 2, ""},
		{"limit after a refused torrent", `{"status":"error","code":"link_generation_failed"}`, `{"status":"error","code":"rate_limit_reached"}`, 2, 1, "rate_limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/cache/check" {
					fmt.Fprint(w, `{"status":"success","response":[false,true,true]}`)
					return
				}
				if r.URL.Path != "/transfer/directdl" {
					t.Error("unexpected provider request")
				}
				calls++
				if calls == 1 {
					fmt.Fprint(w, tc.first)
				} else {
					fmt.Fprint(w, tc.second)
				}
			})
			items, err := p.PMCheck(t.Context(), "synthetic-key", hashes)
			if FailureCode(err) != tc.code || calls != tc.calls || len(items) != tc.items {
				t.Fatalf("got %+v after %d calls: %v", items, calls, err)
			}
			for _, item := range items {
				if item.Hash == hashes[1] || item.Cached != (len(item.Files) > 0) {
					t.Fatalf("an incomplete listing was published: %+v", item)
				}
			}
		})
	}
}

func TestRealDebridCacheChecksReadOnlyAndLeaveMissingHashesUnknown(t *testing.T) {
	hash, missing := strings.Repeat("a", 40), strings.Repeat("b", 40)
	p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Fatal("availability started or changed a torrent")
		}
		switch r.URL.Path {
		case "/torrents":
			fmt.Fprintf(w, `[{"id":"ready","hash":"%s","status":"downloaded"}]`, hash)
		case "/torrents/info/ready":
			fmt.Fprintf(w, `{"id":"ready","hash":"%s","status":"downloaded","files":[{"id":1,"path":"/Example.S01E02.mkv","bytes":100,"selected":1}],"links":["https://provider.example/one"]}`, hash)
		default:
			t.Fatal("unexpected availability endpoint")
		}
	})
	items, err := p.RDCheck(context.Background(), "synthetic-key", []string{hash, missing})
	if err != nil || len(items) != 1 || !items[0].Cached || items[0].Hash != hash || items[0].Shareable || len(items[0].Files) != 1 {
		t.Fatalf("unsafe account availability: %+v %v", items, err)
	}
}

func TestRealDebridUsesSelectedFileLinkOrderAndHandlesEmptyResponses(t *testing.T) {
	hash := strings.Repeat("a", 40)
	selected, additions := false, 0
	p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/torrents/addMagnet":
			additions++
			w.WriteHeader(201)
			fmt.Fprint(w, `{"id":"new"}`)
		case "/torrents/info/new":
			if !selected {
				fmt.Fprintf(w, `{"id":"new","hash":"%s","status":"waiting_files_selection","files":[{"id":4,"path":"/Example.S01E02.mkv","bytes":100,"selected":0}],"links":[]}`, hash)
				return
			}
			fmt.Fprintf(w, `{"id":"new","hash":"%s","status":"downloaded","files":[{"id":3,"path":"/Example.S01E01.mkv","bytes":200,"selected":0},{"id":4,"path":"/Example.S01E02.mkv","bytes":100,"selected":1}],"links":["https://provider.example/episode-two"]}`, hash)
		case "/torrents/selectFiles/new":
			selected = true
			w.WriteHeader(204)
		case "/unrestrict/link":
			_ = r.ParseForm()
			if r.Form.Get("link") != "https://provider.example/episode-two" {
				t.Error("wrong selected-file link")
			}
			fmt.Fprint(w, `{"download":"https://cdn.example/episode-two.mkv"}`)
		default:
			t.Fatal("unexpected playback endpoint")
		}
	})
	r, _ := release.ParseID("tt123:1:2", "series")
	prepared := ""
	result, err := p.rdPrepare(context.Background(), "synthetic-key", hash, "magnet:?xt=urn:btih:"+hash, r, false, "", func(id string) error { prepared = id; return nil })
	if err != nil || result.URL != "https://cdn.example/episode-two.mkv" || prepared != "new" || additions != 1 {
		t.Fatalf("playback: %+v %v", result, err)
	}
}

func TestPremiumizeBatchOrderAndExactEpisodeSelection(t *testing.T) {
	hash, missing := strings.Repeat("a", 40), strings.Repeat("b", 40)
	p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.URL.Path {
		case "/cache/check":
			if len(r.Form["items[]"]) == 2 {
				fmt.Fprint(w, `{"status":"success","response":[true,false]}`)
			} else {
				fmt.Fprint(w, `{"status":"success","response":[true]}`)
			}
		case "/transfer/directdl":
			fmt.Fprint(w, `{"status":"success","content":[{"path":"Example.S01E01.mkv","size":200,"link":"https://cdn.example/one"},{"path":"Example.S01E02.mkv","size":100,"link":"https://cdn.example/two"}]}`)
		default:
			t.Fatal("cache hit created a cloud transfer")
		}
	})
	items, err := p.PMCheck(context.Background(), "synthetic-key", []string{hash, missing})
	if err != nil || len(items) != 2 || !items[0].Cached || items[1].Cached || !items[0].Shareable || len(items[0].Files) != 2 {
		t.Fatalf("batch result: %+v %v", items, err)
	}
	r, _ := release.ParseID("tt123:1:2", "series")
	result, err := p.pmPrepare(context.Background(), "synthetic-key", hash, "unused", r, true, "", func(string) error { t.Fatal("unexpected transfer"); return nil })
	if err != nil || result.URL != "https://cdn.example/two" {
		t.Fatalf("episode selection: %+v %v", result, err)
	}
}

func TestPremiumizeTransferListIsRecordedAsInventory(t *testing.T) {
	p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/transfer/list" {
			t.Error("unexpected provider request", r.URL.Path)
		}
		fmt.Fprint(w, `{"status":"success","transfers":[{"id":"known","status":"running"}]}`)
	})
	r, _ := release.ParseID("tt123", "movie")
	history := &CallLog{}
	_, err := p.pmPrepare(WithRecorder(t.Context(), history), "synthetic-key", strings.Repeat("a", 40), "unused", r, false, "known", func(string) error { t.Fatal("unexpected transfer"); return nil })
	if calls := history.Calls(); !errors.Is(err, ErrPending) || len(calls) != 1 || calls[0].Phase != "provider_inventory" {
		t.Fatalf("transfer list call: %+v %v", calls, err)
	}
}

func TestDebridLinkCachedOnlySendsHashWithoutTrackerAndUsesReadyFile(t *testing.T) {
	hash := strings.Repeat("a", 40)
	p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/seedbox/add" || r.Header.Get("Content-Type") != "application/json" {
			t.Fatal("wrong seedbox request")
		}
		var body struct {
			URL string `json:"url"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.URL != hash {
			t.Fatal("cached-only request included a magnet or tracker")
		}
		fmt.Fprintf(w, `{"success":true,"value":{"id":"ready","hashString":"%s","downloadPercent":100,"isZip":false,"files":[{"name":"Example.S01E01.mkv","size":200,"downloadUrl":"https://cdn.example/one","downloadPercent":100},{"name":"Example.S01E02.mkv","size":100,"downloadUrl":"https://cdn.example/two","downloadPercent":100}]}}`, hash)
	})
	r, _ := release.ParseID("tt123:1:2", "series")
	result, err := p.dlPrepare(context.Background(), "synthetic-key", hash, "magnet:?xt=urn:btih:"+hash+"&tr=https://private.example/passkey", r, true, "", func(string) error { return nil })
	if err != nil || result.URL != "https://cdn.example/two" {
		t.Fatalf("cached playback: %+v %v", result, err)
	}
}

func TestExtendedReadinessNeverRecreatesDeletedTransfers(t *testing.T) {
	for _, service := range []string{"realdebrid", "premiumize", "debridlink", "deepbrid"} {
		t.Run(service, func(t *testing.T) {
			p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					t.Fatal("deleted transfer was recreated")
				}
				switch service {
				case "realdebrid":
					w.WriteHeader(404)
					fmt.Fprint(w, `{"error_code":7,"error":"not found"}`)
				case "premiumize":
					fmt.Fprint(w, `{"status":"success","transfers":[]}`)
				case "debridlink":
					fmt.Fprint(w, `{"success":true,"value":[]}`)
				case "deepbrid":
					fmt.Fprint(w, `{"error":1,"message":"No data"}`)
				}
			})
			r, _ := release.ParseID("tt123", "movie")
			hash := strings.Repeat("a", 40)
			save := func(string) error { t.Fatal("new transfer ID issued"); return nil }
			var err error
			switch service {
			case "realdebrid":
				_, err = p.rdPrepare(context.Background(), "synthetic-key", hash, "unused", r, true, "gone", save)
			case "premiumize":
				_, err = p.pmPrepare(context.Background(), "synthetic-key", hash, "unused", r, true, "gone", save)
			case "debridlink":
				_, err = p.dlPrepare(context.Background(), "synthetic-key", hash, "unused", r, true, "gone", save)
			case "deepbrid":
				_, err = p.dbPrepare(context.Background(), "synthetic-key", "unused", r, true, "17", nil, save)
			}
			if FailureCode(err) != "not_found" {
				t.Fatalf("deleted transfer not reported consistently: %v", err)
			}
		})
	}
}

func TestDeepbridRequiresExplicitDownloadAndRejectsAmbiguousFiles(t *testing.T) {
	hash := strings.Repeat("a", 40)
	calls := 0
	p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch r.URL.Path {
		case "/torrents/add":
			fmt.Fprint(w, `{"error":0,"id":17}`)
		case "/torrents/info":
			fmt.Fprint(w, `{"error":0,"id":"17","status":"downloaded","filename":"Example.S01.zip","links":["https://www.deepbrid.com/mytorrents?file=one"]}`)
		case "/generate/link":
			fmt.Fprint(w, `{"error":0,"filename":"Example.S01.zip","link":"https://cdn.example/pack.zip"}`)
		default:
			t.Fatal("unexpected deepbrid request")
		}
	})
	r, _ := release.ParseID("tt123:1:2", "series")
	_, err := p.dbPrepare(context.Background(), "synthetic-key", "unused", r, true, "", nil, func(string) error { return nil })
	if FailureCode(err) != "not_cached" || calls != 0 {
		t.Fatal("cached-only request submitted a torrent")
	}
	id := ""
	_, err = p.dbPrepare(context.Background(), "synthetic-key", "magnet:?xt=urn:btih:"+hash, r, false, "", nil, func(value string) error { id = value; return nil })
	if err == nil || id != "17" || calls != 3 {
		t.Fatalf("unsafe archive playback: %v", err)
	}
}

func TestRealDebridCheckSkipsPerItemFailuresAndContinues(t *testing.T) {
	badNotFound := strings.Repeat("a", 40)
	badFiles := strings.Repeat("b", 40)
	good := strings.Repeat("c", 40)
	p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/torrents":
			fmt.Fprintf(w, `[{"id":"one","hash":"%s","status":"downloaded"},{"id":"two","hash":"%s","status":"downloaded"},{"id":"three","hash":"%s","status":"downloaded"}]`, badNotFound, badFiles, good)
		case "/torrents/info/one":
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error_code":7,"error":"not found"}`)
		case "/torrents/info/two":
			fmt.Fprintf(w, `{"id":"two","hash":"%s","status":"downloaded","files":null}`, badFiles)
		case "/torrents/info/three":
			fmt.Fprintf(w, `{"id":"three","hash":"%s","status":"downloaded","files":[{"id":1,"path":"/Example.S01E02.mkv","bytes":100,"selected":1}],"links":["https://provider.example/three"]}`, good)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(500)
		}
	})
	items, err := p.RDCheck(t.Context(), "synthetic-key", []string{badNotFound, badFiles, good})
	if err != nil || len(items) != 1 || items[0].Hash != good || !items[0].Cached {
		t.Fatalf("expected RDCheck to skip per-item errors and return good item, got items=%+v err=%v", items, err)
	}
}
