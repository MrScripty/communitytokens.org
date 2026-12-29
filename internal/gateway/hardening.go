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

const (
	// DefaultIPRatePerMinute is the default general per-IP request ceiling on the public listener.
	DefaultIPRatePerMinute = 600
	minIPRatePerMinute     = 10
	maxIPRatePerMinute     = 60000

	downloadRatePerMinute = 60
	downloadBurst         = 60

	connectRatePerMinute = 60
	connectBurst         = 20

	floodMaxEntries = 16384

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

// clientIP resolves the caller address for r using the gateway's configured trusted proxies.
func (g *Gateway) clientIP(r *http.Request) string {
	return clientIPWithTrusted(r, g.trustedProxies)
}

// ipFloodLimiter is an O(1) bounded-memory per-IP token bucket with LRU eviction so a high
// cardinality address flood cannot exhaust gateway memory.
type ipFloodLimiter struct {
	mu         sync.Mutex
	maxEntries int
	entries    map[string]*floodEntry
	head, tail *floodEntry
}

type floodEntry struct {
	ip         string
	tokens     float64
	last       time.Time
	prev, next *floodEntry
}

func newIPFloodLimiter(maxEntries int) *ipFloodLimiter {
	if maxEntries < 1 {
		maxEntries = 1
	}
	return &ipFloodLimiter{
		maxEntries: maxEntries,
		entries:    make(map[string]*floodEntry),
	}
}

func (l *ipFloodLimiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.entries)
}

func (l *ipFloodLimiter) allow(ip string, now time.Time, perMinute, burst int) time.Duration {
	if perMinute <= 0 || burst <= 0 {
		return 0
	}
	rate := float64(perMinute) / 60.0
	capTokens := float64(burst)

	l.mu.Lock()
	defer l.mu.Unlock()

	if e, ok := l.entries[ip]; ok {
		l.moveToFront(e)
		if elapsed := now.Sub(e.last).Seconds(); elapsed > 0 {
			e.tokens = math.Min(capTokens, e.tokens+elapsed*rate)
			e.last = now
		} else if e.tokens > capTokens {
			e.tokens = capTokens
		}
		if e.tokens >= 1.0 {
			e.tokens -= 1.0
			return 0
		}
		need := (1.0 - e.tokens) / rate
		wait := time.Duration(math.Ceil(need * float64(time.Second)))
		if wait < time.Millisecond {
			wait = time.Millisecond
		}
		return wait
	}

	if len(l.entries) >= l.maxEntries && l.tail != nil {
		old := l.tail
		l.remove(old)
		delete(l.entries, old.ip)
	}
	e := &floodEntry{
		ip:     ip,
		tokens: capTokens - 1.0,
		last:   now,
	}
	l.entries[ip] = e
	l.pushFront(e)
	return 0
}

func (l *ipFloodLimiter) pushFront(e *floodEntry) {
	e.prev = nil
	e.next = l.head
	if l.head != nil {
		l.head.prev = e
	} else {
		l.tail = e
	}
	l.head = e
}

func (l *ipFloodLimiter) remove(e *floodEntry) {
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

func (l *ipFloodLimiter) moveToFront(e *floodEntry) {
	if l.head == e {
		return
	}
	l.remove(e)
	l.pushFront(e)
}

// ipRateNow returns the current per-IP public request limit per minute, reading from SQLite at most
// once per capTTL so live changes via admin ip-rate apply without a restart.
func (g *Gateway) ipRateNow(ctx context.Context) int {
	now := g.now()
	g.ipRateMu.Lock()
	defer g.ipRateMu.Unlock()
	if !g.ipRateAt.IsZero() && now.Sub(g.ipRateAt) < capTTL {
		return g.ipRateSet
	}
	limit := DefaultIPRatePerMinute
	v, err := g.st.Setting(ctx, settingIPRate)
	if err != nil {
		log.Printf("ip rate setting: %v", err)
		if !g.ipRateAt.IsZero() {
			return g.ipRateSet
		}
		return limit
	}
	if n, err := strconv.Atoi(v); err == nil && n >= minIPRatePerMinute && n <= maxIPRatePerMinute {
		limit = n
	}
	g.ipRateSet = limit
	g.ipRateAt = now
	return limit
}

// checkFlood enforces per-IP flood ceilings on the public listener before heavy handlers run.
func (g *Gateway) checkFlood(w http.ResponseWriter, r *http.Request) bool {
	ip := g.clientIP(r)
	now := g.now()
	var wait time.Duration
	switch p := r.URL.Path; {
	case strings.HasPrefix(p, "/dl/"):
		wait = g.downloadFlood.allow(ip, now, downloadRatePerMinute, downloadBurst)
	case p == "/agent/connect" || p == "/agent/browser" || p == "/exec/connect":
		wait = g.connectFlood.allow(ip, now, connectRatePerMinute, connectBurst)
	}
	if wait == 0 {
		perMin := g.ipRateNow(context.WithoutCancel(r.Context()))
		wait = g.publicFlood.allow(ip, now, perMin, perMin)
	}
	if wait == 0 {
		return true
	}
	secs := int((wait + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	w.Header().Set("Cache-Control", "no-store")
	writeError(w, http.StatusTooManyRequests, "rate limit exceeded: try again shortly")
	return false
}
