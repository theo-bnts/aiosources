package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const NetworkSystem = "system"
const NetworkDirect = "direct"
const NetworkClientDirect = "client_direct"
const NetworkMediaFlow = "mediaflow"

const (
	NetworkAudienceAdmin   = "admin"
	NetworkAudienceTrusted = "trusted"
	NetworkAudiencePublic  = "public"
)

type NetworkActor struct {
	Role   string
	UserID string
}

func ValidNetworkAudience(role string) bool {
	return role == NetworkAudienceAdmin || role == NetworkAudienceTrusted || role == NetworkAudiencePublic
}

func IsDownloadTarget(target string) bool {
	if target == "downloads" {
		return true
	}
	service, ok := strings.CutPrefix(target, "download:")
	return ok && IsDebridService(service)
}

func IsStremioTarget(target string) bool {
	service, ok := strings.CutPrefix(target, "stremio:")
	return ok && IsDebridService(service)
}

func IsScopedNetworkTarget(target string) bool {
	if IsDownloadTarget(target) || IsStremioTarget(target) {
		return true
	}
	service, ok := strings.CutPrefix(target, "debrid:")
	return ok && IsDebridService(service)
}

var networkID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
var networkSecret = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
var networkTarget = regexp.MustCompile(`^(source|metadata|debrid|download|security):[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

type NetworkProxy struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	URL            string `json:"url"`
	Enabled        bool   `json:"enabled"`
	Type           string `json:"type,omitempty"`
	UsernameRef    string `json:"username_ref,omitempty"`
	PasswordRef    string `json:"password_ref,omitempty"`
	APIPasswordRef string `json:"api_password_ref,omitempty"`
}

func (p NetworkProxy) SupportsTarget(target string) bool {
	if p.Type != NetworkMediaFlow {
		return true
	}
	service, ok := strings.CutPrefix(target, "debrid:")
	return ok && IsDebridService(service)
}

type NetworkSettings struct {
	Revision     int64                        `json:"revision"`
	Default      string                       `json:"default"`
	Proxies      []NetworkProxy               `json:"proxies"`
	Overrides    map[string]string            `json:"overrides"`
	RoleRouting  map[string]map[string]string `json:"role_routing,omitempty"`
	UserRouting  map[string]map[string]string `json:"user_routing,omitempty"`
	Incoming     *IncomingNetwork             `json:"incoming,omitempty"`
	PublicLimits *PublicLimits                `json:"public_limits,omitempty"`
}

func validateScopedRouteEntry(known map[string]NetworkProxy, target, route string) error {
	if route == NetworkClientDirect {
		if !IsDownloadTarget(target) && !IsStremioTarget(target) {
			return NewValidationError("Direct client connections require browser downloads or Stremio playback")
		}
		return nil
	}
	proxy, ok := known[route]
	if !ok {
		return NewValidationError("Each connection override needs a valid target and an existing proxy or direct connection")
	}
	if !proxy.SupportsTarget(target) {
		return NewValidationError("MediaFlow Proxy can relay debrid API requests only")
	}
	return nil
}

func (s NetworkSettings) Validate() error {
	if s.PublicLimits != nil && !s.PublicLimits.Valid() {
		return NewValidationError("Public request limits must be 0 (unlimited), 1 to 100000 per minute, or 1 to 1000 simultaneous requests")
	}
	if s.Incoming != nil {
		if err := s.Incoming.Validate(); err != nil {
			return err
		}
	}
	if s.Revision < 1 || len(s.Proxies) > 32 || len(s.Overrides) > 4096 || len(s.RoleRouting) > 3 || len(s.UserRouting) > 2048 {
		return NewValidationError("Network settings exceed their limits or have an invalid revision")
	}
	known := map[string]NetworkProxy{NetworkSystem: {}, NetworkDirect: {}}
	for _, proxy := range s.Proxies {
		_, duplicate := known[proxy.ID]
		if !networkID.MatchString(proxy.ID) || duplicate || strings.TrimSpace(proxy.Name) == "" || len(proxy.Name) > 160 || strings.ContainsAny(proxy.Name, "\r\n\x00") {
			return NewValidationError("Each proxy needs a unique ID and a display name")
		}
		u, err := url.Parse(proxy.URL)
		if err != nil || len(proxy.URL) > 2048 || strings.TrimSpace(proxy.URL) != proxy.URL || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") || strings.ContainsAny(u.Host, "\\%\r\n\x00") {
			return NewValidationError("Proxy URL must contain only its protocol, hostname and port; use Secrets for credentials")
		}
		switch u.Scheme {
		case "http", "https", "socks5", "socks5h":
		default:
			return NewValidationError("Proxy protocol must be HTTP, HTTPS or SOCKS5")
		}
		if u.Port() != "" {
			port, err := strconv.Atoi(u.Port())
			if err != nil || port < 1 || port > 65535 {
				return NewValidationError("Proxy port must be between 1 and 65535")
			}
		}
		switch proxy.Type {
		case "":
			if proxy.APIPasswordRef != "" {
				return NewValidationError("An API password requires a MediaFlow Proxy profile")
			}
			if (proxy.UsernameRef == "") != (proxy.PasswordRef == "") || (proxy.UsernameRef != "" && (!networkSecret.MatchString(proxy.UsernameRef) || !networkSecret.MatchString(proxy.PasswordRef))) {
				return NewValidationError("Proxy authentication requires both username and password secret references")
			}
		case NetworkMediaFlow:
			if u.Scheme != "http" && u.Scheme != "https" {
				return NewValidationError("MediaFlow Proxy requires an HTTP or HTTPS address")
			}
			if proxy.UsernameRef != "" || proxy.PasswordRef != "" || !networkSecret.MatchString(proxy.APIPasswordRef) {
				return NewValidationError("Select a MediaFlow Proxy API password from Secrets")
			}
		default:
			return NewValidationError("Select a supported proxy type")
		}
		known[proxy.ID] = proxy
	}
	defaultProxy, ok := known[s.Default]
	if !ok {
		return NewValidationError("Select an existing default connection")
	}
	if !defaultProxy.SupportsTarget("") {
		return NewValidationError("Use MediaFlow Proxy for individual debrid services in Routing")
	}
	for target, route := range s.Overrides {
		if !networkTarget.MatchString(target) && !IsStremioTarget(target) && target != "downloads" && target != "notifications" {
			return NewValidationError("Each connection override needs a valid target and an existing proxy or direct connection")
		}
		if err := validateScopedRouteEntry(known, target, route); err != nil {
			return err
		}
	}
	for role, routes := range s.RoleRouting {
		if !ValidNetworkAudience(role) || len(routes) > 64 {
			return NewValidationError("Invalid audience routing scope")
		}
		for target, route := range routes {
			if !IsScopedNetworkTarget(target) {
				return NewValidationError("Audience routing supports debrid services, browser downloads and Stremio playback only")
			}
			if err := validateScopedRouteEntry(known, target, route); err != nil {
				return err
			}
		}
	}
	for userID, routes := range s.UserRouting {
		if !networkID.MatchString(userID) || len(routes) > 64 {
			return NewValidationError("Invalid per-user routing scope")
		}
		for target, route := range routes {
			if !IsScopedNetworkTarget(target) {
				return NewValidationError("Per-user routing supports debrid services, browser downloads and Stremio playback only")
			}
			if err := validateScopedRouteEntry(known, target, route); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s NetworkSettings) Route(target string) string {
	return s.RouteFor(NetworkActor{}, target)
}

func (s NetworkSettings) RouteFor(actor NetworkActor, target string) string {
	var userRoutes map[string]string
	if actor.Role == NetworkAudienceTrusted && actor.UserID != "" {
		userRoutes = s.UserRouting[actor.UserID]
	}
	var roleRoutes map[string]string
	if ValidNetworkAudience(actor.Role) {
		roleRoutes = s.RoleRouting[actor.Role]
	}
	adminRoutes := s.RoleRouting[NetworkAudienceAdmin]

	// Playback and download overrides are independent. Both inherit the
	// audience's API route, except public clients who connect directly.
	service, download := strings.CutPrefix(target, "download:")
	if download || IsStremioTarget(target) {
		if !download {
			service = strings.TrimPrefix(target, "stremio:")
		}
		if actor.Role == NetworkAudiencePublic {
			if route := roleRoutes[target]; route != "" {
				return route
			}
			if download && roleRoutes["downloads"] != "" {
				return roleRoutes["downloads"]
			}
			return NetworkClientDirect
		}
		for _, layer := range []map[string]string{userRoutes, roleRoutes, adminRoutes, s.Overrides} {
			if route := layer[target]; route != "" {
				return route
			}
			if download && layer["downloads"] != "" {
				return layer["downloads"]
			}
		}
		return s.RouteFor(actor, "debrid:"+service)
	}
	if target == "downloads" {
		if actor.Role == NetworkAudiencePublic {
			if route := roleRoutes["downloads"]; route != "" {
				return route
			}
			return NetworkClientDirect
		}
		for _, layer := range []map[string]string{userRoutes, roleRoutes, adminRoutes, s.Overrides} {
			if route := layer["downloads"]; route != "" {
				return route
			}
		}
		return s.Default
	}
	if strings.HasPrefix(target, "debrid:") {
		for _, layer := range []map[string]string{userRoutes, roleRoutes, adminRoutes, s.Overrides} {
			if route := layer[target]; route != "" {
				return route
			}
		}
		return s.Default
	}
	if route := s.Overrides[target]; route != "" {
		return route
	}
	return s.Default
}

func (s NetworkSettings) UsesProxy(id string) bool {
	if s.Default == id {
		return true
	}
	for _, route := range s.Overrides {
		if route == id {
			return true
		}
	}
	for _, routes := range s.RoleRouting {
		for _, route := range routes {
			if route == id {
				return true
			}
		}
	}
	for _, routes := range s.UserRouting {
		for _, route := range routes {
			if route == id {
				return true
			}
		}
	}
	return false
}

type PublicLimits struct {
	SetupPerMinute    int `json:"setup_per_minute"`
	RequestsPerMinute int `json:"requests_per_minute"`
	Concurrent        int `json:"concurrent"`
}

// Zero explicitly disables a limit. An omitted or null value must not turn a
// partially filled settings object into unrestricted public access.
func (l *PublicLimits) UnmarshalJSON(data []byte) error {
	var value struct {
		SetupPerMinute    *int `json:"setup_per_minute"`
		RequestsPerMinute *int `json:"requests_per_minute"`
		Concurrent        *int `json:"concurrent"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	if value.SetupPerMinute == nil || value.RequestsPerMinute == nil || value.Concurrent == nil {
		return errors.New("Set all three public request limits explicitly")
	}
	*l = PublicLimits{SetupPerMinute: *value.SetupPerMinute, RequestsPerMinute: *value.RequestsPerMinute, Concurrent: *value.Concurrent}
	return nil
}

func DefaultPublicLimits() PublicLimits {
	return PublicLimits{SetupPerMinute: 12, RequestsPerMinute: 120, Concurrent: 50}
}

func (l PublicLimits) Valid() bool {
	return l.SetupPerMinute >= 0 && l.SetupPerMinute <= 100000 && l.RequestsPerMinute >= 0 && l.RequestsPerMinute <= 100000 && l.Concurrent >= 0 && l.Concurrent <= 1000
}
