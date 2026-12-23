package aiosources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/release"
)

func TestArchiveFilenameSanitization(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"Example.Pixelweave.2025.v26.0", "Example.Pixelweave.2025.v26.0.zip"},
		{"App/With\\Bad:Chars*?\"<>|\x00\n", "App_With_Bad_Chars______.zip"},
		{"Already.Archived.ZIP", "Already.Archived.zip"},
		{"...", "download.zip"},
		{"", "download.zip"},
		{"   .zip  ", "download.zip"},
		{"Le Verger Ambré", "Le Verger Ambré.zip"},
	}
	for _, tc := range cases {
		if got := ArchiveFilename(tc.input); got != tc.want {
			t.Errorf("ArchiveFilename(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
	long := strings.Repeat("é", 180)
	got := ArchiveFilename(long)
	if !strings.HasSuffix(got, ".zip") || len(got) > 204 || !utf8.ValidString(got) {
		t.Fatalf("long archive filename invalid: len=%d valid=%t name=%q", len(got), utf8.ValidString(got), got)
	}
}

func TestSelectArchiveEntriesValidation(t *testing.T) {
	r := release.Resource{Type: "software", AllFiles: true}
	files := []model.AIOFile{
		{Path: "App/setup.exe", Size: 100, Link: "https://files.example/setup"},
		{Path: "App/empty.cfg", Size: 0, Link: ""},
		{Path: "App/README.txt", Size: 20, Link: "https://files.example/readme"},
	}
	entries, total, err := debrid.SelectArchiveEntries(files, r, true)
	if err != nil || len(entries) != 2 || total != 100 {
		t.Fatalf("unexpected entries: %+v total=%d err=%v", entries, total, err)
	}
	if !entries[0].NeedsUnlock || entries[1].NeedsUnlock {
		t.Fatalf("unexpected unlock flags: %+v", entries)
	}

	if _, _, err := debrid.SelectArchiveEntries([]model.AIOFile{{Path: "App/bad.bin", Size: 50, Link: ""}}, r, true); !errors.Is(err, outbound.ErrInvalidResponse) {
		t.Fatalf("missing link for non-empty file should fail: %v", err)
	}
	if _, _, err := debrid.SelectArchiveEntries([]model.AIOFile{{Path: "App/bad.bin", Size: 50, Link: "http://insecure.example/x"}}, r, true); !errors.Is(err, outbound.ErrInvalidResponse) {
		t.Fatalf("non-HTTPS link should fail: %v", err)
	}

	tooMany := make([]model.AIOFile, model.MaxCatalogArchiveFiles+1)
	for i := range tooMany {
		tooMany[i] = model.AIOFile{Path: fmt.Sprintf("App/file-%04d.bin", i), Size: 1, Link: "https://files.example/f"}
	}
	if _, _, err := debrid.SelectArchiveEntries(tooMany, r, true); !errors.Is(err, debrid.ErrArchiveTooManyFiles) {
		t.Fatalf("expected ErrArchiveTooManyFiles, got %v", err)
	}
}

func seedTestSoftware(t *testing.T, ctx context.Context, s *Service, conn *pgx.Conn, provider, hash string) int64 {
	t.Helper()
	_, err := conn.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,software_key,display_title,years,software_data) VALUES('software','winget:example.studio','Example Studio','{2026}','{"vendor":"Example"}');
 INSERT INTO aiosources.aio_titles SELECT id,'Example Studio','example studio' FROM aiosources.aio_works WHERE software_key='winget:example.studio';`)
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{"title": "Example.Studio.2026.x64", "info_hash": hash, "size": 300, "categories": []int{4000}})
	if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES($1,'soft',$2)`, provider, payload); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
 SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture'
 FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.software_key='winget:example.studio'
 WHERE t.provider_id=$1 AND t.source_id='soft'`, provider); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM aiosources.aio_match_queue`); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := conn.QueryRow(ctx, `SELECT id FROM aiosources.aio_works WHERE software_key='winget:example.studio'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestSoftwareArchiveDownloadAllDebridAndTorBox(t *testing.T) {
	hash := strings.Repeat("c", 40)
	for _, service := range []string{"alldebrid", "torbox"} {
		t.Run(service, func(t *testing.T) {
			ctx, s, conn := testService(t)
			work := seedTestSoftware(t, ctx, s, conn, "fixture", hash)
			if err := s.Vault.Put(ctx, "soft_key", "synthetic-software-key"); err != nil {
				t.Fatal(err)
			}
			c, _ := s.DB.AIOConfig(ctx)
			if service == "torbox" {
				c.TorBoxSecret = "soft_key"
			} else {
				c.AllDebridSecret = "soft_key"
			}
			c.Trackers["fixture"] = model.AIOTracker{Private: true}
			if err := s.SaveConfig(ctx, c); err != nil {
				t.Fatal(err)
			}
			var uploaded atomic.Bool
			var unlocks atomic.Int32
			var zipRequests atomic.Int32
			s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v4.1/magnet/status":
					if uploaded.Load() {
						fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":17,"hash":%q,"statusCode":4}]}}`, hash)
						return
					}
					fmt.Fprint(w, `{"status":"success","data":{"magnets":[]}}`)
				case "/v4/magnet/upload":
					_ = r.ParseForm()
					if strings.Contains(r.Form.Get("magnets[]"), "tr=") {
						t.Error("private announce leaked during archive preparation")
					}
					uploaded.Store(true)
					fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":17,"hash":%q,"ready":true}]}}`, hash)
				case "/v4/magnet/files":
					fmt.Fprint(w, `{"status":"success","data":{"magnets":[{"id":17,"files":[{"n":"ExampleStudio","e":[{"n":"setup.exe","s":120,"l":"https://files.example/setup"},{"n":"data.bin","s":180,"l":"https://files.example/data"},{"n":"empty.cfg","s":0,"l":""}]}]}]}}`)
				case "/v4/link/unlock":
					unlocks.Add(1)
					_ = r.ParseForm()
					fmt.Fprintf(w, `{"status":"success","data":{"link":"https://cdn.example/unlocked/%s"}}`, strings.TrimPrefix(r.Form.Get("link"), "https://files.example/"))
				case "/torrents/createtorrent":
					if r.ParseMultipartForm(4096) != nil || r.FormValue("add_only_if_cached") != "true" || strings.Contains(r.FormValue("magnet"), "tr=") {
						t.Error("cached-only policy bypassed")
					}
					fmt.Fprintf(w, `{"success":true,"data":{"torrent_id":17,"hash":%q}}`, hash)
				case "/torrents/mylist":
					fmt.Fprintf(w, `{"success":true,"data":{"hash":%q,"download_finished":true,"download_present":true,"files":[{"id":1,"name":"ExampleStudio/setup.exe","size":120},{"id":2,"name":"ExampleStudio/data.bin","size":180}]}}`, hash)
				case "/torrents/requestdl":
					if r.URL.Query().Get("zip_link") == "true" {
						zipRequests.Add(1)
						fmt.Fprint(w, `{"success":true,"data":"https://cdn.example/Example.Studio.zip"}`)
						return
					}
					if r.URL.Query().Get("file_id") == "1" {
						fmt.Fprint(w, `{"success":true,"data":"https://cdn.example/setup.exe"}`)
						return
					}
					t.Errorf("unexpected requestdl query: %s", r.URL.RawQuery)
					w.WriteHeader(400)
				default:
					t.Errorf("unexpected provider path: %s", r.URL.Path)
					w.WriteHeader(500)
				}
			})

			generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
			if err := s.DB.Availability.SaveSharedAvailability(ctx, service, model.AIOAvailability{
				Hash:       hash,
				Cached:     true,
				CheckedAt:  time.Now(),
				Generation: generation,
				Files: []model.AIOFile{
					{Path: "ExampleStudio/setup.exe", Size: 120},
					{Path: "ExampleStudio/data.bin", Size: 180},
				},
			}); err != nil {
				t.Fatal(err)
			}

			rows, err := s.Catalog.CatalogReleases(ctx, work, model.CatalogSelection{}, model.ListOptions{})
			if err != nil || len(rows.Items) != 1 || rows.Items[0].Services[0].FileCount != 2 {
				t.Fatalf("unexpected releases: %+v %v", rows, err)
			}
			row := rows.Items[0]

			// Conflicting file + all_files must be rejected.
			if _, err := s.Catalog.CatalogDownload(ctx, work, model.CatalogDownloadInput{
				OccurrenceID:     row.OccurrenceID,
				Fingerprint:      row.Fingerprint,
				Service:          service,
				CatalogSelection: model.CatalogSelection{File: "ExampleStudio/setup.exe", AllFiles: true},
			}); !errors.Is(err, model.ErrInvalid) {
				t.Fatalf("expected ErrInvalid for file+all_files, got %v", err)
			}

			// Direct one-click all_files download.
			result, err := s.Catalog.CatalogDownload(ctx, work, model.CatalogDownloadInput{
				OccurrenceID:     row.OccurrenceID,
				Fingerprint:      row.Fingerprint,
				Service:          service,
				CatalogSelection: model.CatalogSelection{AllFiles: true},
			})
			if err != nil || result.Status != "ready" || !result.Archive || result.Filename != "Example.Studio.2026.x64.zip" || result.Size != 300 || result.ReleaseKey != hash+":archive" {
				t.Fatalf("unexpected archive result: %+v err=%v", result, err)
			}
			if service == "alldebrid" {
				if result.URL != "" || len(result.ArchiveEntries) != 3 || result.FileCount != 3 || unlocks.Load() != 0 {
					t.Fatalf("alldebrid should defer unlocking until stream time: %+v unlocks=%d", result, unlocks.Load())
				}
				if !result.ArchiveEntries[0].NeedsUnlock || !result.ArchiveEntries[1].NeedsUnlock || result.ArchiveEntries[2].NeedsUnlock {
					t.Fatalf("unexpected alldebrid entry unlock flags: %+v", result.ArchiveEntries)
				}
				key, err := s.Player.AdminServiceKey(ctx, "alldebrid", result.Account)
				if err != nil || key != "synthetic-software-key" {
					t.Fatalf("AdminServiceKey failed: %v", err)
				}
				unlocked, err := s.Player.UnlockArchiveEntry(ctx, "alldebrid", key, result.ArchiveEntries[0].Link)
				if err != nil || unlocked != "https://cdn.example/unlocked/setup" || unlocks.Load() != 1 {
					t.Fatalf("UnlockArchiveEntry failed: %q %v", unlocked, err)
				}
			} else {
				if result.URL != "https://cdn.example/Example.Studio.zip" || len(result.ArchiveEntries) != 0 || result.FileCount != 2 || zipRequests.Load() != 1 {
					t.Fatalf("torbox should return native zip link: %+v zips=%d", result, zipRequests.Load())
				}
			}

			// Switching from saved all_files back to file choice (all_files=false) returns pending files
			// on both AllDebrid and TorBox without recreating the prepared torrent.
			reset := false
			choice, err := s.Catalog.CheckOperationDownloadSelection(ctx, result.OperationID, "", &reset)
			wantChoice := 2
			if service == "alldebrid" {
				wantChoice = 3
			}
			if !errors.Is(err, debrid.ErrPending) || len(choice.Files) != wantChoice {
				t.Fatalf("expected %d file choices on reset, got %+v err=%v", wantChoice, choice, err)
			}
			single, err := s.Catalog.CheckOperationDownloadSelection(ctx, result.OperationID, "ExampleStudio/setup.exe", nil)
			if err != nil || single.Archive || single.URL == "" {
				t.Fatalf("expected single file after reset, got %+v err=%v", single, err)
			}
			// Switching back to all_files=true on the same operation works cleanly.
			allTrue := true
			again, err := s.Catalog.CheckOperationDownloadSelection(ctx, result.OperationID, "", &allTrue)
			if err != nil || !again.Archive {
				t.Fatalf("expected archive again, got %+v err=%v", again, err)
			}
			// Reopening with no override preserves all_files=true.
			reopened, err := s.Catalog.CheckOperationDownloadSelection(ctx, result.OperationID, "", nil)
			if err != nil || !reopened.Archive {
				t.Fatalf("expected saved all_files preserved, got %+v err=%v", reopened, err)
			}
		})
	}
}

func TestArchiveDownloadRejectsOversizedCachedReleaseWithoutProviderCalls(t *testing.T) {
	ctx, s, conn := testService(t)
	hash := strings.Repeat("d", 40)
	work := seedTestSoftware(t, ctx, s, conn, "fixture", hash)
	if err := s.Vault.Put(ctx, "ad_key", "synthetic-ad-key"); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.AllDebridSecret = "ad_key"
	c.Trackers["fixture"] = model.AIOTracker{Private: false}
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(500)
	})
	files := make([]model.AIOFile, model.MaxCatalogArchiveFiles+1)
	for i := range files {
		files[i] = model.AIOFile{Path: fmt.Sprintf("pack/file-%04d.bin", i), Size: 10}
	}
	generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
	if err := s.DB.Availability.SaveSharedAvailability(ctx, "alldebrid", model.AIOAvailability{
		Hash: hash, Cached: true, CheckedAt: time.Now(), Generation: generation, Files: files,
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Catalog.CatalogReleases(ctx, work, model.CatalogSelection{}, model.ListOptions{})
	if err != nil || len(rows.Items) != 1 {
		t.Fatalf("releases: %+v %v", rows, err)
	}
	_, err = s.Catalog.CatalogDownload(ctx, work, model.CatalogDownloadInput{
		OccurrenceID:     rows.Items[0].OccurrenceID,
		Fingerprint:      rows.Items[0].Fingerprint,
		Service:          "alldebrid",
		CatalogSelection: model.CatalogSelection{AllFiles: true},
	})
	if !errors.Is(err, debrid.ErrArchiveTooManyFiles) || calls.Load() != 0 {
		t.Fatalf("expected ErrArchiveTooManyFiles with 0 provider calls, got err=%v calls=%d", err, calls.Load())
	}
}

func TestArchiveDownloadSingleFileFallsBackToDirectFile(t *testing.T) {
	ctx, s, conn := testService(t)
	hash := strings.Repeat("e", 40)
	work := seedTestSoftware(t, ctx, s, conn, "fixture", hash)
	if err := s.Vault.Put(ctx, "ad_key", "synthetic-ad-key"); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.AllDebridSecret = "ad_key"
	c.Trackers["fixture"] = model.AIOTracker{Private: false}
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v4.1/magnet/status":
			fmt.Fprint(w, `{"status":"success","data":{"magnets":[]}}`)
		case "/v4/magnet/upload":
			fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":9,"hash":%q,"ready":true}]}}`, hash)
		case "/v4/magnet/files":
			fmt.Fprint(w, `{"status":"success","data":{"magnets":[{"id":9,"files":[{"n":"installer.dmg","s":512,"l":"https://files.example/dmg"}]}]}}`)
		case "/v4/magnet/delete":
			fmt.Fprint(w, `{"status":"success","data":{"message":"Deleted"}}`)
		case "/v4/link/unlock":
			fmt.Fprint(w, `{"status":"success","data":{"link":"https://cdn.example/installer.dmg"}}`)
		default:
			w.WriteHeader(500)
		}
	})
	rows, err := s.Catalog.CatalogReleases(ctx, work, model.CatalogSelection{}, model.ListOptions{})
	if err != nil || len(rows.Items) != 1 {
		t.Fatalf("releases: %+v %v", rows, err)
	}
	res, err := s.Catalog.CatalogDownload(ctx, work, model.CatalogDownloadInput{
		OccurrenceID:     rows.Items[0].OccurrenceID,
		Fingerprint:      rows.Items[0].Fingerprint,
		Service:          "alldebrid",
		CatalogSelection: model.CatalogSelection{AllFiles: true},
	})
	if err != nil || res.Archive || res.URL != "https://cdn.example/installer.dmg" || len(res.ArchiveEntries) != 0 {
		t.Fatalf("single-file all_files should fall back to raw file: %+v err=%v", res, err)
	}
}

func TestArchiveDownloadAcrossExtendedProviders(t *testing.T) {
	hash := strings.Repeat("f", 40)
	for _, service := range []string{"realdebrid", "premiumize", "debridlink", "deepbrid"} {
		t.Run(service, func(t *testing.T) {
			ctx, s, conn := testService(t)
			work := seedTestSoftware(t, ctx, s, conn, "fixture", hash)
			if err := s.Vault.Put(ctx, "ext_key", "synthetic-ext-key"); err != nil {
				t.Fatal(err)
			}
			c, _ := s.DB.AIOConfig(ctx)
			setTestDebridSecret(&c, service, "ext_key")
			c.Trackers["fixture"] = model.AIOTracker{Private: false}
			if err := s.SaveConfig(ctx, c); err != nil {
				t.Fatal(err)
			}
			var rdUnlocks atomic.Int32
			mockProviders := providerTest(t, func(w http.ResponseWriter, r *http.Request) {
				switch service {
				case "realdebrid":
					switch r.URL.Path {
					case "/torrents":
						fmt.Fprintf(w, `[{"id":"rd1","hash":%q,"status":"downloaded"}]`, hash)
					case "/torrents/info/rd1":
						fmt.Fprintf(w, `{"id":"rd1","hash":%q,"status":"downloaded","files":[{"id":1,"path":"/App/a.exe","bytes":100,"selected":1},{"id":2,"path":"/App/b.dll","bytes":200,"selected":1}],"links":["https://rd.example/l1","https://rd.example/l2"]}`, hash)
					case "/unrestrict/link":
						rdUnlocks.Add(1)
						fmt.Fprint(w, `{"download":"https://cdn.example/rd-file"}`)
					default:
						t.Errorf("unexpected rd path: %s", r.URL.Path)
						w.WriteHeader(500)
					}
				case "premiumize":
					switch r.URL.Path {
					case "/cache/check":
						fmt.Fprint(w, `{"status":"success","response":[true]}`)
					case "/transfer/directdl":
						fmt.Fprint(w, `{"status":"success","content":[{"path":"App/a.exe","size":100,"link":"https://cdn.example/a.exe"},{"path":"App/b.dll","size":200,"link":"https://cdn.example/b.dll"}]}`)
					default:
						t.Errorf("unexpected pm path: %s", r.URL.Path)
						w.WriteHeader(500)
					}
				case "debridlink":
					switch r.URL.Path {
					case "/seedbox/list":
						fmt.Fprint(w, `{"success":true,"value":[{"id":"dl1"}]}`)
					case "/seedbox/add":
						fmt.Fprintf(w, `{"success":true,"value":{"id":"dl1","hashString":%q,"isZip":false,"downloadPercent":100,"files":[{"name":"App/a.exe","size":100,"downloadUrl":"https://cdn.example/a.exe","downloadPercent":100},{"name":"App/b.dll","size":200,"downloadUrl":"https://cdn.example/b.dll","downloadPercent":100}]}}`, hash)
					default:
						t.Errorf("unexpected dl path: %s", r.URL.Path)
						w.WriteHeader(500)
					}
				case "deepbrid":
					switch r.URL.Path {
					case "/torrents/add":
						fmt.Fprint(w, `{"id":42}`)
					case "/torrents/info":
						fmt.Fprint(w, `{"id":42,"filename":"App","status":"downloaded","links":["https://db.example/1","https://db.example/2"]}`)
					case "/generate/link":
						_ = r.ParseForm()
						if r.Form.Get("link") == "https://db.example/1" {
							fmt.Fprint(w, `{"filename":"a.exe","size":"100 B","link":"https://cdn.example/a.exe"}`)
						} else {
							fmt.Fprint(w, `{"filename":"b.dll","size":"200 B","link":"https://cdn.example/b.dll"}`)
						}
					default:
						t.Errorf("unexpected db path: %s", r.URL.Path)
						w.WriteHeader(500)
					}
				}
			})
			mockProviders.RDBase, mockProviders.PMBase, mockProviders.DLBase, mockProviders.DBBase = mockProviders.ADBase, mockProviders.ADBase, mockProviders.ADBase, mockProviders.ADBase
			s.Providers = mockProviders
			rows, err := s.Catalog.CatalogReleases(ctx, work, model.CatalogSelection{}, model.ListOptions{})
			if err != nil || len(rows.Items) != 1 {
				t.Fatalf("releases: %+v %v", rows, err)
			}
			allowUncached := service == "deepbrid"
			res, err := s.Catalog.CatalogDownload(ctx, work, model.CatalogDownloadInput{
				OccurrenceID:     rows.Items[0].OccurrenceID,
				Fingerprint:      rows.Items[0].Fingerprint,
				Service:          service,
				AllowUncached:    allowUncached,
				CatalogSelection: model.CatalogSelection{AllFiles: true},
			})
			if err != nil || !res.Archive || res.FileCount != 2 || len(res.ArchiveEntries) != 2 || res.Size != 300 {
				t.Fatalf("%s archive failed: %+v err=%v", service, res, err)
			}
			wantUnlock := service == "realdebrid"
			if res.ArchiveEntries[0].NeedsUnlock != wantUnlock {
				t.Fatalf("%s NeedsUnlock=%t want %t", service, res.ArchiveEntries[0].NeedsUnlock, wantUnlock)
			}
			if service == "realdebrid" {
				if rdUnlocks.Load() != 0 {
					t.Fatal("realdebrid unlocked files upfront instead of lazily")
				}
				u, err := s.Player.UnlockArchiveEntry(ctx, "realdebrid", "synthetic-ext-key", res.ArchiveEntries[0].Link)
				if err != nil || u != "https://cdn.example/rd-file" || rdUnlocks.Load() != 1 {
					t.Fatalf("realdebrid lazy unlock failed: %q %v", u, err)
				}
			}
		})
	}
}
