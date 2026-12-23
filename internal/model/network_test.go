package model

import (
	"encoding/json"
	"testing"
)

func TestPublicLimitsRequireExplicitValuesBeforeRemovingRestrictions(t *testing.T) {
	for _, raw := range []string{`{}`, `null`, `{"setup_per_minute":0,"requests_per_minute":0}`, `{"setup_per_minute":0,"requests_per_minute":0,"concurrent":null}`, `{"setup_per_minute":0,"requests_per_minute":0,"concurrent":0,"unknown":1}`} {
		var limits PublicLimits
		if json.Unmarshal([]byte(raw), &limits) == nil {
			t.Fatal("ambiguous limits silently removed a restriction")
		}
	}
	var limits PublicLimits
	if err := json.Unmarshal([]byte(`{"setup_per_minute":0,"requests_per_minute":0,"concurrent":0}`), &limits); err != nil || !limits.Valid() {
		t.Fatal("explicit unlimited values were rejected", err)
	}
}

func TestNetworkSettingsRejectCredentialsAndInvalidRoutes(t *testing.T) {
	base := NetworkSettings{Revision: 1, Default: NetworkSystem, Proxies: []NetworkProxy{{ID: "warp", Name: "WARP", URL: "socks5://127.0.0.1:40000", Enabled: true}}, Overrides: map[string]string{}}
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{
		"http://user:private@proxy.example:8080", "http://proxy.example/?token=private", "http://proxy.example/path", "http://proxy.example/#fragment", "ftp://proxy.example", "http://proxy.example:0", "http://proxy.example:65536", "http://proxy.example/?", "http://[fe80::1%25eth0]:8080", " http://proxy.example:8080",
	} {
		input := base
		input.Proxies = append([]NetworkProxy(nil), base.Proxies...)
		input.Proxies[0].URL = address
		if input.Validate() == nil {
			t.Error("Accepted a credential-bearing or unsupported proxy URL")
		}
	}
	for _, address := range []string{"http://proxy:8080", "https://proxy.example", "socks5h://[::1]:40000"} {
		input := base
		input.Proxies = append([]NetworkProxy(nil), base.Proxies...)
		input.Proxies[0].URL = address
		if err := input.Validate(); err != nil {
			t.Error("Rejected a supported proxy address")
		}
	}
	for target, route := range map[string]string{"source:valid": "missing", "http://arbitrary.example": "warp", "metadata:": "warp"} {
		input := base
		input.Overrides = map[string]string{target: route}
		if input.Validate() == nil {
			t.Error("Accepted an invalid connection assignment")
		}
	}
	input := base
	input.Proxies = append(append([]NetworkProxy(nil), base.Proxies...), base.Proxies[0])
	if input.Validate() == nil {
		t.Fatal("Accepted duplicate proxy IDs")
	}
}

func TestNetworkDownloadRoutingUsesOnlyExplicitOverrides(t *testing.T) {
	s := NetworkSettings{Default: "shared", Overrides: map[string]string{"debrid:alldebrid": "warp", "source:local": NetworkDirect}}
	for target, expected := range map[string]string{"debrid:alldebrid": "warp", "download:alldebrid": "warp", "download:torbox": "shared", "metadata:future": "shared", "source:new": "shared", "source:local": NetworkDirect} {
		if s.Route(target) != expected {
			t.Error("Routing did not preserve its scoped inheritance")
		}
	}
	s.Overrides["download:alldebrid"] = NetworkDirect
	if s.Route("download:alldebrid") != NetworkDirect || s.Route("download:torbox") != "shared" {
		t.Fatal("An explicit browser-download override was ignored")
	}
}

func TestMediaFlowRequiresPasswordAndScopedDebridRoutes(t *testing.T) {
	s := NetworkSettings{Revision: 1, Default: NetworkSystem, Proxies: []NetworkProxy{{ID: "flow", Name: "MediaFlow", URL: "https://relay.example.test", Type: NetworkMediaFlow, APIPasswordRef: "flow-password"}}, Overrides: map[string]string{"debrid:torbox": "flow"}}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"source:remote-catalog", "metadata:tmdb", "download:torbox", "stremio:torbox", "debrid:unknown"} {
		s.Overrides = map[string]string{target: "flow"}
		if s.Validate() == nil {
			t.Errorf("Accepted MediaFlow outside a supported debrid API route: %s", target)
		}
	}
	s.Overrides = nil
	s.Default = "flow"
	if s.Validate() == nil {
		t.Error("Accepted MediaFlow as the default connection")
	}
	s.Default = NetworkSystem
	s.Proxies[0].APIPasswordRef = ""
	if s.Validate() == nil {
		t.Error("Accepted an unauthenticated MediaFlow profile")
	}
}

func TestScopedNetworkRoutingAndClientDirectDownloads(t *testing.T) {
	s := NetworkSettings{
		Revision: 1,
		Default:  NetworkSystem,
		Proxies: []NetworkProxy{
			{ID: "warp", Name: "WARP", URL: "socks5://127.0.0.1:40000", Enabled: true},
			{ID: "vpn", Name: "VPN", URL: "http://proxy.example:8080", Enabled: true},
			{ID: "flow", Name: "Flow", URL: "https://relay.example", Type: NetworkMediaFlow, APIPasswordRef: "flow-key"},
		},
		Overrides: map[string]string{
			"debrid:realdebrid":   "warp",
			"download:realdebrid": "warp",
			"security:virustotal": "vpn",
		},
		RoleRouting: map[string]map[string]string{
			NetworkAudienceTrusted: {"download:realdebrid": "vpn", "download:torbox": "vpn", "debrid:torbox": "flow"},
			NetworkAudiencePublic:  {"download:torbox": "warp"},
		},
		UserRouting: map[string]map[string]string{
			"user-a": {"download:realdebrid": NetworkClientDirect},
			"user-b": {"download:realdebrid": NetworkSystem, "debrid:realdebrid": "vpn"},
		},
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("expected valid scoped routing, got %v", err)
	}
	cases := []struct {
		actor  NetworkActor
		target string
		want   string
	}{
		{NetworkActor{}, "download:realdebrid", "warp"},
		{NetworkActor{}, "security:virustotal", "vpn"},
		{NetworkActor{Role: NetworkAudienceAdmin}, "download:realdebrid", "warp"},
		{NetworkActor{Role: NetworkAudienceAdmin}, "download:torbox", NetworkSystem},
		// Public downloads default to client_direct unless explicitly overridden per service.
		{NetworkActor{Role: NetworkAudiencePublic}, "download:realdebrid", NetworkClientDirect},
		{NetworkActor{Role: NetworkAudiencePublic}, "download:torbox", "warp"},
		{NetworkActor{Role: NetworkAudiencePublic}, "debrid:realdebrid", "warp"},
		// Trusted defaults inherit admin/server connection when unset, or use Trusted role overrides.
		{NetworkActor{Role: NetworkAudienceTrusted, UserID: "user-default"}, "download:realdebrid", "vpn"},
		{NetworkActor{Role: NetworkAudienceTrusted, UserID: "user-default"}, "download:alldebrid", NetworkSystem},
		{NetworkActor{Role: NetworkAudienceTrusted, UserID: "user-default"}, "debrid:torbox", "flow"},
		{NetworkActor{Role: NetworkAudienceTrusted, UserID: "user-a"}, "download:realdebrid", NetworkClientDirect},
		{NetworkActor{Role: NetworkAudienceTrusted, UserID: "user-b"}, "download:realdebrid", NetworkSystem},
		{NetworkActor{Role: NetworkAudienceTrusted, UserID: "user-b"}, "download:torbox", "vpn"},
		{NetworkActor{Role: NetworkAudienceTrusted, UserID: "user-b"}, "debrid:realdebrid", "vpn"},
		// Per-user overrides only apply to trusted actors.
		{NetworkActor{Role: NetworkAudiencePublic, UserID: "user-b"}, "download:realdebrid", NetworkClientDirect},
	}
	for _, tc := range cases {
		if got := s.RouteFor(tc.actor, tc.target); got != tc.want {
			t.Errorf("RouteFor(%+v, %q) = %q, want %q", tc.actor, tc.target, got, tc.want)
		}
	}
	if !s.UsesProxy("flow") || !s.UsesProxy("vpn") || s.UsesProxy("unused") {
		t.Fatal("UsesProxy failed to scan role/user scoped routing")
	}

	// client_direct must be rejected outside download targets.
	bad := s
	bad.RoleRouting = map[string]map[string]string{NetworkAudiencePublic: {"debrid:realdebrid": NetworkClientDirect}}
	if bad.Validate() == nil {
		t.Fatal("accepted client_direct on debrid API route")
	}
	bad = s
	bad.RoleRouting = map[string]map[string]string{NetworkAudienceAdmin: {"source:tracker": "warp"}}
	if bad.Validate() == nil {
		t.Fatal("accepted non-scoped target in role_routing")
	}
	bad = s
	bad.RoleRouting = map[string]map[string]string{"unknown": {"download:torbox": "warp"}}
	if bad.Validate() == nil {
		t.Fatal("accepted unknown role in role_routing")
	}
}

func TestStremioRoutingSharesDownloadDefaultsAndKeepsSeparateOverrides(t *testing.T) {
	s := NetworkSettings{
		Revision: 1, Default: "warp",
		Proxies:   []NetworkProxy{{ID: "warp", Name: "WARP", URL: "socks5://warp:40000", Enabled: true}},
		Overrides: map[string]string{"debrid:torbox": NetworkDirect, "download:torbox": "warp"},
	}
	admin := NetworkActor{Role: NetworkAudienceAdmin}
	trusted := NetworkActor{Role: NetworkAudienceTrusted, UserID: "alice"}
	public := NetworkActor{Role: NetworkAudiencePublic, UserID: "alice"}
	s.UserRouting = map[string]map[string]string{"alice": {"debrid:alldebrid": NetworkDirect, "download:torbox": NetworkClientDirect}}
	for _, service := range DebridServices() {
		target := "stremio:" + service
		for _, actor := range []NetworkActor{admin, trusted} {
			want := s.RouteFor(actor, "debrid:"+service)
			if got := s.RouteFor(actor, target); got != want {
				t.Fatalf("%s for %+v = %s, want API route %s", target, actor, got, want)
			}
		}
		if s.RouteFor(public, target) != NetworkClientDirect {
			t.Fatal("public playback should default to direct", service)
		}
		s.Overrides[target] = "warp"
		if s.Validate() != nil || s.RouteFor(trusted, target) != "warp" || s.RouteFor(public, target) != NetworkClientDirect {
			t.Fatal("unexpected baseline for", service)
		}
	}
	const target = "stremio:torbox"
	s.RoleRouting = map[string]map[string]string{NetworkAudienceTrusted: {target: NetworkDirect}, NetworkAudiencePublic: {target: NetworkSystem}}
	s.UserRouting = map[string]map[string]string{"alice": {target: NetworkClientDirect}}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if s.RouteFor(admin, target) != "warp" || s.RouteFor(trusted, target) != NetworkClientDirect || s.RouteFor(public, target) != NetworkSystem || s.RouteFor(NetworkActor{Role: NetworkAudienceTrusted}, target) != NetworkDirect {
		t.Fatal("incorrect playback scope")
	}
	if s.RouteFor(trusted, "download:torbox") != "warp" || s.RouteFor(trusted, "debrid:torbox") != NetworkDirect {
		t.Fatal("playback changed another route")
	}
	s.Overrides["stremio:unknown"] = NetworkDirect
	if s.Validate() == nil {
		t.Fatal("accepted unknown playback service")
	}
}
