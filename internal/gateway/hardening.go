package gateway

import (
	"context"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The flood limit (ADR 0102). Every network address has so many calls a minute, and a whole minute's worth when it
// comes back. A request to the API or to a box is one call. A file of the site's pages costs next to nothing, so a
// room full of first visits passes, and a program to download costs what its bytes do.
const (
	// DefaultIPRatePerMinute is how many calls a minute a network address has while ip-rate is unset. An open
	// dashboard asks about 180 times a minute, so 30 of them fit behind one address.
	DefaultIPRatePerMinute = 6000
	minIPRatePerMinute     = 10
	maxIPRatePerMinute     = 60000

	costFile    = 0.1
	costCall    = 1
	costProgram = 20

	modelRunner = "/vendor/web-llm.js" // 7 MB, the one file of the site that is a program's size

	floodAddresses = 16384 // addresses the table holds, about 2.5 MB

	settingIPRate = "ip_rate_per_minute"
)

// parseTrustedProxies parses CIDR blocks or bare IP addresses (normalized to /32 or /128).
func parseTrustedProxies(raw []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range raw {
		for _, part := range strings.Split(item, ",") {
			s := strings.TrimSpace(part)
			if s == "" {
				continue
			}
			if strings.Contains(s, "/") {
				p, err := netip.ParsePrefix(s)
				if err != nil {
					return nil, fmt.Errorf("trusted proxy %q: %w", s, err)
				}
				out = append(out, p.Masked())
				continue
			}
			a, err := netip.ParseAddr(s)
			if err != nil {
				return nil, fmt.Errorf("trusted proxy %q: %w", s, err)
			}
			a = a.Unmap()
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	return out, nil
}

func isTrustedProxy(addr netip.Addr, trusted []netip.Prefix) bool {
	addr = addr.Unmap()
	for _, p := range trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// clientIPWithTrusted returns the client address for r. When the direct peer is loopback (Caddy) or
// inside trusted, it walks X-Forwarded-For from right to left, peeling off configured trusted proxy
// hops and returning the first untrusted address. Any forged entry to the left of the real client
// is ignored; from an untrusted peer X-Forwarded-For is ignored altogether.
func clientIPWithTrusted(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	peer = peer.Unmap()
	if !peer.IsLoopback() && !isTrustedProxy(peer, trusted) {
		return peer.String()
	}
	headers := r.Header.Values("X-Forwarded-For")
	if len(headers) == 0 {
		return peer.String()
	}
	entries := strings.Split(strings.Join(headers, ","), ",")
	var lastTrusted string
	var hasTrusted bool
	for i := len(entries) - 1; i >= 0; i-- {
		s := strings.TrimSpace(entries[i])
		addr, err := netip.ParseAddr(s)
		if err != nil {
			if hasTrusted {
				return lastTrusted
			}
			return peer.String()
		}
		addr = addr.Unmap()
		if isTrustedProxy(addr, trusted) {
			lastTrusted = addr.String()
			hasTrusted = true
			continue
		}
		return addr.String()
	}
	if hasTrusted {
		return lastTrusted
	}
	return peer.String()
}

// SetTrustedProxies configures the CIDR blocks or IP addresses whose hops clientIP peels off
// X-Forwarded-For behind Caddy (such as an AWS ALB VPC CIDR or an external reverse proxy).
func (g *Gateway) SetTrustedProxies(raw []string) error {
	prefixes, err := parseTrustedProxies(raw)
	if err != nil {
		return err
	}
	g.trustedProxies = prefixes
	return nil
}

// clientNetwork is who sent r, as every limit counts it: the IPv4 address, or the IPv6 network of 64 bits, since a
// provider hands a customer all of one.
func (g *Gateway) clientNetwork(r *http.Request) string {
	ip := g.clientIP(r)
	if a, err := netip.ParseAddr(ip); err == nil && a.Is6() {
		if p, err := a.WithZone("").Prefix(64); err == nil {
			return p.String()
		}
	}
	return ip
}

// clientIP resolves the caller address for r using the gateway's configured trusted proxies.
func (g *Gateway) clientIP(r *http.Request) string {
	return clientIPWithTrusted(r, g.trustedProxies)
}

// floodTable holds a token bucket for each address. It keeps to its size: the address that has been away longest
// makes room, so a flood from many addresses cannot fill the memory.
type floodTable struct {
	mu         sync.Mutex
	maxEntries int
	entries    map[string]*floodEntry
	head, tail *floodEntry
}

type floodEntry struct {
	addr       string
	tokens     float64
	last       time.Time
	prev, next *floodEntry
}

func newFloodTable(maxEntries int) *floodTable {
	return &floodTable{maxEntries: maxEntries, entries: make(map[string]*floodEntry)}
}

func (l *floodTable) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.entries)
}

// spend takes cost from the bucket of addr, which holds perMinute at most and fills up in a minute. When too little is
// left it takes none and returns how long to wait. What costs more than a full bucket takes a full one.
func (l *floodTable) spend(addr string, now time.Time, perMinute int, cost float64) time.Duration {
	full := float64(perMinute)
	cost = min(cost, full)

	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[addr]
	if ok {
		l.remove(e)
		if d := now.Sub(e.last); d > 0 {
			e.tokens += d.Minutes() * full
			e.last = now
		}
		e.tokens = min(e.tokens, full)
	} else {
		if len(l.entries) >= l.maxEntries {
			old := l.tail
			l.remove(old)
			delete(l.entries, old.addr)
		}
		e = &floodEntry{addr: addr, tokens: full, last: now}
		l.entries[addr] = e
	}
	l.pushFront(e)
	const dust = 1e-6 // ten tenths make one, whatever their sum says in floating point
	if e.tokens+dust >= cost {
		e.tokens -= cost
		return 0
	}
	return max(time.Duration(math.Round((cost-e.tokens)/full*float64(time.Minute))), time.Millisecond)
}

func (l *floodTable) pushFront(e *floodEntry) {
	e.prev = nil
	e.next = l.head
	if l.head != nil {
		l.head.prev = e
	} else {
		l.tail = e
	}
	l.head = e
}

func (l *floodTable) remove(e *floodEntry) {
	if e.prev != nil {
		e.prev.next = e.next
	} else {
		l.head = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	} else {
		l.tail = e.prev
	}
	e.prev, e.next = nil, nil
}

// ipRateNow is how many calls a minute an address has. The setting is read at most once in capTTL, so admin ip-rate
// applies without a restart. While one request reads it, the others go on with the value before.
func (g *Gateway) ipRateNow(ctx context.Context) int {
	if g.ipRateMu.TryLock() {
		defer g.ipRateMu.Unlock()
		if now := g.now(); g.ipRateAt.IsZero() || now.Sub(g.ipRateAt) >= capTTL {
			g.ipRateAt = now
			v, err := g.st.Setting(ctx, settingIPRate)
			if err != nil {
				log.Printf("ip-rate setting: %v", err)
			} else if n, err := strconv.Atoi(v); err == nil && n >= minIPRatePerMinute && n <= maxIPRatePerMinute {
				g.ipRateSet.Store(int64(n))
			} else {
				g.ipRateSet.Store(DefaultIPRatePerMinute)
			}
		}
	}
	return int(g.ipRateSet.Load())
}

// costOf is what r costs its address.
func (g *Gateway) costOf(r *http.Request) float64 {
	p := r.URL.Path
	if g.isDesk(r) {
		return costCall
	}
	v1 := strings.HasPrefix(p, "/v1/")
	if !g.isApex(r) || v1 {
		if r.Method == http.MethodOptions {
			return 0 // a browser asks before another site's call; the answer is as cheap as a refusal, which would end the call
		}
		return costCall
	}
	if strings.HasPrefix(p, "/dl/") || p == modelRunner {
		return costProgram
	}
	switch _, route := g.mux.Handler(r); route {
	case "/", "GET /_/": // the site's files and the messenger's, out of memory
		return costFile
	}
	return costCall
}

// admit answers 429 when r's address has spent its calls, and reports whether r may go on.
func (g *Gateway) admit(w http.ResponseWriter, r *http.Request) bool {
	wait := g.flood.spend(g.clientNetwork(r), g.now(), g.ipRateNow(context.WithoutCancel(r.Context())), g.costOf(r))
	if wait == 0 {
		return true
	}
	hd := w.Header()
	hd.Set("Cache-Control", "no-store")
	hd.Set("X-Content-Type-Options", "nosniff")
	g.openToOtherSites(hd, r)
	tooMany(w, wait, "rate limit exceeded: try again shortly")
	return false
}

// openToOtherSites lets a page of another site read a refusal where it may read the answer.
func (g *Gateway) openToOtherSites(hd http.Header, r *http.Request) {
	switch p := r.URL.Path; {
	case g.isDesk(r):
	case strings.HasPrefix(p, "/v1/") && (g.isApex(r) || g.isGatewayHost(r)):
		unifiedCORS(hd)
	case g.isGatewayHost(r):
	case !g.isApex(r):
		g.proxy.cors(hd)
	case p == "/api/boxes":
		hd.Set("Access-Control-Allow-Origin", "*")
		hd.Set("Access-Control-Expose-Headers", "Retry-After")
	}
}
