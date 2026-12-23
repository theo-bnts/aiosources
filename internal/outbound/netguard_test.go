package outbound

import (
	"context"
	"errors"
	"net"
	"testing"
)

func TestDialPeerResolvedBlocksDisallowedAddresses(t *testing.T) {
	blocked := []net.IPAddr{
		{IP: net.ParseIP("169.254.169.254")},
		{IP: net.ParseIP("100.100.100.200")},
		{IP: net.ParseIP("fd00:ec2::254")},
		{IP: net.ParseIP("fe80::1")},
		{IP: net.ParseIP("0.0.0.0")},
		{IP: net.ParseIP("224.0.0.1")},
		{IP: net.ParseIP("fe80::1"), Zone: "en0"},
	}
	for _, addr := range blocked {
		name := addr.String()
		t.Run("dns/"+name, func(t *testing.T) {
			dialed := false
			_, err := dialPeerResolved(
				context.Background(),
				"tcp",
				"peer.example:443",
				func(context.Context, string) ([]net.IPAddr, error) {
					return []net.IPAddr{addr}, nil
				},
				func(context.Context, string, string) (net.Conn, error) {
					dialed = true
					return nil, errors.New("unexpected dial")
				},
			)
			if !errors.Is(err, ErrDestinationBlocked) || dialed {
				t.Fatalf("expected ErrDestinationBlocked without dialing, got err=%v dialed=%v", err, dialed)
			}
		})
	}

	t.Run("mixed dns records", func(t *testing.T) {
		dialed := false
		_, err := dialPeerResolved(
			context.Background(),
			"tcp",
			"mixed.example:443",
			func(context.Context, string) ([]net.IPAddr, error) {
				return []net.IPAddr{
					{IP: net.ParseIP("93.184.216.34")},
					{IP: net.ParseIP("169.254.169.254")},
				}, nil
			},
			func(context.Context, string, string) (net.Conn, error) {
				dialed = true
				return nil, errors.New("unexpected dial")
			},
		)
		if !errors.Is(err, ErrDestinationBlocked) || dialed {
			t.Fatalf("expected ErrDestinationBlocked without dialing, got err=%v dialed=%v", err, dialed)
		}
	})

	for _, literal := range []string{
		"169.254.169.254:80",
		"[::ffff:169.254.169.254]:443",
		"[fe80::1%en0]:80",
	} {
		t.Run("literal/"+literal, func(t *testing.T) {
			lookedUp := false
			dialed := false
			_, err := dialPeerResolved(
				context.Background(),
				"tcp",
				literal,
				func(context.Context, string) ([]net.IPAddr, error) {
					lookedUp = true
					return nil, errors.New("unexpected lookup")
				},
				func(context.Context, string, string) (net.Conn, error) {
					dialed = true
					return nil, errors.New("unexpected dial")
				},
			)
			if !errors.Is(err, ErrDestinationBlocked) || lookedUp || dialed {
				t.Fatalf("expected ErrDestinationBlocked without lookup or dial, got err=%v lookedUp=%v dialed=%v", err, lookedUp, dialed)
			}
		})
	}
}

func TestDialPeerResolvedPinsValidatedIPs(t *testing.T) {
	cases := []struct {
		name    string
		address string
		ip      string
		want    string
	}{
		{name: "loopback", address: "local.example:9117", ip: "127.0.0.1", want: "127.0.0.1:9117"},
		{name: "lan", address: "nas.example:9117", ip: "192.168.1.10", want: "192.168.1.10:9117"},
		{name: "public", address: "indexer.example:443", ip: "93.184.216.34", want: "93.184.216.34:443"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var dialedAddr string
			c1, c2 := net.Pipe()
			defer c2.Close()
			conn, err := dialPeerResolved(
				context.Background(),
				"tcp",
				tc.address,
				func(context.Context, string) ([]net.IPAddr, error) {
					return []net.IPAddr{{IP: net.ParseIP(tc.ip)}}, nil
				},
				func(_ context.Context, _ string, address string) (net.Conn, error) {
					dialedAddr = address
					return c1, nil
				},
			)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			conn.Close()
			if dialedAddr != tc.want {
				t.Fatalf("dialed %q, want %q", dialedAddr, tc.want)
			}
		})
	}
}

func TestDialPeerResolvedAcceptsLoopbackAddresses(t *testing.T) {
	for _, address := range []string{"localhost:9696", "[::1]:9696", "127.0.0.1:9696"} {
		t.Run(address, func(t *testing.T) {
			errDialed := errors.New("dialed")
			_, err := dialPeerResolved(context.Background(), "tcp", address,
				func(context.Context, string) ([]net.IPAddr, error) {
					return []net.IPAddr{{IP: net.IPv6loopback}, {IP: net.IPv4(127, 0, 0, 1)}}, nil
				},
				func(context.Context, string, string) (net.Conn, error) { return nil, errDialed },
			)
			if !errors.Is(err, errDialed) {
				t.Fatalf("loopback peer was refused: %v", err)
			}
		})
	}
}
