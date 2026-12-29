package transport

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"syscall"
)

// ErrAddressNotAllowed is returned (wrapped) by a dialer from NewDialer that
// refuses an address.
var ErrAddressNotAllowed = errors.New("destination address is not allowed")

// NewDialer returns a dialer that connects only to public addresses, judged
// like DefaultURLValidator judges them, plus the addresses in allow. It dials
// TCP and UDP only: any other network, Unix sockets included, is refused. The
// check runs on each resolved address just before it is connected to, so a DNS
// answer that changes cannot get past it. A refused address does not end the
// dial: the other resolved addresses are still tried. When the dial fails, the
// error of the first one tried is returned, so a refused first address reports
// ErrAddressNotAllowed even if a later one failed for another reason.
//
// Unspecified and multicast addresses are refused even if allow covers them,
// and loopback is refused unless allow covers it, even for localhost. A prefix
// in allow is trusted in full, every port of it, link-local and cloud metadata
// addresses included. An IPv4-mapped prefix never matches: write it in IPv4
// form. An IPv4 prefix does not cover the NAT64 or 6to4 forms of its
// addresses, while an IPv6 prefix covering such a form allows it without
// judging the IPv4 address it carries.
//
// No Timeout is set; the caller may set it and Resolver. The check is in
// ControlContext: replacing or clearing it removes the check, and Control is
// ignored while ControlContext is set.
func NewDialer(allow ...netip.Prefix) *net.Dialer {
	allow = slices.Clone(allow)
	return &net.Dialer{
		ControlContext: func(_ context.Context, network, address string, _ syscall.RawConn) error {
			if !isDialNetwork(network) || !isDialAllowed(address, allow) {
				return ErrAddressNotAllowed
			}
			return nil
		},
	}
}

// isDialNetwork reports whether network, as ControlContext receives it, is TCP
// or UDP. For any other, the address need not be an IP address and port.
func isDialNetwork(network string) bool {
	switch network {
	case "tcp", "tcp4", "tcp6", "udp", "udp4", "udp6":
		return true
	}
	return false
}

// isDialAllowed reports whether a dialer from NewDialer may connect to address,
// an IP address and port. Anything it cannot parse is refused.
func isDialAllowed(address string, allow []netip.Prefix) bool {
	addrPort, err := netip.ParseAddrPort(address)
	if err != nil {
		return false
	}
	// A prefix never contains a zoned address.
	ip := addrPort.Addr().WithZone("").Unmap()
	if ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	if slices.ContainsFunc(allow, func(p netip.Prefix) bool { return p.Contains(ip) }) {
		return true
	}
	// isPrivateIP covers loopback.
	return !isPrivateIP(ip.AsSlice())
}
