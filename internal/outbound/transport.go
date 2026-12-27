// Package outbound routes application HTTP connections through administrator
// selected proxies and API relays.
package outbound

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sync"

	"github.com/theo-bnts/aiosources/internal/model"
)

var ErrUnavailable = errors.New("Proxy connection unavailable. Check Network settings")
var ErrSettings = errors.New("Network settings could not be loaded")

type DialFunc func(context.Context, string, string) (net.Conn, error)
type dialKey struct{}
type targetKey struct{}
type actorKey struct{}

// Dial preserves caller-owned address checks: protected callers resolve and pin
// their destination before invoking it. The proxy receives that validated IP.
func Dial(ctx context.Context, network, address string, direct DialFunc) (net.Conn, error) {
	if selected, ok := ctx.Value(dialKey{}).(DialFunc); ok {
		return selected(ctx, network, address)
	}
	return direct(ctx, network, address)
}

func WithTarget(ctx context.Context, target string) context.Context {
	return context.WithValue(ctx, targetKey{}, target)
}

func WithActor(ctx context.Context, actor model.NetworkActor) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

func ActorFrom(ctx context.Context) model.NetworkActor {
	if actor, ok := ctx.Value(actorKey{}).(model.NetworkActor); ok {
		return actor
	}
	return model.NetworkActor{}
}

func HTTPTransport() *http.Transport {
	return routedTransport(http.DefaultTransport.(*http.Transport).DialContext)
}

// PeerTransport serves addresses chosen by the administrator. Direct
// connections apply the destination policy of sources.
func PeerTransport() *http.Transport {
	return routedTransport(DialPeer)
}

func routedTransport(direct DialFunc) *http.Transport {
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		return Dial(ctx, network, address, direct)
	}
	return base
}

type Router struct {
	Settings func(context.Context) (model.NetworkSettings, error)
	Secrets  model.SecretResolver
}

// Transport retains each caller's HTTP limits and destination guards. Callers
// with a custom dialer must use Dial after performing their address validation.
func (r *Router) Transport(target string, base *http.Transport) *Transport {
	return &Transport{router: r, target: target, base: base, transports: make(map[[32]byte]*http.Transport)}
}

type Transport struct {
	router     *Router
	target     string
	base       *http.Transport
	mu         sync.Mutex
	revision   int64
	transports map[[32]byte]*http.Transport
}

func (t *Transport) RoundTrip(request *http.Request) (*http.Response, error) {
	closeBody := true
	defer func() {
		if closeBody && request.Body != nil {
			_ = request.Body.Close()
		}
	}()
	ctx := request.Context()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if t.router == nil || t.router.Settings == nil {
		return nil, ErrSettings
	}
	settings, err := t.router.Settings(ctx)
	if err != nil || settings.Validate() != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrSettings
	}
	target := t.target
	if value, ok := ctx.Value(targetKey{}).(string); ok && value != "" {
		target = value
	}
	route := settings.RouteFor(ActorFrom(ctx), target)
	if route == model.NetworkClientDirect {
		return nil, ErrUnavailable
	}
	var selected DialFunc
	var relay *url.URL
	var relayPassword string
	identity := route
	// Clients that check the destination address have no native Proxy function.
	// On the System route, tunnel to the IP checked by their dialer. Letting
	// net/http proxy by hostname would bypass that destination check.
	if route == model.NetworkSystem && t.base.Proxy == nil {
		endpoint, err := http.ProxyFromEnvironment(request)
		if err != nil {
			return nil, ErrUnavailable
		}
		if endpoint != nil {
			switch endpoint.Scheme {
			case "http", "https", "socks5", "socks5h":
			default:
				return nil, ErrUnavailable
			}
			password, _ := endpoint.User.Password()
			selected, err = proxyDialer(endpoint, endpoint.User.Username(), password)
			if err != nil {
				return nil, ErrUnavailable
			}
			identity += "\x00" + endpoint.String()
		}
	}
	if route != model.NetworkSystem && route != model.NetworkDirect {
		var profile *model.NetworkProxy
		for i := range settings.Proxies {
			if settings.Proxies[i].ID == route {
				profile = &settings.Proxies[i]
				break
			}
		}
		if profile == nil || !profile.Enabled || !profile.SupportsTarget(target) {
			return nil, ErrUnavailable
		}
		u, _ := url.Parse(profile.URL) // The complete saved object was validated above.
		username, password := "", ""
		passwordRef := profile.PasswordRef
		if profile.Type == model.NetworkMediaFlow {
			passwordRef = profile.APIPasswordRef
		}
		if passwordRef != "" {
			if t.router.Secrets == nil {
				return nil, ErrUnavailable
			}
			password, err = t.router.Secrets(ctx, passwordRef)
			if err == nil && profile.UsernameRef != "" {
				username, err = t.router.Secrets(ctx, profile.UsernameRef)
			}
			if err != nil || password == "" || (profile.UsernameRef != "" && username == "") {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, ErrUnavailable
			}
		}
		if profile.Type == model.NetworkMediaFlow {
			relay, relayPassword = u, password
		} else {
			selected, err = proxyDialer(u, username, password)
			if err != nil {
				return nil, ErrUnavailable
			}
		}
		// Distinct credentials never share authenticated proxy connections.
		identity = fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%s", route, profile.Type, profile.URL, username, password)
	}
	key := sha256.Sum256([]byte(identity))
	var stale []*http.Transport
	t.mu.Lock()
	if t.revision != settings.Revision || len(t.transports) > 32 {
		stale = make([]*http.Transport, 0, len(t.transports))
		for _, transport := range t.transports {
			stale = append(stale, transport)
		}
		clear(t.transports)
		t.revision = settings.Revision
	}
	transport := t.transports[key]
	if transport == nil {
		transport = t.base.Clone()
		if route != model.NetworkSystem {
			transport.Proxy = nil
		}
		t.transports[key] = transport
	}
	t.mu.Unlock()
	for _, old := range stale {
		old.CloseIdleConnections()
	}
	if relay != nil {
		closeBody = false
		return mediaFlowRoundTrip(transport, request, relay, relayPassword)
	}
	if selected != nil {
		request = request.Clone(context.WithValue(ctx, dialKey{}, selected))
	}
	closeBody = false
	return transport.RoundTrip(request)
}

func (t *Transport) CloseIdleConnections() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, transport := range t.transports {
		transport.CloseIdleConnections()
	}
	t.base.CloseIdleConnections()
}
