package aiosources

import (
	"context"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
)

// archiveTransport redirects the public addresses to one storage server, like
// archive.org does. Items move between servers.
type archiveTransport struct {
	fixture *url.URL
	server  atomic.Value
	latest  atomic.Value
}

func (a *archiveTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	redirect := func(target string) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {target}}, Body: http.NoBody, Request: r}, nil
	}
	date, server := a.latest.Load().(string), a.server.Load().(string)
	switch host := r.URL.Hostname(); {
	case host == "openlibrary.org":
		return redirect("https://" + server + ".us.archive.org/1/items/ol_dump_" + date + "/" + strings.Replace(path.Base(r.URL.Path), "latest", date, 1))
	case host == "archive.org" && strings.Contains(r.URL.Path, date):
		return redirect("https://" + server + ".us.archive.org/2/items/" + strings.TrimPrefix(r.URL.Path, "/download/"))
	case host != server+".us.archive.org" || !strings.Contains(r.URL.Path, date):
		return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
	}
	local := r.Clone(r.Context())
	local.URL.Scheme, local.URL.Host, local.URL.Path = a.fixture.Scheme, a.fixture.Host, "/"+path.Base(r.URL.Path)
	response, err := http.DefaultTransport.RoundTrip(local)
	if err == nil {
		response.Request = r
	}
	return response, err
}

func TestInterruptedBookImportSurvivesAChangeOfTheExport(t *testing.T) {
	for _, filtered := range []bool{true, false} {
		for name, tc := range map[string]struct {
			change  func(context.Context, *testing.T, *pgx.Conn, *bookAPIFixture, *archiveTransport)
			restart bool
		}{
			"moved to another server": {func(_ context.Context, _ *testing.T, _ *pgx.Conn, _ *bookAPIFixture, a *archiveTransport) {
				a.server.Store("ia2")
			}, false},
			"moved after an address saved by an earlier version": {func(ctx context.Context, t *testing.T, conn *pgx.Conn, _ *bookAPIFixture, a *archiveTransport) {
				if _, err := conn.Exec(ctx, `UPDATE aiosources.ol_import_state SET snapshot=replace(snapshot,'https://archive.org/download/','https://ia1.us.archive.org/1/items/'),
 phase_snapshot=replace(phase_snapshot,'https://archive.org/download/','https://ia1.us.archive.org/1/items/')`); err != nil {
					t.Fatal(err)
				}
				a.server.Store("ia2")
			}, false},
			"removed for a later one": {func(_ context.Context, _ *testing.T, _ *pgx.Conn, f *bookAPIFixture, a *archiveTransport) {
				f.mu.Lock()
				f.day = f.day.AddDate(0, 0, 10)
				a.latest.Store(f.day.Format("2006-01-02"))
				f.mu.Unlock()
			}, true},
			"published again": {func(_ context.Context, _ *testing.T, _ *pgx.Conn, f *bookAPIFixture, _ *archiveTransport) {
				f.mu.Lock()
				f.dumpRevision = "-2"
				f.mu.Unlock()
			}, true},
		} {
			kind := "complete export"
			if filtered {
				kind = "selected export"
			}
			t.Run(kind+" "+name, func(t *testing.T) {
				ctx, s, conn := testService(t)
				f := selectedBookFixture(t, s)
				f.day = f.day.AddDate(0, 0, -30)
				archive := &archiveTransport{}
				archive.server.Store("ia1")
				archive.latest.Store(f.day.Format("2006-01-02"))
				archive.fixture, _ = url.Parse(s.Books.BookAPIURL)
				s.Books.BookExportURL = ""
				s.Books.BookHTTP = &http.Client{Transport: archive, CheckRedirect: trustedBookExport}
				c, err := s.DB.AIOConfig(ctx)
				if err != nil {
					t.Fatal(err)
				}
				c.OpenLibraryRelevantOnly = filtered
				if err = s.SaveConfig(ctx, c); err != nil {
					t.Fatal(err)
				}
				broken := "dump"
				if filtered {
					broken = "works"
				}
				f.mu.Lock()
				f.brokenDumpPart = broken
				f.mu.Unlock()
				history, err := s.beginOperation(ctx, "metadata", "openlibrary", "manual", "", "openlibrary")
				if err != nil {
					t.Fatal(err)
				}
				if err = s.Books.syncBookExport(ctx, history); err == nil {
					t.Fatal("truncated export was accepted")
				}
				f.mu.Lock()
				f.brokenDumpPart = ""
				f.mu.Unlock()
				tc.change(ctx, t, conn, f, archive)
				if err = s.Books.syncBookExport(ctx, history); err != nil {
					t.Fatal(err)
				}
				state, err := s.DB.Metadata.Books.OpenLibraryStatus(ctx)
				if err != nil || !state.Complete || state.Works == 0 || !strings.HasPrefix(state.Snapshot, "https://archive.org/download/") {
					t.Fatal(state, err)
				}
				f.mu.Lock()
				defer f.mu.Unlock()
				editions := 0
				for address, calls := range f.requests {
					if strings.Contains(address, "_editions_") {
						editions += calls
					}
				}
				if filtered && editions != map[bool]int{false: 1, true: 2}[tc.restart] {
					t.Fatal("unexpected edition downloads", editions)
				}
			})
		}
	}
}

func TestMissingBookExportIsNotRestartedForever(t *testing.T) {
	ctx, s, _ := testService(t)
	selectedBookFixture(t, s)
	calls := 0
	s.Books.BookHTTP = &http.Client{Transport: metadataRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
	})}
	if _, err := s.DB.Metadata.Books.BeginOpenLibrary(ctx, "https://archive.org/download/ol_dump_2026-01-01/ol_dump_2026-01-01.txt.gz", "fixture"); err != nil {
		t.Fatal(err)
	}
	history, err := s.beginOperation(ctx, "metadata", "openlibrary", "manual", "", "openlibrary")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Books.syncBookExport(ctx, history); err == nil || calls != 2 {
		t.Fatal(err, calls)
	}
}
