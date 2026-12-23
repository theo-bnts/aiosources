package outbound

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"time"
)

var (
	peerBlockedAddrs = []netip.Addr{
		netip.AddrFrom4([4]byte{255, 255, 255, 255}),
		netip.AddrFrom4([4]byte{100, 100, 100, 200}),
		netip.MustParseAddr("fd00:ec2::254"),
	}
	peerBlockedPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("::/96"),
		netip.MustParsePrefix("100::/64"),
		netip.MustParsePrefix("2001::/32"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("64:ff9b::/96"),
		netip.MustParsePrefix("64:ff9b:1::/48"),
	}
	publicBlockedPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("::/96"),
		netip.MustParsePrefix("100::/64"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2001::/32"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("64:ff9b::/96"),
		netip.MustParsePrefix("64:ff9b:1::/48"),
	}
)

// AllowPeerIP validates a destination IP for peer-to-peer remote catalog sync.
// Private LAN and loopback peers are intentionally permitted while metadata,
// link-local, multicast and reserved translation ranges are blocked.
func AllowPeerIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return false
	}
	// The blocked ::/96 range also contains ::1, one of the addresses of localhost.
	if addr.IsLoopback() {
		return true
	}
	for _, blocked := range peerBlockedAddrs {
		if addr == blocked {
			return false
		}
	}
	for _, prefix := range peerBlockedPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

// ErrDestinationBlocked indicates a literal or resolved IP destination is
// forbidden by outbound network policy (cloud metadata, link-local,
// multicast, unspecified, or reserved translation addresses).
var ErrDestinationBlocked = errors.New("destination address is not permitted")

// DialPeer resolves address, verifies every resolved IP with AllowPeerIP,
// and dials only a validated IP directly.
func DialPeer(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return DialPeerWith(ctx, network, address, dialer.DialContext)
}

// DialPeerWith resolves address, verifies every resolved IP with AllowPeerIP,
// and passes only validated IP literals to dial so DNS rebinding cannot bypass
// the destination policy.
func DialPeerWith(ctx context.Context, network, address string, dial DialFunc) (net.Conn, error) {
	return dialPeerResolved(ctx, network, address, net.DefaultResolver.LookupIPAddr, dial)
}

func dialPeerResolved(
	ctx context.Context,
	network, address string,
	lookup func(context.Context, string) ([]net.IPAddr, error),
	dial DialFunc,
) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, errors.New("invalid destination address")
	}
	if parsed, err := netip.ParseAddr(host); err == nil {
		if parsed.Zone() != "" || !AllowPeerIP(parsed.AsSlice()) {
			return nil, ErrDestinationBlocked
		}
		return dial(ctx, network, net.JoinHostPort(parsed.Unmap().String(), port))
	}
	addresses, err := lookup(ctx, host)
	if err != nil || len(addresses) == 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, err
		}
		return nil, errors.New("destination could not be resolved")
	}
	validated := make([]string, 0, len(addresses))
	for _, addr := range addresses {
		parsed, ok := netip.AddrFromSlice(addr.IP)
		if addr.Zone != "" || !ok || !AllowPeerIP(addr.IP) {
			return nil, ErrDestinationBlocked
		}
		validated = append(validated, parsed.Unmap().String())
	}
	var lastErr error
	for _, ip := range validated {
		conn, err := dial(ctx, network, net.JoinHostPort(ip, port))
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("destination connection failed")
}

// AllowPublicIP strictly requires a globally routable unicast IP, rejecting
// loopback, RFC1918/ULA private ranges, link-local, CGNAT, documentation and
// translation prefixes.
func AllowPublicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, prefix := range publicBlockedPrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}
