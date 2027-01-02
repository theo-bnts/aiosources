package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/notifications"
)

func insertTestWork(t testing.TB, f sharingAPIFixture, conn *pgx.Conn, mediaType, tmdbID, title string, year int) int64 {
	t.Helper()
	var workID int64
	if err := conn.QueryRow(f.ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,years,display_title,localized_titles,poster_path)
 VALUES($1,$2,$3,$4,jsonb_build_object('en',$4::text),'/poster.jpg') RETURNING id`,
		mediaType, tmdbID, []int{year}, title).Scan(&workID); err != nil {
		t.Fatal("insert work:", err)
	}
	if _, err := conn.Exec(f.ctx, `INSERT INTO aiosources.aio_titles(work_id,title,normalized) VALUES($1,$2,$3)`,
		workID, title, model.NormalizeTitle(title)); err != nil {
		t.Fatal("insert title:", err)
	}
	return workID
}

func insertMatchedTorrent(t testing.TB, f sharingAPIFixture, conn *pgx.Conn, provider, sourceID, title string, size int64, workID int64, languages []string) {
	t.Helper()
	fields := map[string]any{
		"title":     title,
		"size":      size,
		"info_hash": strings.Repeat("a", 40-len(sourceID)) + sourceID,
	}
	if len(languages) > 0 {
		fields["languages"] = languages
	}
	raw, _ := json.Marshal(fields)
	var fp string
	if err := conn.QueryRow(f.ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES($1,$2,$3::jsonb) RETURNING fields_fingerprint`,
		provider, sourceID, string(raw)).Scan(&fp); err != nil {
		t.Fatal("insert torrent:", err)
	}
	if _, err := conn.Exec(f.ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason,normalized)
 VALUES($1,$2,$3,$4,1,'matched','verified',$5)`,
		provider, sourceID, fp, workID, model.NormalizeTitle(title)); err != nil {
		t.Fatal("insert match:", err)
	}
	if _, err := conn.Exec(f.ctx, `DELETE FROM aiosources.aio_match_queue WHERE provider_id=$1 AND source_id=$2`, provider, sourceID); err != nil {
		t.Fatal("clear match queue:", err)
	}
}

func TestNotificationChannelsSecretProtectionAndTestDelivery(t *testing.T) {
	f, addon, _ := addonAPI(t)

	var mu sync.Mutex
	var received []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		received = append(received, body)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	addon.Alerts.SetNotificationOptions(notifications.Options{Client: srv.Client(), AllowAnyDiscord: true})

	// Store encrypted webhook secret.
	putSec := f.request("PUT", "/api/secrets/discord_hook_1", fmt.Sprintf(`{"value":%q,"revision":0}`, srv.URL+"/api/webhooks/1/tok"), true, "")
	if putSec.Code != 204 {
		t.Fatalf("put secret failed: %d %s", putSec.Code, putSec.Body.String())
	}

	// Create first channel — automatically becomes default.
	created := f.request("POST", "/api/notifications/channels", `{"name":"Discord Alerts","type":"discord","enabled":true,"allow_trusted":true,"secret_ref":"discord_hook_1","config":{"username":"MyAlerts"}}`, true, "")
	if created.Code != 201 {
		t.Fatalf("create channel failed: %d %s", created.Code, created.Body.String())
	}
	var ch model.NotificationChannel
	if err := json.Unmarshal(created.Body.Bytes(), &ch); err != nil {
		t.Fatal(err)
	}
	if !ch.IsDefault || ch.ID == "" || ch.Revision != 1 {
		t.Fatalf("unexpected channel: %+v", ch)
	}

	// Referenced secret cannot be deleted while channel exists.
	delSec := f.request("DELETE", "/api/secrets/discord_hook_1", `{"revision":1}`, true, "")
	if delSec.Code != 409 {
		t.Fatalf("expected 409 deleting referenced secret, got %d %s", delSec.Code, delSec.Body.String())
	}

	// Test delivery works.
	tested := f.request("POST", "/api/notifications/channels/"+ch.ID+"/test", `{}`, true, "")
	if tested.Code != 200 {
		t.Fatalf("test notification failed: %d %s", tested.Code, tested.Body.String())
	}
	mu.Lock()
	gotCount := len(received)
	mu.Unlock()
	if gotCount != 1 {
		t.Fatalf("expected 1 test delivery, got %d", gotCount)
	}

	// Delete channel, then deleting secret succeeds.
	delCh := f.request("DELETE", "/api/notifications/channels/"+ch.ID, `{"revision":1}`, true, "")
	if delCh.Code != 204 {
		t.Fatalf("delete channel failed: %d %s", delCh.Code, delCh.Body.String())
	}
	delSec2 := f.request("DELETE", "/api/secrets/discord_hook_1", `{"revision":1}`, true, "")
	if delSec2.Code != 204 {
		t.Fatalf("expected 204 deleting unreferenced secret, got %d %s", delSec2.Code, delSec2.Body.String())
	}
}

func TestNotificationsRefuseTheDestinationsThatSourcesCannotReach(t *testing.T) {
	f, _, _ := addonAPI(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer srv.Close()
	for name, tc := range map[string]struct {
		url  string
		code int
		body string
	}{
		"local_hook":    {srv.URL + "/private-path", 200, "ok"},
		"metadata_hook": {"http://169.254.169.254/private-path", 502, "destination address is not permitted"},
	} {
		if put := f.request("PUT", "/api/secrets/"+name, fmt.Sprintf(`{"value":%q,"revision":0}`, tc.url), true, ""); put.Code != 204 {
			t.Fatal(name, put.Code, put.Body.String())
		}
		created := f.request("POST", "/api/notifications/channels", fmt.Sprintf(`{"name":%q,"type":"webhook","enabled":true,"secret_ref":%q,"config":{}}`, name, name), true, "")
		var channel model.NotificationChannel
		if err := json.Unmarshal(created.Body.Bytes(), &channel); err != nil || created.Code != 201 {
			t.Fatal(name, created.Code, created.Body.String(), err)
		}
		tested := f.request("POST", "/api/notifications/channels/"+channel.ID+"/test", `{}`, true, "")
		if body := tested.Body.String(); tested.Code != tc.code || !strings.Contains(body, tc.body) || strings.Contains(body, "private-path") {
			t.Error(name, tested.Code, body)
		}
	}
}

func TestReleaseAlertLifecycleFiltersRetryAndAutoDelete(t *testing.T) {
	f, addon, conn := addonAPI(t)

	var mu sync.Mutex
	var failNext bool
	var deliveries []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		shouldFail := failNext
		mu.Unlock()
		if shouldFail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		deliveries = append(deliveries, body)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	addon.Alerts.SetNotificationOptions(notifications.Options{Client: srv.Client(), AllowAnyDiscord: true})

	if res := f.request("PUT", "/api/secrets/discord_main", fmt.Sprintf(`{"value":%q,"revision":0}`, srv.URL+"/api/webhooks/10/secret-tok"), true, ""); res.Code != 204 {
		t.Fatalf("put secret: %d", res.Code)
	}
	chResp := f.request("POST", "/api/notifications/channels", `{"name":"Main Discord","type":"discord","enabled":true,"allow_trusted":true,"secret_ref":"discord_main"}`, true, "")
	if chResp.Code != 201 {
		t.Fatalf("create channel: %d %s", chResp.Code, chResp.Body.String())
	}
	var ch model.NotificationChannel
	_ = json.Unmarshal(chResp.Body.Bytes(), &ch)

	// Insert works: one movie with 0 torrents, one movie with a torrent, one TV series with S01E01 only.
	unreleasedMovie := insertTestWork(t, f, conn, "movie", "90001", "Future Odyssey", 2027)
	releasedMovie := insertTestWork(t, f, conn, "movie", "90002", "Existing Odyssey", 2025)
	insertMatchedTorrent(t, f, conn, "src-a", "1001", "Existing.Odyssey.2025.1080p", 2<<30, releasedMovie, []string{"fr"})
	tvWork := insertTestWork(t, f, conn, "tv", "90003", "Space Chronicle", 2026)
	insertMatchedTorrent(t, f, conn, "src-a", "1002", "Space.Chronicle.S01E01.1080p", 1<<30, tvWork, []string{"en"})

	// Default search returns only released works; include_unavailable=true returns unreleased works too.
	defSearch := f.request("GET", "/api/catalog/search?q=Odyssey", "", true, "")
	var defPage model.List[model.CatalogTitle]
	if defSearch.Code != 200 || json.Unmarshal(defSearch.Body.Bytes(), &defPage) != nil || len(defPage.Items) != 1 || defPage.Items[0].ID != releasedMovie {
		t.Fatalf("default search mismatch: %d %+v", defSearch.Code, defPage)
	}
	fullSearch := f.request("GET", "/api/catalog/search?q=Odyssey&include_unavailable=true", "", true, "")
	var fullPage model.List[model.CatalogTitle]
	if fullSearch.Code != 200 || json.Unmarshal(fullSearch.Body.Bytes(), &fullPage) != nil || len(fullPage.Items) != 2 {
		t.Fatalf("full search mismatch: %d %+v", fullSearch.Code, fullPage)
	}
	if fullPage.Items[0].ID != releasedMovie || fullPage.Items[1].ID != unreleasedMovie || fullPage.Items[1].Releases != 0 {
		t.Fatalf("expected released movie first then 0-release movie: %+v", fullPage.Items)
	}

	// Reject alert on a movie that already has a torrent.
	conflictMovie := f.request("POST", "/api/alerts", fmt.Sprintf(`{"work_id":%d,"channel_id":%q,"filters":{}}`, releasedMovie, ch.ID), true, "")
	if conflictMovie.Code != 409 {
		t.Fatalf("expected 409 on already-available movie, got %d %s", conflictMovie.Code, conflictMovie.Body.String())
	}

	// Reject TV alert without season/episode, and reject S01E01 which already has a torrent.
	badTV := f.request("POST", "/api/alerts", fmt.Sprintf(`{"work_id":%d,"channel_id":%q,"filters":{}}`, tvWork, ch.ID), true, "")
	if badTV.Code != 422 {
		t.Fatalf("expected 422 for TV alert without episode, got %d %s", badTV.Code, badTV.Body.String())
	}
	conflictEp := f.request("POST", "/api/alerts", fmt.Sprintf(`{"work_id":%d,"season":1,"episode":1,"channel_id":%q,"filters":{}}`, tvWork, ch.ID), true, "")
	if conflictEp.Code != 409 {
		t.Fatalf("expected 409 for already-available episode S01E01, got %d %s", conflictEp.Code, conflictEp.Body.String())
	}

	// Create alert on S01E02 (no release yet) and on unreleased movie with filters: min_size="1 GB", language FR + MULTI.
	epAlertResp := f.request("POST", "/api/alerts", fmt.Sprintf(`{"work_id":%d,"season":1,"episode":2,"channel_id":%q,"filters":{}}`, tvWork, ch.ID), true, "")
	if epAlertResp.Code != 201 {
		t.Fatalf("create S01E02 alert failed: %d %s", epAlertResp.Code, epAlertResp.Body.String())
	}
	movieAlertResp := f.request("POST", "/api/alerts", fmt.Sprintf(`{"work_id":%d,"channel_id":%q,"filters":{"min_size":"1 GB","language":"fr","language_mode":"multi"}}`, unreleasedMovie, ch.ID), true, "")
	if movieAlertResp.Code != 201 {
		t.Fatalf("create movie alert failed: %d %s", movieAlertResp.Code, movieAlertResp.Body.String())
	}
	var movieAlert model.ReleaseAlert
	_ = json.Unmarshal(movieAlertResp.Body.Bytes(), &movieAlert)

	// Duplicate alert rejected.
	dupResp := f.request("POST", "/api/alerts", fmt.Sprintf(`{"work_id":%d,"channel_id":%q,"filters":{}}`, unreleasedMovie, ch.ID), true, "")
	if dupResp.Code != 409 {
		t.Fatalf("expected 409 duplicate alert, got %d %s", dupResp.Code, dupResp.Body.String())
	}

	// 1) Non-matching torrents: 500 MB FR (too small) and 4 GB EN (wrong language) -> must NOT trigger.
	insertMatchedTorrent(t, f, conn, "src-a", "2001", "Future.Odyssey.2027.FRENCH.CAM", 500<<20, unreleasedMovie, []string{"fr"})
	insertMatchedTorrent(t, f, conn, "src-a", "2002", "Future.Odyssey.2027.1080p.ENG", 4<<30, unreleasedMovie, []string{"en"})
	if err := addon.Alerts.ProcessReleaseAlerts(f.ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(deliveries) != 0 {
		t.Fatalf("expected 0 deliveries for non-matching torrents, got %d", len(deliveries))
	}
	mu.Unlock()

	// 2) Matching 3 GB MULTI torrent arrives, but webhook temporarily returns 500 -> enters retrying without deleting alert.
	mu.Lock()
	failNext = true
	mu.Unlock()
	insertMatchedTorrent(t, f, conn, "src-a", "2003", "Future.Odyssey.2027.1080p.MULTI.WEB-DL", 3<<30, unreleasedMovie, []string{"multi"})
	if _, err := f.db.WakeReleaseAlertsForWorks(f.ctx, []int64{unreleasedMovie}); err != nil {
		t.Fatal(err)
	}
	if err := addon.Alerts.ProcessReleaseAlerts(f.ctx); err != nil {
		t.Fatal(err)
	}
	retrying, err := f.db.ReleaseAlert(f.ctx, movieAlert.ID, "en")
	if err != nil {
		t.Fatalf("retrying alert was unexpectedly deleted: %v", err)
	}
	if retrying.Status != model.AlertStatusRetrying || retrying.Attempts != 1 || retrying.LastError == "" || strings.Contains(retrying.LastError, "secret-tok") {
		t.Fatalf("unexpected retrying state: %+v", retrying)
	}
	// Only an alert that can still be sent schedules the next attempt.
	for _, enabled := range []bool{false, true} {
		if _, err := conn.Exec(f.ctx, `UPDATE aiosources.notification_channels SET enabled=$2 WHERE id=$1`, ch.ID, enabled); err != nil {
			t.Fatal(err)
		}
		if next, err := f.db.NextReleaseAlertRetry(f.ctx); err != nil || (next != nil) != enabled {
			t.Fatalf("next retry with the channel enabled=%t: %v %v", enabled, next, err)
		}
	}

	// 3) Webhook recovers -> delivery succeeds, rich embed sent, alert auto-deletes!
	mu.Lock()
	failNext = false
	mu.Unlock()
	if _, err := conn.Exec(f.ctx, `UPDATE aiosources.release_alerts SET next_attempt=now() WHERE id=$1`, movieAlert.ID); err != nil {
		t.Fatal(err)
	}
	if err := addon.Alerts.ProcessReleaseAlerts(f.ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(deliveries) != 1 {
		t.Fatalf("expected 1 delivered movie notification, got %d", len(deliveries))
	}
	rawMoviePayload, _ := json.Marshal(deliveries[0])
	mu.Unlock()
	if !strings.Contains(string(rawMoviePayload), "Future Odyssey") || !strings.Contains(string(rawMoviePayload), "https://addon.example/browse/search/"+strconv.FormatInt(unreleasedMovie, 10)) {
		t.Fatalf("unexpected discord payload: %s", string(rawMoviePayload))
	}
	if _, err := f.db.ReleaseAlert(f.ctx, movieAlert.ID, "en"); err == nil {
		t.Fatal("movie alert was not auto-deleted after delivery")
	}

	// 4) TV series: S01E03 arrives -> does NOT trigger S01E02 alert. Then S01E02 arrives -> triggers and auto-deletes!
	insertMatchedTorrent(t, f, conn, "src-a", "3001", "Space.Chronicle.S01E03.1080p", 2<<30, tvWork, []string{"en"})
	if _, err := f.db.WakeReleaseAlertsForWorks(f.ctx, []int64{tvWork}); err != nil {
		t.Fatal(err)
	}
	if err := addon.Alerts.ProcessReleaseAlerts(f.ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(deliveries) != 1 {
		t.Fatalf("S01E03 wrongly triggered S01E02 alert: deliveries=%d", len(deliveries))
	}
	mu.Unlock()

	insertMatchedTorrent(t, f, conn, "src-a", "3002", "Space.Chronicle.S01E02.1080p", 2<<30, tvWork, []string{"en"})
	if _, err := f.db.WakeReleaseAlertsForWorks(f.ctx, []int64{tvWork}); err != nil {
		t.Fatal(err)
	}
	if err := addon.Alerts.ProcessReleaseAlerts(f.ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(deliveries) != 2 {
		t.Fatalf("expected S01E02 delivery, got %d", len(deliveries))
	}
	tvEmbeds, _ := deliveries[1]["embeds"].([]any)
	tvEmbed, _ := tvEmbeds[0].(map[string]any)
	mu.Unlock()
	if !strings.Contains(fmt.Sprint(tvEmbed["title"]), "S01E02") || !strings.Contains(fmt.Sprint(tvEmbed["url"]), "season=1&episode=2") {
		t.Fatalf("unexpected TV embed: %+v", tvEmbed)
	}
	remaining, err := f.db.ListReleaseAlerts(f.ctx, "", "", "en")
	if err != nil || len(remaining) != 0 {
		t.Fatalf("expected 0 remaining alerts after auto-delete, got %+v err=%v", remaining, err)
	}
}

func TestTrustedUserAlertPermissionsChannelIsolationAndCleanup(t *testing.T) {
	f, addon, conn := addonAPI(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	addon.Alerts.SetNotificationOptions(notifications.Options{Client: srv.Client(), AllowAnyDiscord: true})

	if res := f.request("PUT", "/api/secrets/hook_shared", fmt.Sprintf(`{"value":%q,"revision":0}`, srv.URL+"/api/webhooks/1/shared"), true, ""); res.Code != 204 {
		t.Fatalf("put secret: %d", res.Code)
	}
	if res := f.request("PUT", "/api/secrets/hook_private", fmt.Sprintf(`{"value":%q,"revision":0}`, srv.URL+"/api/webhooks/2/private"), true, ""); res.Code != 204 {
		t.Fatalf("put secret: %d", res.Code)
	}
	sharedResp := f.request("POST", "/api/notifications/channels", `{"name":"Shared Discord","type":"discord","enabled":true,"allow_trusted":true,"secret_ref":"hook_shared"}`, true, "")
	privateResp := f.request("POST", "/api/notifications/channels", `{"name":"Admin Only","type":"discord","enabled":true,"allow_trusted":false,"secret_ref":"hook_private"}`, true, "")
	var sharedCh, privateCh model.NotificationChannel
	_ = json.Unmarshal(sharedResp.Body.Bytes(), &sharedCh)
	_ = json.Unmarshal(privateResp.Body.Bytes(), &privateCh)

	workID := insertTestWork(t, f, conn, "movie", "91001", "Upcoming Indie Film", 2028)

	// Create two trusted users: one with alerts_enabled=true, one with alerts_enabled=false.
	u1Resp := f.request("POST", "/api/trusted-users", `{"email":"alerts@mail.example","password":"synthetic trusted password","enabled":true,"search_enabled":true,"alerts_enabled":true}`, true, "")
	u2Resp := f.request("POST", "/api/trusted-users", `{"email":"noalerts@mail.example","password":"synthetic trusted password","enabled":true,"search_enabled":true,"alerts_enabled":false}`, true, "")
	if u1Resp.Code != 201 || u2Resp.Code != 201 {
		t.Fatalf("create trusted users failed: %d %d", u1Resp.Code, u2Resp.Code)
	}
	var u1 model.TrustedUser
	_ = json.Unmarshal(u1Resp.Body.Bytes(), &u1)

	loginUser := func(email string) *http.Cookie {
		res := trustedRequest(f, nil, "POST", "/api/trusted/login", fmt.Sprintf(`{"email":%q,"password":"synthetic trusted password"}`, email))
		if res.Code != 200 {
			t.Fatalf("trusted login failed for %s: %d", email, res.Code)
		}
		for _, c := range res.Result().Cookies() {
			if c.Name == trustedSessionCookie {
				return c
			}
		}
		t.Fatal("missing trusted session cookie")
		return nil
	}
	c1 := loginUser("alerts@mail.example")
	c2 := loginUser("noalerts@mail.example")

	// User without alerts_enabled gets 403 on alert endpoints and cannot discover 0-torrent works via include_unavailable.
	if got := trustedRequest(f, c2, "GET", "/api/trusted/alerts", ""); got.Code != 403 {
		t.Fatalf("expected 403 for user without alerts_enabled, got %d", got.Code)
	}
	noUnavail := trustedRequest(f, c2, "GET", "/api/trusted/catalog/search?q=Upcoming+Indie&include_unavailable=true", "")
	var p2 model.List[model.CatalogTitle]
	if noUnavail.Code != 200 || json.Unmarshal(noUnavail.Body.Bytes(), &p2) != nil || len(p2.Items) != 0 {
		t.Fatalf("user without alerts_enabled saw unavailable work: %d %+v", noUnavail.Code, p2)
	}

	// User with alerts_enabled CAN discover 0-torrent works and sees ONLY allow_trusted channels without secrets.
	withUnavail := trustedRequest(f, c1, "GET", "/api/trusted/catalog/search?q=Upcoming+Indie&include_unavailable=true", "")
	var p1 model.List[model.CatalogTitle]
	if withUnavail.Code != 200 || json.Unmarshal(withUnavail.Body.Bytes(), &p1) != nil || len(p1.Items) != 1 || p1.Items[0].ID != workID {
		t.Fatalf("trusted user with alerts_enabled failed unavailable search: %d %+v", withUnavail.Code, p1)
	}
	chList := trustedRequest(f, c1, "GET", "/api/trusted/notifications/channels", "")
	if chList.Code != 200 || strings.Contains(chList.Body.String(), "hook_shared") || strings.Contains(chList.Body.String(), "Admin Only") || !strings.Contains(chList.Body.String(), "Shared Discord") {
		t.Fatalf("unexpected trusted channels response: %d %s", chList.Code, chList.Body.String())
	}

	// Trusted user cannot access admin notification endpoints.
	if got := trustedRequest(f, c1, "GET", "/api/notifications/channels", ""); got.Code != 401 {
		t.Fatalf("trusted user reached admin channel endpoint: %d", got.Code)
	}

	// Trusted user cannot use admin-only channel.
	if got := trustedRequest(f, c1, "POST", "/api/trusted/alerts", fmt.Sprintf(`{"work_id":%d,"channel_id":%q,"filters":{}}`, workID, privateCh.ID)); got.Code != 422 {
		t.Fatalf("trusted user used admin-only channel: %d %s", got.Code, got.Body.String())
	}

	// Admin creates an alert; trusted user also creates their own alert on the same work using shared channel.
	adminAlertResp := f.request("POST", "/api/alerts", fmt.Sprintf(`{"work_id":%d,"channel_id":%q,"filters":{}}`, workID, privateCh.ID), true, "")
	if adminAlertResp.Code != 201 {
		t.Fatalf("admin alert failed: %d %s", adminAlertResp.Code, adminAlertResp.Body.String())
	}
	var adminAlert model.ReleaseAlert
	_ = json.Unmarshal(adminAlertResp.Body.Bytes(), &adminAlert)

	trustedAlertResp := trustedRequest(f, c1, "POST", "/api/trusted/alerts", fmt.Sprintf(`{"work_id":%d,"channel_id":%q,"filters":{"min_size":"500 MB"}}`, workID, sharedCh.ID))
	if trustedAlertResp.Code != 201 {
		t.Fatalf("trusted alert failed: %d %s", trustedAlertResp.Code, trustedAlertResp.Body.String())
	}

	// Trusted user cannot see or delete admin's alert.
	if got := trustedRequest(f, c1, "DELETE", "/api/trusted/alerts/"+adminAlert.ID, `{"revision":1}`); got.Code != 404 {
		t.Fatalf("trusted user deleted admin alert: %d", got.Code)
	}
	tList := trustedRequest(f, c1, "GET", "/api/trusted/alerts", "")
	var tAlerts struct {
		Items []model.ReleaseAlert `json:"items"`
	}
	if tList.Code != 200 || json.Unmarshal(tList.Body.Bytes(), &tAlerts) != nil || len(tAlerts.Items) != 1 {
		t.Fatalf("trusted user should only see their own alert: %d %s", tList.Code, tList.Body.String())
	}

	// The confirmations tell how many alerts a deletion removes.
	if users := f.request("GET", "/api/trusted-users", "", true, ""); users.Code != 200 || strings.Count(users.Body.String(), `"active_alerts":1`) != 1 {
		t.Fatalf("account list without the alert count: %d %s", users.Code, users.Body.String())
	}
	if controls := f.request("GET", "/api/aiosources/controls", "", true, ""); controls.Code != 200 || !strings.Contains(controls.Body.String(), `"release_alerts":{"movie":2}`) {
		t.Fatalf("controls without the alert count: %d %s", controls.Code, controls.Body.String())
	}

	// Deleting the trusted user cleans up their alerts while keeping admin's alert.
	if del := f.request("DELETE", "/api/trusted-users/"+u1.ID, fmt.Sprintf(`{"revision":%d}`, u1.Revision), true, ""); del.Code != 204 {
		t.Fatalf("delete trusted user failed: %d %s", del.Code, del.Body.String())
	}
	remaining, err := f.db.ListReleaseAlerts(f.ctx, "", "", "en")
	if err != nil || len(remaining) != 1 || remaining[0].ID != adminAlert.ID {
		t.Fatalf("expected only admin alert after trusted user deletion, got %+v err=%v", remaining, err)
	}
}

func TestCachedOnlyAlertsNeedInstanceDebridAndTheEpisodeFile(t *testing.T) {
	f, addon, conn := addonAPI(t)
	var deliveries, checks atomic.Int32
	var uncached atomic.Bool
	var files atomic.Value
	files.Store(`[]`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hash := r.URL.Query().Get("hash")
		if hash == "" {
			deliveries.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		checks.Add(1)
		if uncached.Load() {
			fmt.Fprint(w, `{"success":true,"data":{}}`)
			return
		}
		fmt.Fprintf(w, `{"success":true,"data":{%q:{"hash":%q,"name":"Example","size":100,"files":%s}}}`, hash, hash, files.Load())
	}))
	defer srv.Close()
	addon.Alerts.SetNotificationOptions(notifications.Options{Client: srv.Client(), AllowAnyDiscord: true})
	addon.Providers.TBBase, addon.Providers.Client = srv.URL, srv.Client()

	put := func(name, value string) {
		if res := f.request("PUT", "/api/secrets/"+name, fmt.Sprintf(`{"value":%q,"revision":0}`, value), true, ""); res.Code != 204 {
			t.Fatalf("put secret: %d %s", res.Code, res.Body.String())
		}
	}
	source, _ := json.Marshal(map[string]string{"json": `{"version":1,"id":"src-a","name":"Example source","adapter":"json","url":"https://source.example/api","enabled":false}`})
	if res := f.request("PUT", "/api/providers/src-a", string(source), true, ""); res.Code != 200 {
		t.Fatalf("save source: %d %s", res.Code, res.Body.String())
	}
	put("hook", srv.URL+"/api/webhooks/1/shared")
	put("torbox", "synthetic-key")
	config, err := f.db.AIOConfig(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	config.TorBoxSecret = "torbox"
	if err := addon.SaveConfig(f.ctx, config); err != nil {
		t.Fatal(err)
	}
	var ch model.NotificationChannel
	created := f.request("POST", "/api/notifications/channels", `{"name":"Example","type":"discord","enabled":true,"allow_trusted":true,"secret_ref":"hook"}`, true, "")
	if created.Code != 201 || json.Unmarshal(created.Body.Bytes(), &ch) != nil {
		t.Fatalf("create channel: %d %s", created.Code, created.Body.String())
	}
	process := func() {
		t.Helper()
		if _, err := conn.Exec(f.ctx, `UPDATE aiosources.release_alerts SET next_attempt=now()`); err != nil {
			t.Fatal(err)
		}
		if err := addon.Alerts.ProcessReleaseAlerts(f.ctx); err != nil {
			t.Fatal(err)
		}
	}

	// Only an account allowed to use the instance debrid accounts can wait for cached results.
	movie := insertTestWork(t, f, conn, "movie", "92001", "Example Voyage", 2028)
	const account = `{"email":"reader@mail.example","password":"synthetic trusted password","enabled":true,"trending_enabled":true,"seeders_enabled":true,"search_enabled":true,"stremio_enabled":true,"torznab_enabled":true,"catalog_enabled":true,"alerts_enabled":true,"use_instance_debrid":%t,"use_instance_announces":true,"revision":%d}`
	var user model.TrustedUser
	saveUser := func(method, path string, allowed bool) {
		t.Helper()
		res := f.request(method, path, fmt.Sprintf(account, allowed, user.Revision), true, "")
		if res.Code >= 300 || json.Unmarshal(res.Body.Bytes(), &user) != nil {
			t.Fatalf("save trusted user: %d %s", res.Code, res.Body.String())
		}
	}
	login := func() *http.Cookie {
		t.Helper()
		res := trustedRequest(f, nil, "POST", "/api/trusted/login", `{"email":"reader@mail.example","password":"synthetic trusted password"}`)
		for _, cookie := range res.Result().Cookies() {
			if cookie.Name == trustedSessionCookie {
				return cookie
			}
		}
		t.Fatalf("trusted login: %d", res.Code)
		return nil
	}
	alert := func(work int64, episode string, cached bool, revision int64) string {
		return fmt.Sprintf(`{"work_id":%d%s,"channel_id":%q,"filters":{"providers":null,"language":null,"language_mode":null,"min_size":null,"max_size":null,"cached_only":%t},"revision":%d}`, work, episode, ch.ID, cached, revision)
	}
	saveUser("POST", "/api/trusted-users", false)
	cookie := login()
	if got := trustedRequest(f, cookie, "POST", "/api/trusted/alerts", alert(movie, "", true, 0)); got.Code != 422 || !strings.Contains(got.Body.String(), "instance debrid accounts") {
		t.Fatalf("cached-only alert without debrid access: %d %s", got.Code, got.Body.String())
	}
	var own model.ReleaseAlert
	if got := trustedRequest(f, cookie, "POST", "/api/trusted/alerts", alert(movie, "", false, 0)); got.Code != 201 || json.Unmarshal(got.Body.Bytes(), &own) != nil {
		t.Fatalf("create alert: %d %s", got.Code, got.Body.String())
	}
	if got := trustedRequest(f, cookie, "PUT", "/api/trusted/alerts/"+own.ID, alert(movie, "", true, own.Revision)); got.Code != 422 {
		t.Fatalf("cached-only update without debrid access: %d %s", got.Code, got.Body.String())
	}

	// An access removed later stops the checks until it is given back.
	saveUser("PUT", "/api/trusted-users/"+user.ID, true)
	if got := trustedRequest(f, login(), "PUT", "/api/trusted/alerts/"+own.ID, alert(movie, "", true, own.Revision)); got.Code != 200 {
		t.Fatalf("cached-only update with debrid access: %d %s", got.Code, got.Body.String())
	}
	saveUser("PUT", "/api/trusted-users/"+user.ID, false)
	insertMatchedTorrent(t, f, conn, "src-a", "4001", "Example.Voyage.2028.1080p", 2<<30, movie, nil)
	process()
	if checks.Load() != 0 || deliveries.Load() != 0 {
		t.Fatalf("alert used debrid accounts its owner cannot use: checks=%d deliveries=%d", checks.Load(), deliveries.Load())
	}
	saveUser("PUT", "/api/trusted-users/"+user.ID, true)
	process()
	if checks.Load() == 0 || deliveries.Load() != 1 {
		t.Fatalf("alert with debrid access: checks=%d deliveries=%d", checks.Load(), deliveries.Load())
	}

	// A cached season without a file list does not prove that it has the episode.
	series := insertTestWork(t, f, conn, "tv", "92002", "Example Chronicle", 2028)
	if got := f.request("POST", "/api/alerts", alert(series, `,"season":1,"episode":2`, true, 0), true, ""); got.Code != 201 {
		t.Fatalf("create episode alert: %d %s", got.Code, got.Body.String())
	}
	insertMatchedTorrent(t, f, conn, "src-a", "4002", "Example.Chronicle.S01.1080p", 2<<30, series, nil)
	process()
	if deliveries.Load() != 1 {
		t.Fatal("alert announced an episode that no file confirms")
	}
	files.Store(`[{"id":0,"name":"Example.Chronicle.S01E02.mkv","size":100}]`)
	if err := f.db.Availability.ResetAIOCache(f.ctx); err != nil {
		t.Fatal(err)
	}
	process()
	if deliveries.Load() != 2 {
		t.Fatal("alert missed a confirmed episode")
	}

	// Elsewhere an uncached result of an old release is kept for days. An alert
	// waits for it to be cached, so it asks again after the retry delay.
	uncached.Store(true)
	classic := insertTestWork(t, f, conn, "movie", "92003", "Example Classic", 2001)
	if got := f.request("POST", "/api/alerts", alert(classic, "", true, 0), true, ""); got.Code != 201 {
		t.Fatalf("create alert for an old release: %d %s", got.Code, got.Body.String())
	}
	insertMatchedTorrent(t, f, conn, "src-a", "4003", "Example.Classic.2001.1080p", 2<<30, classic, nil)
	if _, err := conn.Exec(f.ctx, `UPDATE aiosources.torrents SET first_seen_at=now()-interval '10 years' WHERE source_id='4003'`); err != nil {
		t.Fatal(err)
	}
	before := checks.Load()
	process()
	process()
	if checks.Load() != before+1 || deliveries.Load() != 2 {
		t.Fatalf("alert for an uncached release: checks=%d deliveries=%d", checks.Load()-before, deliveries.Load())
	}
	uncached.Store(false)
	if _, err := conn.Exec(f.ctx, `UPDATE aiosources.aio_availability SET checked_at=checked_at-interval '16 minutes';
UPDATE aiosources.aio_shared_availability SET checked_at=checked_at-interval '16 minutes';
UPDATE aiosources.aio_resources SET checked_at=checked_at-interval '16 minutes',last_attempt=last_attempt-interval '16 minutes'`); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); deliveries.Load() != 3; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("alert kept the uncached result of an old release")
		}
		process()
	}
}
