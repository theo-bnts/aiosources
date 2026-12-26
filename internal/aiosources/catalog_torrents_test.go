package aiosources

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

func TestDirectCatalogResultsShareFormatterWithoutPrivatePayloads(t *testing.T) {
	ctx, s, conn := testService(t)
	if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('source','one','{"title":"Example.Tales.EPUB","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":100,"private_note":"synthetic-private-payload","announce":"https://secret.example/passkey"}')`); err != nil {
		t.Fatal(err)
	}
	page, err := s.Catalog.CatalogTorrents(ctx, model.ListOptions{Query: "Example Tales"}, model.CatalogReleaseFilters{}, nil)
	if err != nil || page.Total != 1 || len(page.Items) != 1 || len(page.Items[0].Presentation.Details) == 0 {
		t.Fatalf("direct presentation: %+v %v", page, err)
	}
	encoded, _ := json.Marshal(page)
	for _, private := range []string{"synthetic-private-payload", "secret.example", "aaaaaaaaaaaa", "source_id"} {
		if strings.Contains(string(encoded), private) {
			t.Fatal("private field leaked through direct results")
		}
	}
}

func TestDirectCatalogResultsShowTheTypeTheyAreFilteredBy(t *testing.T) {
	ctx, s, conn := testService(t)
	if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('source','guide','{"title":"Example.Quest.PS4.Strategy.Guide.EPUB"}'),('source','game','{"title":"Example.Quest.PS4-GROUP"}')`); err != nil {
		t.Fatal(err)
	}
	if err := s.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}
	for selection, want := range map[string]string{"ebook": "📖 Ebook • EPUB", "game": "🎮 PlayStation 4"} {
		page, err := s.Catalog.CatalogTorrents(ctx, model.ListOptions{Query: "Example Quest"}, model.CatalogReleaseFilters{Type: selection}, nil)
		if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].Presentation.Details[0] != want {
			t.Fatalf("%s results: %+v %v", selection, page, err)
		}
	}
}

func TestDirectTorrentFilesRequireExplicitChoiceAndDoNotChangeVideoSelection(t *testing.T) {
	files := []model.AIOFile{{Path: "Example.epub", Size: 10}, {Path: "Example.pdf", Size: 20}, {Path: "Example.mkv", Size: 30}}
	r := release.Resource{Type: "torrent"}
	if _, ok := release.SelectFile(files, r); ok {
		t.Fatal("direct search silently chose one of several files")
	}
	choice, ok := debrid.FileSelectionError(files, r).(*debrid.FileChoice)
	if !ok || len(choice.Files) != 3 {
		t.Fatal("file choices missing")
	}
	r.File = "Example.pdf"
	if file, ok := release.SelectFile(files, r); !ok || file.Path != r.File {
		t.Fatal("explicit file lost")
	}
	if file, ok := release.SelectFile(files, release.Resource{Type: "movie"}); !ok || file.Path != "Example.mkv" {
		t.Fatal("movie selection changed")
	}
}

func TestDirectPublicFilePredicateMatchesDownloadSelection(t *testing.T) {
	ctx, _, conn := testService(t)
	for _, files := range [][]model.AIOFile{
		nil, {}, {{Path: "sample.mkv", Size: 10}}, {{Path: "docs/readme-first.txt"}},
		{{Path: "docs\\readme.txt"}}, {{Path: "info.nfo"}}, {{Path: "Example.pdf", Size: -1}},
		{{Path: "Example.epub", Size: 10}}, {{Path: "docs/readme.txt"}, {Path: "Example.mkv", Size: 20}},
		{{Path: strings.Repeat("x", 4097), Size: 1}},
	} {
		encoded, _ := json.Marshal(files)
		var allowed bool
		if err := conn.QueryRow(ctx, `SELECT aiosources.catalog_has_download_file($1::jsonb)`, encoded).Scan(&allowed); err != nil {
			t.Fatal(err)
		}
		if allowed != (len(release.DownloadFiles(files, release.Resource{Type: "torrent"})) > 0) {
			t.Fatalf("SQL visibility differs from download eligibility: %+v", files)
		}
	}
}

func TestDirectPublicResultsUseOnlySharedCacheOrVisitorAnnouncements(t *testing.T) {
	ctx, s, conn := testService(t)
	access, _ := s.DB.PublicAccess(ctx)
	access.Enabled = true
	access.SearchEnabled = true
	if err := s.DB.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	access, _ = s.DB.PublicAccess(ctx)
	if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('private','one','{"title":"Example.Digital.EPUB","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}'),('private','two','{"title":"Example.Digital.PDF","info_hash":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}')`); err != nil {
		t.Fatal(err)
	}
	config, _ := s.DB.AIOConfig(ctx)
	config.Trackers["private"] = model.AIOTracker{Private: true}
	if err := s.SaveConfig(ctx, config); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO aiosources.aio_shared_availability(service,hash,cached,checked_at,files) VALUES
 ('torbox',$1,true,now(),'[{"path":"Example.epub","size":10}]'),('torbox',$2,true,now(),'[{"path":"sample.pdf","size":10}]')`, strings.Repeat("a", 40), strings.Repeat("b", 40)); err != nil {
		t.Fatal(err)
	}
	visitor := &PublicInstallation{Services: map[string]string{"torbox": "synthetic-visitor-key"}, Generation: access.Generation, Audience: "https://addon.example"}
	// Existing shared availability must not be retried with an admin credential.
	page, err := s.Catalog.CatalogTorrents(ctx, model.ListOptions{Query: "Example"}, model.CatalogReleaseFilters{}, visitor)
	if err != nil || page.Total != 1 || len(page.Items) != 1 || len(page.Items[0].Services) != 1 || page.Items[0].Services[0].State != "cached" || page.Items[0].Provider != "private" || page.Items[0].DownloadToken == "" {
		t.Fatalf("public direct safety: %+v %v", page, err)
	}
	if _, err := conn.Exec(ctx, `UPDATE aiosources.aio_shared_availability SET checked_at=$1`, time.Now().Add(-365*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	page, err = s.Catalog.CatalogTorrents(ctx, model.ListOptions{Query: "Example"}, model.CatalogReleaseFilters{}, visitor)
	if err != nil || page.Total != 0 {
		t.Fatal("private stale/unknown content was exposed", err)
	}
}
