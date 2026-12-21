package aiosources

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/theo-bnts/aiosources/internal/debrid"
)

func providerTest(t *testing.T, handler http.HandlerFunc) *debrid.Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	p := debrid.New()
	p.ADBase = server.URL
	p.TBBase = server.URL
	p.Client = server.Client()
	return p
}

func extendedProviderTest(t *testing.T, handler http.HandlerFunc) *debrid.Client {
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
