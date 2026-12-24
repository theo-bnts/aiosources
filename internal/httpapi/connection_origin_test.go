package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestPrivateConnectionsSupportConfiguredInternalHTTP(t *testing.T) {
	for _, origin := range []string{"http://192.0.2.10:7000", "http://aiosources:7000"} {
		t.Run(origin, func(t *testing.T) {
			f := sharingAPI(t, origin)
			response := f.request("POST", "/api/torznab/endpoints", `{"name":"Internal client","scope":"all","enabled":true}`, true, "")
			var grant model.ShareCredential
			if response.Code != 201 || json.Unmarshal(response.Body.Bytes(), &grant) != nil || grant.Share.URL != origin+"/torznab/"+grant.Share.ID+"/api" {
				t.Fatal("private Torznab did not preserve the configured origin", response.Code, response.Body.String())
			}
			path := "/torznab/" + grant.Share.ID + "/api?t=caps"
			if response = f.request("GET", path, "", true, ""); response.Code != 401 {
				t.Fatal("admin session replaced the Torznab key", response.Code)
			}
			response = f.request("GET", path+"&apikey="+grant.Password, "", false, "")
			if response.Code != 200 || !strings.Contains(response.Body.String(), origin) || strings.Contains(response.Body.String(), grant.Password) {
				t.Fatal("internal capabilities were unavailable or exposed credentials", response.Code)
			}
			response = f.request("GET", "/api/torznab/endpoints", "", true, "")
			if response.Code != 200 || !strings.Contains(response.Body.String(), `"public_url":"`+origin+`"`) {
				t.Fatal("management returned a different origin", response.Code)
			}
			stremio := createStremioAccess(t, f, model.ShareInput{Name: "Internal Stremio", Scope: "all", Enabled: true, StreamPreferences: &model.StreamPreferences{Mode: "all"}})
			if !strings.HasPrefix(stremio.Share.URL, origin+"/") {
				t.Fatal("private Stremio did not preserve internal HTTP")
			}
			response = f.request("POST", "/api/shares", `{"name":"Catalog","scope":"all","enabled":true,"fields":["title"]}`, true, "")
			if response.Code != 422 {
				t.Fatal("internal connection support weakened catalog sharing HTTPS", response.Code)
			}
		})
	}
}

func TestConnectionOriginRejectsAmbiguousConfiguredURLs(t *testing.T) {
	for _, origin := range []string{"", "/relative", "ftp://host.example", "http://user@host.example", "https://host.example/prefix", "https://host.example?key=value", "https://host.example#fragment", "https://:443", "https://host.example?", "https://host.example/#"} {
		s := server{options: Options{PublicURL: origin}}
		if s.connectionOrigin() != "" || s.sharingPublicURL() != "" || sharePreviewOrigin(origin) != "" {
			t.Fatalf("ambiguous configured origin accepted: %q", origin)
		}
	}
}

func TestConfiguredOriginMatchesTheOriginSentByBrowsers(t *testing.T) {
	for configured, want := range map[string]string{
		"https://Admin.Example":      "https://admin.example",
		"HTTPS://admin.example:443/": "https://admin.example",
		"http://admin.example:80":    "http://admin.example",
		"http://admin.example:443":   "http://admin.example:443",
		"https://admin.example:4430": "https://admin.example:4430",
		"https://[2001:DB8::1]:443":  "https://[2001:db8::1]",
	} {
		if got := configuredOrigin(configured); got != want {
			t.Errorf("%s became %s, want %s", configured, got, want)
		}
	}
}

func TestConfiguredOriginIsConsistentAcrossClientLinks(t *testing.T) {
	const origin = "https://[::1]:8443"
	s := server{options: Options{PublicURL: origin + "/"}}
	if s.connectionOrigin() != origin || s.sharingPublicURL() != origin || sharePreviewOrigin(s.options.PublicURL) != origin {
		t.Fatal("configured origins disagree")
	}
	for format, path := range map[string]string{
		"stremio": "/stremio/s1.example", "torznab": "/torznab/example/api", "catalog": "/api/catalogs/example",
	} {
		share := model.Share{ID: "example", Format: format}
		s.shareURL(&share)
		if share.URL != origin+path {
			t.Errorf("%s generated %q", format, share.URL)
		}
	}
}
