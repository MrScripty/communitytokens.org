package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/netip"
	"slices"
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

	// openPerNetwork is how many requests a network may have open at once: its agents, shared tabs, room streams and
	// answers, each for as long as it lasts. It is an eighth of serve's --max-conns.
	openPerNetwork = 1024

	// A body has bodyGrace to arrive, and a second more for each bodyPace bytes that came. At that pace the largest
	// upload, 10 MiB, takes 21 minutes.
	bodyGrace = time.Minute
	bodyPace  = 8 << 10
	bodyRest  = 2 * time.Second // for what is left of the body of a request that is answered already

	openWait = 10 * time.Second // what Retry-After says to a network with too many requests open

	settingIPRate = "ip_rate_per_minute"
)

// parseAddr reads an address as proxies write it: with a port or without, IPv4 also inside IPv6. A zone is no part of an
// address that came over the internet.
func parseAddr(s string) (netip.Addr, error) {
	a, err := netip.ParseAddr(s)
	if err != nil {
		ap, perr := netip.ParseAddrPort(s)
		if perr != nil {
			return a, err
		}
		a = ap.Addr()
	}
	return a.Unmap().WithZone(""), nil
}

// parseTrustedProxies reads networks and single addresses, separated by commas.
func parseTrustedProxies(raw []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range strings.Split(strings.Join(raw, ","), ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		if !strings.Contains(s, "/") {
			a, err := netip.ParseAddr(s)
			if err != nil {
				return nil, fmt.Errorf("trusted proxy %q: %w", s, err)
			}
			a = a.Unmap()
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, fmt.Errorf("trusted proxy %q: %w", s, err)
		}
		if a := p.Addr(); a.Is4In6() { // isTrustedProxy compares IPv4 as IPv4
			p = netip.PrefixFrom(a.Unmap(), p.Bits()-96)
		}
		if p.Bits() <= 0 {
			return nil, fmt.Errorf("trusted proxy %q: this is every address, and then a caller could name any as their own", s)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

func isTrustedProxy(addr netip.Addr, trusted []netip.Prefix) bool {
	return slices.ContainsFunc(trusted, func(p netip.Prefix) bool { return p.Contains(addr) })
}

// SetTrustedProxies names the proxies in front of Caddy, whose word in X-Forwarded-For clientIP takes.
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
		if p, err := a.Prefix(64); err == nil {
			return p.String()
		}
	}
	return ip
}

const sharedAddress = "a caller has the address %s, which is a proxy's or a private one: whoever arrives under it shares one limit. " +
	"Name the proxy in front in CT_TRUSTED_PROXIES and in Caddy's trusted_proxies (docs/operations.md)"

// clientIP is the address r came from. X-Forwarded-For counts when the connection comes from Caddy, which is on
// loopback, or from a trusted proxy: read from the right, the first address that is no trusted proxy is the caller.
// Whatever stands to the left of it the caller may have made up. Without such an address it is the last proxy.
func (g *Gateway) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	last, err := parseAddr(host)
	if err != nil {
		return host
	}
	said := r.Header.Values("X-Forwarded-For")
	if len(said) == 0 || !last.IsLoopback() && !isTrustedProxy(last, g.trustedProxies) {
		return last.String()
	}
	hops := strings.Split(strings.Join(said, ","), ",")
	for _, hop := range slices.Backward(hops) {
		a, err := parseAddr(strings.TrimSpace(hop))
		if err != nil {
			break
		}
		last = a
		if !isTrustedProxy(a, g.trustedProxies) {
			break
		}
	}
	if last.IsLoopback() || last.IsPrivate() || isTrustedProxy(last, g.trustedProxies) {
		g.proxyNoticed.Do(func() {
			log.Printf(sharedAddress, last) //nolint:gosec // G706: netip wrote the address, without a zone, so it holds digits, letters, dots and colons
		})
	}
	return last.String()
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

// admit counts r. It answers 429 when r's network has spent its calls or has too many requests open, and returns nil;
// otherwise it returns the request to go on with, and what to call when it is answered.
func (g *Gateway) admit(w http.ResponseWriter, r *http.Request) (*http.Request, func()) {
	cost := g.costOf(r)
	if cost == 0 {
		hurryBody(w, r)
		return r, func() {}
	}
	network := g.clientNetwork(r)
	wait := g.flood.spend(network, g.now(), g.ipRateNow(context.WithoutCancel(r.Context())), cost)
	if wait == 0 {
		if done := g.open.begin(network); done != nil {
			r, end := g.paced(w, r)
			return r, func() { end(); done() }
		}
		wait = openWait
	}
	hurryBody(w, r)
	hd := w.Header()
	hd.Set("Cache-Control", "no-store")
	hd.Set("X-Content-Type-Options", "nosniff")
	g.openToOtherSites(hd, r)
	tooMany(w, wait, "rate limit exceeded: try again shortly")
	return nil, nil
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

// openRequests counts the requests that each network has open.
type openRequests struct {
	mu   sync.Mutex
	most int
	by   map[string]int
}

// begin counts a request until done is called. done is nil when the network has the most already.
func (o *openRequests) begin(network string) (done func()) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.by[network] >= o.most {
		return nil
	}
	if o.by == nil {
		o.by = map[string]int{}
	}
	o.by[network]++
	return func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		if o.by[network]--; o.by[network] == 0 {
			delete(o.by, network)
		}
	}
}

// pacedBody moves the connection's read deadline on as bytes come. With the last one the server takes it off, so a long
// answer does not end there (TestBodyMustArrive).
type pacedBody struct {
	io.ReadCloser
	conn    *http.ResponseController
	due     time.Time
	n       time.Duration // bytes that came
	arrived bool
}

func (b *pacedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n += time.Duration(n)
	switch {
	case err == nil:
		_ = b.conn.SetReadDeadline(b.due.Add(b.n * time.Second / bodyPace))
	case errors.Is(err, io.EOF):
		b.arrived = true
	}
	return n, err
}

// paced gives the body of r its time to arrive, on the wall clock since the deadline is the connection's. The caller
// calls end once r is answered. An error of SetReadDeadline means a connection that is gone, which the read reports, or a
// test's recorder.
func (g *Gateway) paced(w http.ResponseWriter, r *http.Request) (paced *http.Request, end func()) {
	if r.Body == nil || r.Body == http.NoBody {
		return r, func() {}
	}
	b := &pacedBody{ReadCloser: r.Body, conn: http.NewResponseController(w), due: time.Now().Add(g.bodyGrace)}
	_ = b.conn.SetReadDeadline(b.due)
	r = r.WithContext(r.Context()) // the server looks at the body of its own request to end it
	r.Body = b
	return r, func() {
		if !b.arrived {
			hurryBody(w, r)
		}
	}
}

// hurryBody leaves the rest of a body that nobody wants a moment to arrive. The server reads it before it sends the
// answer, so that the caller, who may be sending still, gets to read one.
func hurryBody(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil && r.Body != http.NoBody {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyRest))
	}
}
