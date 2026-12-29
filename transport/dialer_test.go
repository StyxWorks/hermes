package transport_test

import (
	"cmp"
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/styxworks/hermes/transport"
)

func TestNewDialer_Control(t *testing.T) {
	// everything covers every address of both families.
	everything := []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0")}
	lan := []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24"), netip.MustParsePrefix("fd00:1::/64")}
	linkLocal := []netip.Prefix{netip.MustParsePrefix("fe80::/10")}
	loopback := []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}

	tests := []struct {
		name    string
		address string
		allow   []netip.Prefix
		want    bool
		network string // empty means tcp
	}{
		{"public v4", "93.184.216.34:443", nil, true, ""},
		{"public v6", "[2606:2800:220:1::1]:443", nil, true, ""},
		{"tailscale range", "100.64.0.1:443", nil, true, ""},
		{"private 10", "10.1.2.3:1883", nil, false, ""},
		{"private 172", "172.16.0.1:1883", nil, false, ""},
		{"private 192", "192.168.1.5:1883", nil, false, ""},
		{"unique local v6", "[fd00:1::5]:1883", nil, false, ""},
		{"loopback v4", "127.0.0.1:1883", nil, false, ""},
		{"loopback v6", "[::1]:1883", nil, false, ""},
		{"link-local v4", "169.254.1.1:80", nil, false, ""},
		{"link-local v6", "[fe80::1]:80", nil, false, ""},
		{"reserved", "240.0.0.1:80", nil, false, ""},
		{"broadcast", "255.255.255.255:80", nil, false, ""},
		{"cloud metadata", "169.254.169.254:80", nil, false, ""},
		{"alibaba metadata", "100.100.100.200:80", nil, false, ""},
		{"azure platform", "168.63.129.16:80", nil, false, ""},
		{"mapped public", "[::ffff:93.184.216.34]:443", nil, true, ""},
		{"mapped private", "[::ffff:10.0.0.1]:443", nil, false, ""},
		{"mapped loopback", "[::ffff:127.0.0.1]:443", nil, false, ""},
		{"nat64 public", "[64:ff9b::5db8:d822]:443", nil, true, ""},
		{"nat64 private", "[64:ff9b::a00:1]:443", nil, false, ""},
		{"nat64 loopback", "[64:ff9b::7f00:1]:443", nil, false, ""},
		{"nat64 local-use", "[64:ff9b:1::5db8:d822]:443", nil, false, ""},
		{"6to4 public", "[2002:5db8:d822::1]:443", nil, true, ""},
		{"6to4 private", "[2002:c0a8:101::1]:443", nil, false, ""},
		{"zoned link-local", "[fe80::1%eth0]:80", nil, false, ""},
		{"unspecified v4", "0.0.0.0:80", nil, false, ""},
		{"unspecified v6", "[::]:80", nil, false, ""},
		{"multicast v4", "224.0.0.1:80", nil, false, ""},
		{"multicast v6", "[ff02::1]:80", nil, false, ""},

		{"allowed lan", "192.168.1.5:1883", lan, true, ""},
		{"allowed lan any port", "192.168.1.5:22", lan, true, ""},
		{"allowed unique local", "[fd00:1::5]:1883", lan, true, ""},
		{"outside allowed lan", "192.168.2.5:1883", lan, false, ""},
		{"public with allow", "93.184.216.34:443", lan, true, ""},
		{"allowed mapped", "[::ffff:192.168.1.5]:1883", lan, true, ""},
		{"allowed zoned", "[fe80::1%eth0]:80", linkLocal, true, ""},
		{"allowed loopback", "127.0.0.1:1883", loopback, true, ""},
		{"allowed metadata", "169.254.169.254:80", everything, true, ""},
		{"allowed unspecified v4", "0.0.0.0:80", everything, false, ""},
		{"allowed unspecified v6", "[::]:80", everything, false, ""},
		{"allowed mapped unspecified", "[::ffff:0.0.0.0]:80", everything, false, ""},
		{"allowed multicast v4", "224.0.0.1:80", everything, false, ""},
		{"allowed multicast v6", "[ff02::1]:80", everything, false, ""},
		{"allowed mapped multicast", "[::ffff:224.0.0.1]:80", everything, false, ""},

		{"host name", "localhost:80", everything, false, ""},
		{"no port", "93.184.216.34", everything, false, ""},
		{"empty", "", everything, false, ""},
		{"empty host", ":1883", everything, false, ""},

		{"tcp4", "93.184.216.34:443", nil, true, "tcp4"},
		{"tcp6", "[2606:2800:220:1::1]:443", nil, true, "tcp6"},
		{"udp", "93.184.216.34:514", nil, true, "udp"},
		{"udp4", "93.184.216.34:514", nil, true, "udp4"},
		{"udp6", "[2606:2800:220:1::1]:514", nil, true, "udp6"},
		{"unix", "93.184.216.34:80", everything, false, "unix"},
		{"unixgram", "93.184.216.34:80", everything, false, "unixgram"},
		{"unixpacket", "93.184.216.34:80", everything, false, "unixpacket"},
		{"raw ip", "93.184.216.34:80", everything, false, "ip4:icmp"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			network := cmp.Or(tt.network, "tcp")
			err := transport.NewDialer(tt.allow...).ControlContext(context.Background(), network, tt.address, nil)
			if tt.want && err != nil {
				t.Errorf("%s refused: %v", tt.address, err)
			}
			if !tt.want && !errors.Is(err, transport.ErrAddressNotAllowed) {
				t.Errorf("%s: got %v, want ErrAddressNotAllowed", tt.address, err)
			}
		})
	}
}

func TestNewDialer_CopiesAllow(t *testing.T) {
	allow := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	d := transport.NewDialer(allow...)
	allow[0] = netip.MustParsePrefix("192.168.0.0/16")

	if err := d.ControlContext(context.Background(), "tcp", "10.0.0.1:80", nil); err != nil {
		t.Errorf("originally allowed address refused: %v", err)
	}
	err := d.ControlContext(context.Background(), "tcp", "192.168.0.1:80", nil)
	if !errors.Is(err, transport.ErrAddressNotAllowed) {
		t.Errorf("got %v, want ErrAddressNotAllowed", err)
	}
}

func TestNewDialer_Dial(t *testing.T) {
	// Connections wait in the backlog, so nothing has to accept them.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("split address: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	for _, host := range []string{"127.0.0.1", "localhost"} {
		conn, err := transport.NewDialer().DialContext(ctx, "tcp", net.JoinHostPort(host, port))
		if err == nil {
			_ = conn.Close()
		}
		if !errors.Is(err, transport.ErrAddressNotAllowed) {
			t.Errorf("%s: got %v, want ErrAddressNotAllowed", host, err)
		}
	}

	d := transport.NewDialer(netip.MustParsePrefix("127.0.0.0/8"))
	conn, err := d.DialContext(ctx, "tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("allowed dial: %v", err)
	}
	_ = conn.Close()
}
