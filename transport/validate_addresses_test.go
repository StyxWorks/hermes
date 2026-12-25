package transport

import (
	"context"
	"net"
	"testing"
)

var blockedAddresses = []struct{ name, ip string }{
	{"cloud platform 100.100.100.200", "100.100.100.200"},
	{"cloud platform 192.0.0.192", "192.0.0.192"},
	{"cloud platform 168.63.129.16", "168.63.129.16"},
	{"mapped cloud platform", "::ffff:100.100.100.200"},
	{"NAT64 link-local", "64:ff9b::169.254.169.254"},
	{"NAT64 private 10/8", "64:ff9b::10.0.0.1"},
	{"NAT64 private 192.168/16", "64:ff9b::192.168.1.1"},
	{"NAT64 loopback", "64:ff9b::127.0.0.1"},
	{"NAT64 unspecified", "64:ff9b::"},
	{"NAT64 multicast", "64:ff9b::224.0.0.1"},
	{"NAT64 reserved", "64:ff9b::240.0.0.1"},
	{"NAT64 100.100.100.200", "64:ff9b::100.100.100.200"},
	{"NAT64 192.0.0.192", "64:ff9b::192.0.0.192"},
	{"NAT64 168.63.129.16", "64:ff9b::168.63.129.16"},
	{"6to4 link-local", "2002:a9fe:a9fe::1"},
	{"6to4 private", "2002:0a00:0001::"},
	{"6to4 loopback", "2002:7f00:0001::1"},
	{"6to4 cloud platform", "2002:a83f:8110::1"},
	{"local-use NAT64 with public IPv4", "64:ff9b:1::8.8.8.8"},
	{"local-use NAT64 upper end", "64:ff9b:1:ffff:ffff:ffff:ffff:ffff"},
}

var allowedAddresses = []struct{ name, ip string }{
	{"public IPv4", "8.8.8.8"},
	{"100.64/10 start", "100.64.0.1"},
	{"Tailscale resolver", "100.100.100.100"},
	{"next to 100.100.100.200", "100.100.100.201"},
	{"next to 192.0.0.192", "192.0.0.193"},
	{"next to 168.63.129.16", "168.63.129.17"},
	{"NAT64 public", "64:ff9b::8.8.8.8"},
	{"NAT64 100.64/10", "64:ff9b::100.64.0.1"},
	{"just past NAT64 /96", "64:ff9b::1:a9fe:a9fe"},
	{"6to4 public", "2002:0808:0808::1"},
	{"just past 6to4", "2003:0a00:0001::1"},
}

// resolveTo makes every lookup in one test return ips.
func resolveTo(t *testing.T, ips ...string) {
	t.Helper()
	stubLookup(t, func(context.Context, string) ([]net.IPAddr, error) {
		addrs := make([]net.IPAddr, 0, len(ips))
		for _, ip := range ips {
			addrs = append(addrs, net.IPAddr{IP: net.ParseIP(ip)})
		}
		return addrs, nil
	})
}

// literalURL returns a URL whose host is the IP literal ip.
func literalURL(scheme, ip string) string {
	return scheme + "://" + net.JoinHostPort(ip, "443") + "/hook"
}

func TestDefaultURLValidatorBlockedAddresses(t *testing.T) {
	for _, tt := range blockedAddresses {
		t.Run(tt.name, func(t *testing.T) {
			resolveTo(t, tt.ip)
			for _, allowHTTP := range []bool{false, true} {
				for _, rawURL := range []string{literalURL("https", tt.ip), "https://host.example.test/hook"} {
					if _, err := DefaultURLValidator(rawURL, allowHTTP); err == nil {
						t.Errorf("DefaultURLValidator(%q, %v) for %s = nil error, want rejection", rawURL, allowHTTP, tt.ip)
					}
				}
			}
		})
	}
}

func TestDefaultURLValidatorAllowedAddresses(t *testing.T) {
	for _, tt := range allowedAddresses {
		t.Run(tt.name, func(t *testing.T) {
			resolveTo(t, tt.ip)
			for _, rawURL := range []string{literalURL("https", tt.ip), "https://host.example.test/hook"} {
				if _, err := DefaultURLValidator(rawURL, false); err != nil {
					t.Errorf("DefaultURLValidator(%q) for %s: %v", rawURL, tt.ip, err)
				}
			}
		})
	}
}

// The localhost exception covers real loopback addresses only.
func TestDefaultURLValidatorTranslatedLoopbackWithAllowHTTP(t *testing.T) {
	for _, ip := range []string{"64:ff9b::127.0.0.1", "2002:7f00:0001::1"} {
		resolveTo(t, ip)
		for _, rawURL := range []string{literalURL("http", ip), "http://localhost/hook"} {
			if _, err := DefaultURLValidator(rawURL, true); err == nil {
				t.Errorf("DefaultURLValidator(%q) for %s = nil error, want rejection", rawURL, ip)
			}
		}
	}
}

func TestDefaultURLValidatorOneBlockedResolvedAddress(t *testing.T) {
	resolveTo(t, "64:ff9b::8.8.8.8", "64:ff9b::10.0.0.1")
	if _, err := DefaultURLValidator("https://host.example.test/hook", false); err == nil {
		t.Fatal("DefaultURLValidator = nil error, want rejection")
	}
}

func TestWrapperSendTranslatedAddresses(t *testing.T) {
	tests := []struct {
		ip      string
		blocked bool
	}{
		{"64:ff9b::169.254.169.254", true},
		{"168.63.129.16", true},
		{"64:ff9b::8.8.8.8", false},
	}
	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			resolveTo(t, tt.ip)
			requests := 0
			w := NewWrapper(countingClient(&requests, okResponse), WithRetryPolicy(RetryPolicy{MaxAttempts: 1}))

			err := send(context.Background(), w, "https://host.example.test/hook")

			want := 1
			if tt.blocked {
				want = 0
			}
			if (err != nil) != tt.blocked || requests != want {
				t.Fatalf("err = %v, requests = %d; blocked = %v", err, requests, tt.blocked)
			}
		})
	}
}
