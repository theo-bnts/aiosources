package httpapi

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestShareMetadataUsesConfiguredOriginWithoutReflectingVisitorURLs(t *testing.T) {
	data, err := os.ReadFile("../../web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	frontend := fstest.MapFS{"index.html": &fstest.MapFile{Data: data}, "share-preview.png": &fstest.MapFile{Data: []byte("synthetic-image")}}
	handler := staticFrontend(frontend, "https://catalog.example", "2.2.0-test", nil)
	for _, path := range []string{"/", "/debrid/settings?private-test-key=do-not-reflect", "/public/setup?announce=do-not-reflect"} {
		request := httptest.NewRequest("GET", path, nil)
		request.Host = "untrusted.example"
		request.Header.Set("X-Forwarded-Host", "untrusted.example")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		body := response.Body.String()
		if response.Code != 200 || !strings.Contains(body, `content="https://catalog.example/share-preview.png"`) || !strings.Contains(body, `property="og:title"`) || !strings.Contains(body, `name="twitter:card"`) || !strings.Contains(body, `name="application-version" content="2.2.0-test"`) {
			t.Fatal("social metadata missing")
		}
		for _, private := range []string{"untrusted.example", "do-not-reflect", "__AIOSOURCES_PUBLIC_ORIGIN__", "__AIOSOURCES_VERSION__"} {
			if strings.Contains(body, private) {
				t.Fatal("request data entered share metadata")
			}
		}
		if response.Header().Get("Cache-Control") != "no-cache" {
			t.Fatal("instance HTML cached")
		}
	}
	request := httptest.NewRequest(http.MethodHead, "/", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 200 || response.Body.Len() != 0 {
		t.Fatal("crawler HEAD response invalid")
	}
	for _, bad := range []string{"https://user:password@example.test", "https://example.test/?key=private", "javascript:alert(1)", "https://example.test/#fragment", "https://example.test/path"} {
		if sharePreviewOrigin(bad) != "" {
			t.Fatal("invalid preview origin accepted")
		}
	}
}

func TestApplicationVersionIsEscapedInPublicHTML(t *testing.T) {
	frontend := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte(`<meta name="application-version" content="__AIOSOURCES_VERSION__">`)}}
	for _, tc := range []struct{ version, expected string }{
		{"", "dev"},
		{"2.2.0-test", "2.2.0-test"},
		{`test"><script>unexpected()</script>`, `test&#34;&gt;&lt;script&gt;unexpected()&lt;/script&gt;`},
	} {
		response := httptest.NewRecorder()
		staticFrontend(frontend, "https://catalog.example", tc.version, nil).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
		if response.Code != http.StatusOK || response.Body.String() != `<meta name="application-version" content="`+tc.expected+`">` {
			t.Fatal("application version was not safely embedded")
		}
	}
}

func TestWebAppManifestAndBrandAssetsExist(t *testing.T) {
	htmlData, err := os.ReadFile("../../web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	htmlText := string(htmlData)
	for _, ref := range []string{`/manifest.webmanifest`, `/apple-touch-icon.png`, `/favicon.ico`, `/favicon.svg`} {
		if !strings.Contains(htmlText, ref) {
			t.Fatalf("web/index.html missing reference %q", ref)
		}
	}

	manifestRaw, err := os.ReadFile("../../web/public/manifest.webmanifest")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Name            string `json:"name"`
		ThemeColor      string `json:"theme_color"`
		BackgroundColor string `json:"background_color"`
		Icons           []struct {
			Src string `json:"src"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		t.Fatalf("invalid webmanifest JSON: %v", err)
	}
	if got := detectStaticContentType("manifest.webmanifest", manifestRaw); got != "application/manifest+json" {
		t.Fatalf("manifest content type = %q", got)
	}
	if manifest.Name != "AIOSources" || manifest.ThemeColor != "#181d22" || manifest.BackgroundColor != "#101010" || len(manifest.Icons) == 0 {
		t.Fatalf("unexpected manifest fields: %+v", manifest)
	}
	for _, icon := range manifest.Icons {
		iconPath := filepath.Join("../../web/public", strings.TrimPrefix(icon.Src, "/"))
		if _, err := os.Stat(iconPath); err != nil {
			t.Fatalf("manifest icon %q missing: %v", iconPath, err)
		}
	}

	for _, png := range []struct {
		path string
		w, h uint32
	}{
		{"../../web/public/logo.png", 512, 512},
		{"../../web/public/share-preview.png", 1200, 630},
		{"../../web/public/apple-touch-icon.png", 180, 180},
		{"../../web/public/icon-192.png", 192, 192},
		{"../../web/public/icon-512.png", 512, 512},
	} {
		data, err := os.ReadFile(png.path)
		if err != nil {
			t.Fatalf("read %s: %v", png.path, err)
		}
		if len(data) < 24 || string(data[:8]) != "\x89PNG\r\n\x1a\n" {
			t.Fatalf("%s is not a valid PNG", png.path)
		}
		w := binary.BigEndian.Uint32(data[16:20])
		h := binary.BigEndian.Uint32(data[20:24])
		if w != png.w || h != png.h {
			t.Fatalf("%s dimensions = %dx%d, want %dx%d", png.path, w, h, png.w, png.h)
		}
	}

	ico, err := os.ReadFile("../../web/public/favicon.ico")
	if err != nil {
		t.Fatal(err)
	}
	if len(ico) < 6 || binary.LittleEndian.Uint16(ico[0:2]) != 0 || binary.LittleEndian.Uint16(ico[2:4]) != 1 || binary.LittleEndian.Uint16(ico[4:6]) < 1 {
		t.Fatalf("web/public/favicon.ico does not have a valid ICO header")
	}
}
