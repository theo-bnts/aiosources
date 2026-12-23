package httpapi

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/torznab"
)

// torznabKeyTransport authenticates requests the way a source connector does.
type torznabKeyTransport string

func (key torznabKeyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	query := r.URL.Query()
	query.Set("apikey", string(key))
	r.URL.RawQuery = query.Encode()
	return http.DefaultTransport.RoundTrip(r)
}

func torznabKeyClient(key string) *http.Client {
	return &http.Client{Transport: torznabKeyTransport(key)}
}

func TestTorznabAgeFiltersShareTheSameClock(t *testing.T) {
	query, _, err := torznabQuery("t=search&minage=7&maxage=7")
	if err != nil || query.PublishedAfter == "" || query.PublishedAfter != query.PublishedBefore {
		t.Fatalf("equal age bounds should select the same instant: %+v, %v", query, err)
	}
	if _, _, err = torznabQuery("t=search&minage=8&maxage=7"); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("reversed age bounds returned %v", err)
	}
}

func TestTorznabIgnoresOnlyTheUsenetPasswordFilter(t *testing.T) {
	if _, _, err := torznabQuery("t=search&q=Example&password=0&limit=100"); err != nil {
		t.Fatal("NZBHydra2 searches are refused", err)
	}
	if _, _, err := torznabQuery("t=search&q=Example&cachedonly=1"); !errors.Is(err, model.ErrInvalid) {
		t.Fatal("a misspelled filter was ignored", err)
	}
}

func TestTorznabAcceptsDailyEpisodesAndYearSeasons(t *testing.T) {
	for query, want := range map[string]string{
		"t=tvsearch&tvdbid=1234&season=2024&ep=05/12": "2024 2024-05-12",
		"t=tvsearch&q=Example&season=2024&ep=05%2F12": "2024 2024-05-12",
		"t=tvsearch&tvdbid=1234&season=2024":          "2024 ",
		"t=tvsearch&tvdbid=1234&season=2024&ep=7":     "2024  7",
		"t=tvsearch&tvdbid=1234&season=1&ep=2":        "1  2",
		"t=tvsearch&tvdbid=1234&season=2024&ep=13/40": "",
		"t=tvsearch&tvdbid=1234&season=1&ep=05/12":    "",
		"t=tvsearch&tvdbid=1234&season=1200":          "",
		"t=tvsearch&tvdbid=1234&ep=05/12":             "",
		"t=search&q=Example&season=2024&ep=05/12":     "",
		"t=tvsearch&season=2024&ep=05/12":             "",
	} {
		q, _, err := torznabQuery(query)
		got := ""
		if err == nil {
			got = fmt.Sprint(*q.Season, " ", q.AirDate)
			if q.Episode != nil {
				got += fmt.Sprint(" ", *q.Episode)
			}
		} else if !errors.Is(err, model.ErrInvalid) {
			t.Fatal(query, err)
		}
		if got != want {
			t.Errorf("%s: %q, %v", query, got, err)
		}
	}
}

func TestTorznabAuthenticationCapabilitiesAndClientRoundTrip(t *testing.T) {
	f := sharingAPI(t, "https://owner.example.test")
	conn, err := pgx.Connect(f.ctx, f.dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(f.ctx)
	if _, err = conn.Exec(f.ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('fixture','one','{"title":"Example.Film.2024","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":1024,"attributes":{"language":["French"],"unknown":"do-not-export"},"download_url":"https://private.invalid/do-not-export"}')`); err != nil {
		t.Fatal(err)
	}
	body := `{"name":"External client","scope":"all","source_ids":[],"enabled":true}`
	if w := f.request("POST", "/api/torznab/endpoints", body, false, ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w := f.request("POST", "/api/torznab/endpoints", body, true, "")
	var grant model.ShareCredential
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &grant) != nil {
		t.Fatal(w.Code, w.Body.String())
	}
	path := "/torznab/" + grant.Share.ID + "/api"
	for _, query := range []string{"?t=caps", "?t=search&apikey=invalid"} {
		w = f.request("GET", path+query, "", true, "")
		if w.Code != 401 || !strings.Contains(w.Body.String(), `code="100"`) {
			t.Fatal("credentials bypassed", w.Code, w.Body.String())
		}
	}
	w = f.request("GET", path+"?t=caps&apikey="+grant.Password, "", false, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `<tv-search available="yes"`) || strings.Contains(w.Body.String(), grant.Password) {
		t.Fatal("invalid capabilities", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("feed can be cached")
	}
	server := httptest.NewServer(f.handler)
	defer server.Close()
	client, err := torznab.Open(f.ctx, torznab.Config{URL: server.URL + path, HTTPClient: torznabKeyClient(grant.Password)})
	if err != nil {
		t.Fatal("Torznab client rejected endpoint capabilities", err)
	}
	raw, err := client.SearchRaw(f.ctx, torznab.Query{Text: "Example Film", Categories: []int{8000}, Limit: 1})
	if err != nil || len(raw.Items) != 1 || raw.Items[0].Error != nil || raw.Page.Total == nil || *raw.Page.Total != 1 {
		t.Fatal("Torznab client rejected RSS result", raw.Page, err)
	}
	item := raw.Items[0].Item
	if item.InfoHash != strings.Repeat("a", 40) || item.MagnetURL == "" || !strings.HasPrefix(item.GUID, "urn:aiosources:") || strings.Contains(item.Link, "private.invalid") {
		t.Fatal("Torznab client lost safe release metadata")
	}
	if language := item.Attributes["language"]; len(language) != 1 || language[0] != "fr" {
		t.Fatal("normalized native audio language was lost")
	}
	if w = f.request("GET", "/api/shares", "", true, ""); strings.Contains(w.Body.String(), grant.Share.ID) {
		t.Fatal("Torznab key listed as catalog share")
	}
	if w = f.request("GET", "/api/catalogs/"+grant.Share.ID, "", false, grant.Password); w.Code != 401 {
		t.Fatal("protocol credential crossover", w.Code)
	}
	if w = f.request("POST", "/api/shares/"+grant.Share.ID+"/rotate", `{"revision":1}`, true, ""); w.Code != 404 {
		t.Fatal("protocol management crossover", w.Code)
	}
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		if w = f.request(method, path+"?t=search&apikey="+grant.Password, "", false, ""); w.Code != 405 {
			t.Fatal("write accepted", w.Code)
		}
	}
	for _, q := range []string{"t=get", "t=search&offset=-1", "t=search&limit=1&LIMIT=2", "t=search&cat=2000,,5000", "t=search&media=invalid", "t=search&sources=bad%2Fsource", "t=tvsearch&season=1&ep=2", "t=search&o=json", "t=search&apikey=other"} {
		w = f.request("GET", path+"?"+q+"&apikey="+grant.Password, "", false, "")
		if w.Code != 400 {
			t.Fatal("invalid query accepted", q, w.Code)
		}
	}
	if w = f.request("GET", path+"?t=search&cat=2000,5000&media=movie&sources=fixture&apikey="+grant.Password, "", false, ""); w.Code != 200 {
		t.Fatal("Prowlarr shaped request rejected", w.Code, w.Body.String())
	}
	if w = f.request("HEAD", path+"?t=search&apikey="+grant.Password, "", false, ""); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatal("HEAD body", w.Code, w.Body.String())
	}
}

func TestTorznabSavedCacheFiltersSurviveManagementAndCannotBeOverridden(t *testing.T) {
	f := sharingAPI(t, "https://owner.example.test")
	conn, err := pgx.Connect(f.ctx, f.dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(f.ctx)
	if _, err = conn.Exec(f.ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
 ('example','cached','{"title":"Example cached release","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}'),
 ('example','uncached','{"title":"Example uncached release","info_hash":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}');
 INSERT INTO aiosources.aio_shared_availability(service,hash,cached,checked_at,files) VALUES('torbox','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',true,now(),'[]')`); err != nil {
		t.Fatal(err)
	}
	w := f.request("POST", "/api/torznab/endpoints", `{"name":"Cache filtered","scope":"all","enabled":true,"torznab_preferences":{"services":["torbox"],"cached_only":true}}`, true, "")
	var grant model.ShareCredential
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &grant) != nil || grant.Share.TorznabPreferences == nil || !grant.Share.TorznabPreferences.CachedOnly {
		t.Fatal("cache policy did not round-trip through the API", w.Code)
	}
	for _, query := range []string{"", "&cached_only=false", "&services=torbox", "&services=alldebrid,torbox"} {
		w = f.request("GET", "/torznab/"+grant.Share.ID+"/api?t=search&apikey="+grant.Password+query, "", false, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), `total="1"`) || strings.Contains(w.Body.String(), "Example uncached release") {
			t.Fatal("query relaxed saved cache-only access", w.Code)
		}
	}
	w = f.request("GET", "/torznab/"+grant.Share.ID+"/api?t=search&apikey="+grant.Password+"&services=alldebrid", "", false, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `total="0"`) {
		t.Fatal("query expanded an excluded cache service", w.Code)
	}
	for _, body := range []string{
		`{"name":"Bad","scope":"all","torznab_preferences":{"services":["direct"]}}`,
		`{"name":"Bad","scope":"all","torznab_preferences":{"services":["torbox","torbox"]}}`,
	} {
		if w = f.request("POST", "/api/torznab/endpoints", body, true, ""); w.Code != 422 {
			t.Fatal("invalid cache filter accepted", w.Code)
		}
	}
}

func TestTorznabXMLProjectionEscapesTextAndOmitsNativeURLs(t *testing.T) {
	v := torznabResults(model.List[model.TorznabRecord]{Total: 1, Items: []model.TorznabRecord{{AIORecord: model.AIORecord{Provider: "alpha", Title: `Example & <Film> "Test"`, Hash: strings.Repeat("a", 40), IMDb: "tt1234567", Size: 100}, OccurrenceID: "stable", Category: 2000}}}, map[string]string{"alpha": "Alpha & source"}, "https://owner.example.test")
	data, err := xml.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Items []struct {
			Title string `xml:"title"`
			Attrs []struct {
				XMLName xml.Name
				Name    string `xml:"name,attr"`
				Value   string `xml:"value,attr"`
			} `xml:",any"`
		} `xml:"channel>item"`
	}
	if xml.Unmarshal(data, &decoded) != nil || len(decoded.Items) != 1 || decoded.Items[0].Title != `Example & <Film> "Test"` {
		t.Fatal("XML escaping failed", string(data))
	}
	for _, needle := range []string{"announce", "apikey", "seeders", "peers", "source_id", "download_url"} {
		if strings.Contains(string(data), needle) {
			t.Fatal("private or obsolete data exported", needle)
		}
	}
	if !strings.Contains(string(data), "urn:btih:") || !strings.Contains(string(data), "isPermaLink=\"false\"") {
		t.Fatal("missing stable GUID or magnet")
	}
}

func TestTorznabOriginDisabledExpiryAndRollingLimits(t *testing.T) {
	f := sharingAPI(t, "https://owner.example.test")
	create := func(body string) model.ShareCredential {
		t.Helper()
		w := f.request("POST", "/api/torznab/endpoints", body, true, "")
		var v model.ShareCredential
		if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return v
	}
	for _, body := range []string{`{"name":"Disabled","scope":"all"}`, `{"name":"Expired","scope":"all","enabled":true,"expires_at":"2000-01-01T00:00:00Z"}`} {
		g := create(body)
		w := f.request("GET", "/torznab/"+g.Share.ID+"/api?t=caps&apikey="+g.Password, "", false, "")
		if w.Code != 401 {
			t.Fatal("disabled or expired access accepted", w.Code)
		}
	}
	g := create(`{"name":"Limited","scope":"all","enabled":true,"requests_per_minute":1,"media_types":["movie"]}`)
	path := "/torznab/" + g.Share.ID + "/api?t=caps&apikey=" + g.Password
	w := f.request("GET", path, "", false, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), `id="5000"`) || strings.Contains(w.Body.String(), `<audio-search available="yes"`) {
		t.Fatal("capabilities exceeded grant", w.Body.String())
	}
	w = f.request("GET", path, "", false, "")
	if w.Code != 429 || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), `code="500"`) {
		t.Fatal("rolling limit not enforced", w.Code)
	}
	local := sharingAPI(t, "")
	if w = local.request("POST", "/api/torznab/endpoints", `{"name":"Unsafe","scope":"all","enabled":true}`, true, ""); w.Code != 422 {
		t.Fatal("enabled without a configured origin", w.Code)
	}
	if w = local.request("GET", "/torznab/anything/api?t=caps&apikey=anything", "", false, ""); w.Code != 503 {
		t.Fatal("feed ignored deployment boundary", w.Code)
	}
}

func TestTorznabEpisodePagesUsePacksAndCurrentManualNumbering(t *testing.T) {
	f := sharingAPI(t, "https://owner.example.test")
	conn, err := pgx.Connect(f.ctx, f.dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(f.ctx)
	if _, err = conn.Exec(f.ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,imdb_id,years) VALUES('tv','123','tt7654321',ARRAY[2024]);
INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
('fixture','episode','{"title":"Example.Series.S01E02","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}'),
('fixture','pack','{"title":"Example.Series.S01.COMPLETE","info_hash":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}'),
('fixture','other','{"title":"Example.Series.S02E02","info_hash":"cccccccccccccccccccccccccccccccccccccccc"}'),
('fixture','unknown','{"title":"Example.Series.2024","info_hash":"dddddddddddddddddddddddddddddddddddddddd"}'),
('fixture','review','{"title":"Example.Series.S01E02","season":1,"episode":2,"info_hash":"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"}');
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason) SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture' FROM aiosources.torrents t CROSS JOIN aiosources.aio_works w;
DELETE FROM aiosources.aio_match_queue;
INSERT INTO aiosources.aio_match_reviews(provider_id,source_id,fingerprint,evidence_fingerprint,media_type,tmdb_id,override_episode,season,episode) SELECT provider_id,source_id,fields_fingerprint,md5(aiosources.aio_review_evidence(fields)::text),'tv','123',true,3,NULL FROM aiosources.torrents WHERE source_id='review';`); err != nil {
		t.Fatal(err)
	}
	g, err := f.db.Sharing.CreateShare(f.ctx, model.ShareInput{Format: "torznab", Name: "Client", Scope: "all", Enabled: true, Fields: store.CatalogFields()})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query        string
		total, count int
	}{{"&season=1&ep=2&limit=1", 2, 1}, {"&season=1&ep=2&limit=1&offset=1", 2, 1}, {"&season=1&ep=2&offset=2", 2, 0}, {"&season=3&ep=9", 1, 1}, {"&season=2", 1, 1}} {
		w := f.request("GET", "/torznab/"+g.Share.ID+"/api?t=tvsearch&imdbid=7654321&apikey="+g.Password+tc.query, "", false, "")
		var response struct {
			Response struct {
				Total int `xml:"total,attr"`
			} `xml:"channel>response"`
			Items []struct {
				Title string `xml:"title"`
			} `xml:"channel>item"`
		}
		if w.Code != 200 || xml.Unmarshal(w.Body.Bytes(), &response) != nil || response.Response.Total != tc.total || len(response.Items) != tc.count {
			t.Fatal("episode pagination or review failed", tc.query, w.Code, w.Body.String())
		}
	}
}

func TestPrivateTorznabCachedOnlyReturnsNoAnnouncesAndExcludesExpiredCache(t *testing.T) {
	f := sharingAPI(t, "https://owner.example.test")
	conn, err := pgx.Connect(f.ctx, f.dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(f.ctx)
	if _, err = conn.Exec(f.ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
 ('fixture','cached','{"title":"Example Cached Film","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","announce_url":"https://announce.example.invalid/admin-private-passkey/announce","download_url":"https://private.example.invalid/admin-private-passkey/file"}'),
 ('fixture','uncached','{"title":"Example Uncached Film","info_hash":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}');
 INSERT INTO aiosources.aio_shared_availability(service,hash,cached,checked_at,files) VALUES('torbox','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',true,now(),'[]');`); err != nil {
		t.Fatal(err)
	}
	response := f.request("POST", "/api/torznab/endpoints", `{"name":"Cached client","scope":"all","enabled":true}`, true, "")
	var grant model.ShareCredential
	if response.Code != 201 || json.Unmarshal(response.Body.Bytes(), &grant) != nil {
		t.Fatal("access creation failed", response.Code)
	}
	path := "/torznab/" + grant.Share.ID + "/api?t=search&cached_only=true&services=torbox&apikey=" + grant.Password
	response = f.request("GET", path, "", false, "")
	if response.Code != 200 || !strings.Contains(response.Body.String(), `total="1"`) {
		t.Fatal("cached-only result absent", response.Code)
	}
	for _, secret := range []string{"admin-private-passkey", "announce.example.invalid", "tr=", "Example Uncached Film"} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatal("cached-only Torznab disclosed an announce or uncached result")
		}
	}
	config, err := f.db.AIOConfig(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(f.ctx, `UPDATE aiosources.aio_shared_availability SET checked_at=now()-($1::int * interval '1 minute')-interval '1 minute'`, config.CacheMinutes); err != nil {
		t.Fatal(err)
	}
	response = f.request("GET", path, "", false, "")
	if response.Code != 200 || !strings.Contains(response.Body.String(), `total="0"`) || strings.Contains(response.Body.String(), "tr=") {
		t.Fatal("expired cache was offered or fell back to an announce", response.Code)
	}
}

func TestTorznabCategoriesAndAgeMatchWhatTheFeedShows(t *testing.T) {
	f := sharingAPI(t, "https://owner.example.test")
	conn, err := pgx.Connect(f.ctx, f.dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(f.ctx)
	consoles := []string{"PAL.XBOX360-GRP", "X360", "[XBOX One]", "XBOX_Series_X", "XBOX", "PS5", "PSP", "PSVita", "PlayStation_4", "eShop_NSW", "Nintendo Switch", "WiiU", "Wii_PAL", "3DS"}
	computers := []string{"v1.2-GRP", "Win64", "PC", "PSPhere", "Switchboard"}
	titles := map[string][]string{"game": {}, "tv": {"Example.Series.S01E02"}, "music": {"Example Duo - Example Album"}}
	for _, tag := range append(append([]string{}, consoles...), computers...) {
		titles["game"] = append(titles["game"], "Synthetic_Game_"+tag, "Synthetic.Game."+tag)
	}
	if _, err = conn.Exec(f.ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,igdb_id,musicbrainz_id,display_title,years) VALUES
('tv','123','','','Example Series','{2024}'),('game',NULL,'9','','Synthetic Game','{2024}'),('music',NULL,'','11111111-2222-3333-4444-555555555555','Example Album','{2024}')`); err != nil {
		t.Fatal(err)
	}
	number := 0
	for typ, list := range titles {
		for _, title := range list {
			number++
			if _, err = conn.Exec(f.ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('fixture',$1,jsonb_build_object('title',$2::text,'info_hash',lpad($1,40,'0')))`, fmt.Sprint(number), title); err != nil {
				t.Fatal(err)
			}
			if _, err = conn.Exec(f.ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason) SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture' FROM aiosources.torrents t CROSS JOIN aiosources.aio_works w WHERE t.source_id=$1 AND w.media_type=$2`, fmt.Sprint(number), typ); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err = conn.Exec(f.ctx, `DELETE FROM aiosources.aio_match_queue`); err != nil {
		t.Fatal(err)
	}
	g, err := f.db.Sharing.CreateShare(f.ctx, model.ShareInput{Format: "torznab", Name: "Client", Scope: "all", Enabled: true, Fields: store.CatalogFields()})
	if err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]int{
		"cat=5030,5040":           1,
		"cat=2040":                0,
		"cat=3050":                1,
		"cat=3000":                1,
		"cat=3010,3040":           0,
		"cat=1000":                2 * len(consoles),
		"cat=4050":                2 * len(computers),
		"cat=5000&maxage=7":       1,
		"cat=5000&minage=7":       0,
		"media=music&password=1":  1,
		"cat=5000,3000&maxage=30": 2,
	} {
		w := f.request("GET", "/torznab/"+g.Share.ID+"/api?t=search&limit=0&apikey="+g.Password+"&"+query, "", false, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), fmt.Sprintf(`total="%d"`, want)) {
			t.Errorf("%s: expected %d, got %d %s", query, want, w.Code, w.Body.String())
		}
	}
}
