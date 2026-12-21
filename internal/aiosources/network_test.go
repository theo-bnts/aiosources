package aiosources

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestNetworkOverridesCoverMetadataAndIndependentDebridServices(t *testing.T) {
	ctx, service, _ := testService(t)
	var requests atomic.Int64
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"success","success":true,"data":{"id":1,"user":{"isPremium":true}}}`)
	}))
	defer origin.Close()
	service.Providers.ADBase, service.Providers.TBBase = origin.URL, origin.URL
	settings, err := service.DB.Connections.NetworkSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.Proxies = []model.NetworkProxy{{ID: "blocked", Name: "Disabled", URL: "socks5://127.0.0.1:1", Enabled: false}}
	settings.Overrides = map[string]string{"debrid:alldebrid": "blocked", "metadata:tmdb": "blocked"}
	if err := service.DB.Connections.UpdateNetworkSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	if err := service.Providers.ValidateKey(ctx, "alldebrid", "synthetic-key"); err == nil || requests.Load() != 0 {
		t.Fatal("AllDebrid did not use its selected connection")
	}
	if _, err := service.Videos.MetadataHTTP.Get(origin.URL); err == nil || requests.Load() != 0 {
		t.Fatal("Metadata or export requests ignored their assigned connection")
	}
	if err := service.Providers.ValidateKey(ctx, "torbox", "synthetic-key"); err != nil || requests.Load() != 1 {
		t.Fatal("An AllDebrid override changed the TorBox connection")
	}
	settings, err = service.DB.Connections.NetworkSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.Overrides["debrid:alldebrid"] = model.NetworkDirect
	if err := service.DB.Connections.UpdateNetworkSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	if err := service.Providers.ValidateKey(ctx, "alldebrid", "synthetic-key"); err != nil || requests.Load() != 2 {
		t.Fatal("A saved routing change did not take effect without restarting")
	}
}
