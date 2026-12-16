package fetch

import (
	"errors"
	"net/netip"
	"syscall"
)

// errAddressRefused marks an address the guard will not connect to.
var errAddressRefused = errors.New("fetch: address refused")

// refused lists every range a plugin's request may not reach: this host, private and shared
// networks, documentation and benchmark ranges, multicast, reserved space, and the IPv6 ranges
// that carry an IPv4 address inside them (IPv4-compatible, NAT64, 6to4, Teredo).
var refused = func() []netip.Prefix {
	var ps []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8",       // this network
		"10.0.0.0/8",      // private
		"100.64.0.0/10",   // carrier NAT
		"127.0.0.0/8",     // loopback
		"169.254.0.0/16",  // link-local, cloud metadata
		"172.16.0.0/12",   // private
		"192.0.0.0/24",    // IETF protocol assignments
		"192.0.2.0/24",    // documentation
		"192.168.0.0/16",  // private
		"198.18.0.0/15",   // benchmarking
		"198.51.100.0/24", // documentation
		"203.0.113.0/24",  // documentation
		"224.0.0.0/4",     // multicast
		"240.0.0.0/4",     // reserved and broadcast
		"::/96",           // unspecified, loopback and IPv4-compatible
		"64:ff9b::/96",    // NAT64
		"64:ff9b:1::/48",  // local NAT64
		"100::/64",        // discard
		"2001::/32",       // Teredo
		"2001:db8::/32",   // documentation
		"2002::/16",       // 6to4
		"fc00::/7",        // unique local
		"fe80::/10",       // link-local
		"ff00::/8",        // multicast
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
