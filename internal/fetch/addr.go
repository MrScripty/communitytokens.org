package fetch

import (
	"errors"
	"net/netip"
	"syscall"
)

// errAddressRefused marks an address the guard will not connect to.
var errAddressRefused = errors.New("fetch: address refused")

// globalUnicast is the one IPv6 range a plugin's request may reach (RFC 4291). Every other IPv6
// address is refused: unspecified, loopback, IPv4-compatible, IPv4-mapped and IPv4-translated,
// NAT64, discard, unique local, site-local, link-local, multicast and unassigned space.
var globalUnicast = netip.MustParsePrefix("2000::/3")

// refused lists every range a plugin's request may not reach inside IPv4 and inside
// globalUnicast: this host, private and shared networks, the 6to4 relay, documentation and
// benchmark ranges, multicast, reserved space, the cloud host service at 168.63.129.16, and the
// IPv6 ranges for protocol assignments, Teredo, benchmarking and ORCHID, documentation and 6to4.
var refused = func() []netip.Prefix {
	var ps []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8",        // this network
		"10.0.0.0/8",       // private
		"100.64.0.0/10",    // carrier NAT
		"127.0.0.0/8",      // loopback
		"168.63.129.16/32", // a cloud's host service
		"169.254.0.0/16",   // link-local, cloud metadata
		"172.16.0.0/12",    // private
		"192.0.0.0/24",     // IETF protocol assignments
		"192.0.2.0/24",     // documentation
		"192.88.99.0/24",   // 6to4 relay anycast
		"192.168.0.0/16",   // private
		"198.18.0.0/15",    // benchmarking
		"198.51.100.0/24",  // documentation
		"203.0.113.0/24",   // documentation
		"224.0.0.0/4",      // multicast
		"240.0.0.0/4",      // reserved and broadcast
		"2001::/23",        // IETF protocol assignments: Teredo, benchmarking, ORCHID
		"2001:db8::/32",    // documentation
		"2002::/16",        // 6to4
		"3fff::/20",        // documentation
	} {
		ps = append(ps, netip.MustParsePrefix(s))
	}
	return ps
}()

// AddrAllowed reports whether a plugin's request may connect to a. An IPv4-mapped address is
// judged by its IPv4 form, and an address with a zone is refused.
func AddrAllowed(a netip.Addr) bool {
	if !a.IsValid() || a.Zone() != "" {
		return false
	}
	a = a.Unmap()
	if a.Is6() && !globalUnicast.Contains(a) {
		return false
	}
	if a.IsUnspecified() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() ||
		a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast() || a.IsMulticast() {
		return false
	}
	for _, p := range refused {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// checkSocket is the dialler's Control function: it checks the address the socket is about to
// connect to, after every name has been resolved.
func checkSocket(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || !AddrAllowed(ap.Addr()) {
		return errAddressRefused
	}
	return nil
}
