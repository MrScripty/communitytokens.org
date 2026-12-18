package fetch

import (
	"errors"
	"net/netip"
	"testing"
)

// refusedRanges is the test's own copy of the ranges AddrAllowed refuses, written from the plan.
var refusedRanges = []string{
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
	"192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24",
	"203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4", "168.63.129.16/32",
	"::/96", "::1/128", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32",
	"2002::/16", "3fff::/20", "fc00::/7", "fe80::/10", "ff00::/8",
}

// unicastRange is the test's copy of the one IPv6 range a request may reach, less the refused ranges inside it.
var unicastRange = netip.MustParsePrefix("2000::/3")

func lastAddr(p netip.Prefix) netip.Addr {
	a := p.Masked().Addr().AsSlice()
	for i := p.Bits(); i < len(a)*8; i++ {
		a[i/8] |= 0x80 >> (i % 8)
	}
	last, _ := netip.AddrFromSlice(a)
	return last
}

func inRefused(t *testing.T, a netip.Addr) bool {
	t.Helper()
	if a.Is6() && !unicastRange.Contains(a) {
		return true
	}
	for _, s := range refusedRanges {
		if netip.MustParsePrefix(s).Contains(a) {
			return true
		}
	}
	return false
}

func TestAddrAllowed(t *testing.T) {
	for _, s := range refusedRanges {
		p := netip.MustParsePrefix(s)
		first, last := p.Masked().Addr(), lastAddr(p)
		for _, a := range []netip.Addr{first, last} {
			if AddrAllowed(a) {
				t.Errorf("%s: %s allowed, want refused", s, a)
			}
		}
		for _, n := range []netip.Addr{first.Prev(), last.Next()} {
			if !n.IsValid() || inRefused(t, n) {
				continue // the edge of the address space, or a neighbour inside another refused range
			}
			if !AddrAllowed(n) {
				t.Errorf("%s: neighbour %s refused, want allowed", s, n)
			}
		}
	}
	// Addresses an earlier range list let through, and the edges of 2000::/3.
	for _, s := range []string{
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "64:ff9b::7f00:1", "::", "255.255.255.255", "fe80::1%en0",
		"fec0::1", "2001:2::1", "2001:10::1", "2001:20::1", "3fff::1", "5f00::1", "::ffff:0:127.0.0.1",
		"192.88.99.1", "168.63.129.16", "1fff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", "4000::",
		"2001:1ff:ffff:ffff:ffff:ffff:ffff:ffff", "3fff:fff::1",
	} {
		if AddrAllowed(netip.MustParseAddr(s)) {
			t.Errorf("%s allowed, want refused", s)
		}
	}
	for _, s := range []string{
		"93.184.216.34", "2606:4700::1111", "::ffff:93.184.216.34", "8.8.8.8", "1.1.1.1",
		"2000::1", "2001:200::1", "2c0f:f248::1", "3ffe:ffff::1", "3fff:1000::1", "168.63.129.15", "168.63.129.17",
	} {
		if !AddrAllowed(netip.MustParseAddr(s)) {
			t.Errorf("%s refused, want allowed", s)
		}
	}
	if AddrAllowed(netip.Addr{}) {
		t.Error("the zero Addr allowed, want refused")
	}
}

func TestDialControlChecksAgain(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:443", "[::1]:443", "[::ffff:127.0.0.1]:443", "10.1.2.3:443", "not-an-address"} {
		if err := checkSocket("tcp", addr, nil); !errors.Is(err, errAddressRefused) {
			t.Errorf("checkSocket(%q) = %v, want errAddressRefused", addr, err)
		}
	}
	for _, addr := range []string{"93.184.216.34:443", "[2606:4700::1111]:443"} {
		if err := checkSocket("tcp", addr, nil); err != nil {
			t.Errorf("checkSocket(%q) = %v, want nil", addr, err)
		}
	}
}
