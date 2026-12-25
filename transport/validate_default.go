package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	neturl "net/url"
	"strings"
)

// privateCIDRs enumerates private, loopback, link-local, and other reserved
// IP ranges that DefaultURLValidator refuses to dispatch to. This
// intentionally duplicates only the *public, standardized* CIDR ranges
// (RFC 1918, RFC 3927, RFC 4193, IANA-reserved blocks) — no host-specific
// business logic — so this module is immediately useful standalone without
// forcing every consumer to write SSRF logic from scratch. Production hosts
// with their own SSRF infrastructure should override this via
// WithURLValidator rather than relying on this default.
var privateCIDRs = []string{
	// IPv4 Private Networks (RFC 1918)
	"10.0.0.0/8",
	"172.16.0.0/12",
	"192.168.0.0/16",

	// IPv4 Link-Local (RFC 3927) — includes cloud metadata endpoints
	// (e.g. 169.254.169.254) reachable from within a cloud VM.
	"169.254.0.0/16",

	// IPv4 Loopback
	"127.0.0.0/8",

	// IPv4 Reserved ranges
	"0.0.0.0/8",          // "This network"
	"240.0.0.0/4",        // Reserved for future use
	"255.255.255.255/32", // Broadcast

	// Cloud platform endpoints outside the ranges above. Only these addresses:
	// the rest of 100.64.0.0/10 is left open, as Tailscale uses it.
	"100.100.100.200/32", // Alibaba Cloud metadata
	"192.0.0.192/32",     // Oracle Cloud metadata
	"168.63.129.16/32",   // Azure platform

	// IPv6 Loopback
	"::1/128",

	// IPv6 Unique Local Addresses (RFC 4193)
	"fc00::/7",

	// IPv6 Link-Local
	"fe80::/10",

	// NAT64 local-use prefix (RFC 8215). Blocked whole: where the IPv4 address
	// sits depends on the operator's prefix length.
	"64:ff9b:1::/48",
}

// Prefixes whose addresses carry an IPv4 address at a fixed position. They are
// not blocked outright: with DNS64, public hosts resolve into the NAT64 one.
var (
	nat64Block = mustParseCIDRs([]string{"64:ff9b::/96"})[0] // RFC 6052
	sixToFour  = mustParseCIDRs([]string{"2002::/16"})[0]    // RFC 3056
)

// embeddedIPv4 returns the IPv4 address carried by a NAT64 or 6to4 address, or
// nil if ip is neither.
func embeddedIPv4(ip net.IP) net.IP {
	switch {
	case nat64Block.Contains(ip):
		return ip[12:16]
	case sixToFour.Contains(ip):
		return ip[2:6]
	}
	return nil
}

var privateBlocks = mustParseCIDRs(privateCIDRs)

func mustParseCIDRs(cidrs []string) []*net.IPNet {
	blocks := make([]*net.IPNet, 0, len(cidrs))
	for _, cidr := range cidrs {
		_, block, err := net.ParseCIDR(cidr)
		if err != nil {
			// privateCIDRs is a fixed, compile-time-known list; a parse
			// failure here means the literal itself is wrong.
			panic(fmt.Sprintf("transport: invalid built-in CIDR %q: %v", cidr, err))
		}
		blocks = append(blocks, block)
	}
	return blocks
}

// isPrivateIP reports whether ip falls in a private, loopback, link-local,
// or other reserved range that DefaultURLValidator blocks. A NAT64 or 6to4
// address is judged by the IPv4 address it carries.
func isPrivateIP(ip net.IP) bool {
	if ip == nil {
		return true
	}

	// Normalize IPv4-mapped IPv6 addresses (::ffff:x.x.x.x) so they're
	// checked against the IPv4 ranges above.
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	} else if ip4 := embeddedIPv4(ip); ip4 != nil {
		// Loopback stays blocked here: isAllowedIP's localhost exception only
		// applies to real loopback addresses.
		return isPrivateIP(ip4)
	}

	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}

	for _, block := range privateBlocks {
		if block.Contains(ip) {
			return true
		}
	}

	return false
}

func isLocalDestinationHost(host string) bool {
	trimmed := strings.TrimSpace(host)
	if strings.EqualFold(trimmed, "localhost") {
		return true
	}
	parsedIP := net.ParseIP(trimmed)
	return parsedIP != nil && parsedIP.IsLoopback()
}

// DefaultURLValidator is a conservative, self-contained SSRF-safe
// URLValidator with zero dependencies beyond the standard library:
//
//   - Only https:// destinations are allowed unless allowHTTP is true.
//   - When allowHTTP is true, plain http:// is allowed, and loopback
//     destinations are allowed only when the hostname is "localhost" or a
//     loopback IP literal.
//   - IP-literal hosts are rejected if they are private (RFC 1918, IPv6
//     ULA), loopback, link-local, multicast, unspecified, in 0.0.0.0/8 or
//     240.0.0.0/4, in the NAT64 local-use prefix 64:ff9b:1::/48, or one of
//     the cloud platform addresses 100.100.100.200, 192.0.0.192 and
//     168.63.129.16. The rest of 100.64.0.0/10 is allowed.
//   - A NAT64 (64:ff9b::/96) or 6to4 (2002::/16) address is judged by the
//     IPv4 address it carries. Loopback in either form is rejected even with
//     allowHTTP. Other NAT64 prefixes are not recognized.
//   - Hostnames are resolved via DNS and every resolved address must pass
//     the same checks.
//   - URLs carrying userinfo are rejected (kept in the Wrapper itself as a
//     defense-in-depth generic check, but rejecting it here too costs
//     nothing and keeps this validator usable standalone).
//
// This is a reasonable, immediately-usable default — not a substitute for
// a host application's own SSRF infrastructure (DNS-rebinding protection at
// dial time, redirect-time re-resolution, etc). Production hosts should
// supply their own URLValidator via WithURLValidator.
//
// Its errors never quote the whole URL. A URL that cannot be parsed reads only
// "invalid destination URL" and wraps nothing.
//
// It takes no context, so nothing cancels its DNS lookup. A Wrapper built
// without a URLValidator uses the same checks with the context passed to Send
// bounding the lookup. Passing DefaultURLValidator to WithURLValidator, or
// wrapping it in another validator, loses that; omit the option to keep it.
func DefaultURLValidator(rawURL string, allowHTTP bool) (string, error) {
	return validateDefaultURL(context.Background(), rawURL, allowHTTP)
}

// lookupIPAddr resolves a host name. It reads net.DefaultResolver at call
// time, so a host that replaces that resolver validates with the one it dials
// with. It is a variable for tests.
var lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}

// validateDefaultURL is DefaultURLValidator with a context that bounds the DNS
// lookup. A host name is not looked up once ctx has ended, and a lookup that
// ctx interrupts returns ctx.Err() itself.
func validateDefaultURL(ctx context.Context, rawURL string, allowHTTP bool) (string, error) {
	parsed, err := neturl.Parse(rawURL)
	if err != nil {
		// The parse error quotes rawURL, which may carry secrets.
		return "", fmt.Errorf("invalid destination URL")
	}

	switch strings.ToLower(parsed.Scheme) {
	case "https":
		// always allowed
	case "http":
		if !allowHTTP {
			return "", fmt.Errorf("plain HTTP destinations are not allowed")
		}
	default:
		return "", fmt.Errorf("unsupported destination scheme %q", parsed.Scheme)
	}

	if parsed.User != nil {
		return "", fmt.Errorf("destination URL must not contain credentials")
	}

	hostname := strings.TrimSpace(parsed.Hostname())
	if hostname == "" {
		return "", fmt.Errorf("destination URL is missing a hostname")
	}

	if parsedIP := net.ParseIP(hostname); parsedIP != nil {
		if !isAllowedIP(hostname, parsedIP, allowHTTP) {
			return "", fmt.Errorf("destination IP %q is not allowed", hostname)
		}
		return rawURL, nil
	}

	// A fast resolver must not win a race against an ended context.
	if err := ctx.Err(); err != nil {
		return "", err
	}
	addrs, lookupErr := lookupIPAddr(ctx, hostname)
	// The lookup error names the host, so report the context error instead.
	if ctxErr := ctx.Err(); lookupErr != nil && ctxErr != nil && errors.Is(lookupErr, ctxErr) {
		return "", ctxErr
	}
	if lookupErr != nil || len(addrs) == 0 {
		return "", fmt.Errorf("could not resolve destination hostname %q", hostname)
	}

	for _, addr := range addrs {
		if !isAllowedIP(hostname, addr.IP, allowHTTP) {
			return "", fmt.Errorf("destination hostname %q resolves to a disallowed address", hostname)
		}
	}

	return rawURL, nil
}

func isAllowedIP(hostname string, ip net.IP, allowHTTP bool) bool {
	if ip == nil {
		return false
	}

	if ip.IsLoopback() {
		return allowHTTP && isLocalDestinationHost(hostname)
	}

	return !isPrivateIP(ip)
}
