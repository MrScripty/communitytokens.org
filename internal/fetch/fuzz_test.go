package fetch

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
)

// FuzzFetchRequest feeds arbitrary request bytes and DNS answers to Fetch. It must not panic, and
// the recording dial seam must see only addresses AddrAllowed passes, for a host on the manifest.
func FuzzFetchRequest(f *testing.F) {
	f.Add([]byte(`{"method":"GET","url":"https://api.test.example/"}`), []byte{93, 184, 216, 34})
	f.Add([]byte(`{"method":"POST","url":"https://api.test.example:443/x?y#z","body":"aGk="}`), []byte{127, 0, 0, 1})
	f.Add([]byte(`{"method":"GET","url":"https://API.test.example./"}`), []byte{10, 0, 0, 1, 93, 184, 216, 34})
	f.Add([]byte(`{"method":"GET","url":"https://u@api.test.example/","headers":{"Accept":"x"}}`), []byte{})
	f.Add([]byte(`{"method":"GET","url":"https://api.test.example/"}`), []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 127, 0, 0, 1, 0})
	f.Add([]byte(`{"method":"GET","url":"https://other.example/"}`), []byte{8, 8, 8, 8})
	m := testManifest()
	f.Fuzz(func(t *testing.T, req, dns []byte) {
		addrs := addrsFrom(dns)
		var mu sync.Mutex
		var resolvedHost string
		g := mustNew(t, m, map[string]string{"API_KEY": testSecret})
		g.resolve = func(_ context.Context, host string) ([]netip.Addr, error) {
			mu.Lock()
			resolvedHost = host
			mu.Unlock()
			if _, ok := m.Allows("GET", "https", host, 443, "/"); !ok {
				t.Errorf("resolved %q, a host off the manifest", host)
			}
			return addrs, nil
		}
		g.dial = func(_ context.Context, _, addr string) (net.Conn, error) {
			ap, err := netip.ParseAddrPort(addr)
			if err != nil || !AddrAllowed(ap.Addr()) {
				t.Errorf("dialled %q, an address AddrAllowed refuses", addr)
			}
			mu.Lock()
			h := resolvedHost
			mu.Unlock()
			if h != testHost {
				t.Errorf("dialled %q for host %q", addr, h)
			}
			for _, a := range addrs {
				if !AddrAllowed(a) {
					t.Errorf("dialled %q though the answer held %s", addr, a)
				}
			}
			return nil, errors.New("fuzz: no connection")
		}
		out := g.Session().Fetch(context.Background(), req)
		if len(out) == 0 {
			t.Fatal("empty response")
		}
	})
}

// addrsFrom reads DNS answers from b: a leading byte below 128 takes four bytes as IPv4, else
// sixteen as IPv6.
func addrsFrom(b []byte) []netip.Addr {
	var out []netip.Addr
	for len(b) > 0 && len(out) < 4 {
		if b[0] < 128 && len(b) >= 4 {
			out = append(out, netip.AddrFrom4([4]byte(b[:4])))
			b = b[4:]
			continue
		}
		if len(b) >= 16 {
			out = append(out, netip.AddrFrom16([16]byte(b[:16])))
			b = b[16:]
			continue
		}
		break
	}
	return out
}
