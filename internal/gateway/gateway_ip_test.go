package gateway

import (
	"bytes"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	ipv4LiteralRE = regexp.MustCompile(`\b[0-9]{1,3}(?:\.[0-9]{1,3}){3}\b`)
	ipv6LiteralRE = regexp.MustCompile(`(?i)(?:[0-9a-f]{1,4}:){1,7}:[0-9a-f:]*|::[0-9a-f:]+|(?:[0-9a-f]{1,4}:){7}[0-9a-f]{1,4}`)
)

// nonGatewayPrefixes are special-purpose IP ranges that appear in loopback checks, cloud metadata
// endpoints, firewall/SSRF denylists, and RFC 5737 documentation examples, never as a gateway's
// public address.
var nonGatewayPrefixes = func() []netip.Prefix {
	raw := []string{
		"0.0.0.0/8",
		"10.0.0.0/8",
		"100.64.0.0/10",
		"127.0.0.0/8",
		"168.63.129.16/32",
		"169.254.0.0/16",
		"172.16.0.0/12",
		"192.0.0.0/24",
		"192.0.2.0/24",
		"192.88.99.0/24",
		"192.168.0.0/16",
		"198.18.0.0/15",
		"198.51.100.0/24",
		"203.0.113.0/24",
		"224.0.0.0/4",
		"240.0.0.0/4",
		"::/128",
		"::1/128",
		"64:ff9b::/96",
		"2001::/23",
		"2001:db8::/32",
		"2002::/16",
		"3fff::/20",
		"fc00::/7",
		"fe80::/10",
		"fec0::/10",
		"ff00::/8",
	}
	out := make([]netip.Prefix, 0, len(raw))
	for _, s := range raw {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

func isAllowedNonGatewayIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, p := range nonGatewayPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func isIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}

func findPublicIPs(content []byte) []string {
	var hits []string
	lines := strings.Split(string(content), "\n")
	for i, line := range lines {
		for _, loc := range ipv4LiteralRE.FindAllStringIndex(line, -1) {
			// Skip dotted version numbers with a preceding or trailing dot (for example 1.2.3.4.5).
			if loc[0] > 0 && line[loc[0]-1] == '.' {
				continue
			}
			if loc[1] < len(line) && line[loc[1]] == '.' {
				continue
			}
			cand := line[loc[0]:loc[1]]
			addr, err := netip.ParseAddr(cand)
			if err != nil || isAllowedNonGatewayIP(addr) {
				continue
			}
			hits = append(hits, formatIPHit(i+1, cand))
		}
		for _, loc := range ipv6LiteralRE.FindAllStringIndex(line, -1) {
			if loc[0] > 0 && isIdentChar(line[loc[0]-1]) {
				continue
			}
			if loc[1] < len(line) && isIdentChar(line[loc[1]]) {
				continue
			}
			cand := line[loc[0]:loc[1]]
			if strings.Count(cand, ":") < 2 {
				continue
			}
			// Allow the RFC 4291 global unicast prefix literal 2000::/3 in SSRF checks.
			if cand == "2000::" && loc[1]+2 <= len(line) && line[loc[1]:loc[1]+2] == "/3" {
				continue
			}
			addr, err := netip.ParseAddr(cand)
			if err != nil || !addr.Is6() || isAllowedNonGatewayIP(addr) {
				continue
			}
			hits = append(hits, formatIPHit(i+1, cand))
		}
	}
	return hits
}

func formatIPHit(line int, ip string) string {
	return "line " + itoa(line) + ": " + ip
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// TestNoHardcodedGatewayIPs (#493): every gateway is reached by its DNS name. No program, page or
// setting under cmd/, internal/, web/, deploy/ or scripts/ holds a public gateway IP address.
func TestNoHardcodedGatewayIPs(t *testing.T) {
	t.Parallel()

	// Control: the scanner catches public IPv4 and IPv6 addresses and allows loopback and metadata.
	sample := []byte("host=35.183.74.165\nloop=127.0.0.1\nmeta=169.254.169.254\ndoc=192.0.2.10\nv6=2606:4700::1\nv6doc=2001:db8::1\n")
	if got := findPublicIPs(sample); len(got) != 2 || !strings.Contains(got[0], "35.183.74.165") || !strings.Contains(got[1], "2606:4700::1") {
		t.Fatalf("control failed: findPublicIPs(sample) = %v, want 35.183.74.165 and 2606:4700::1", got)
	}

	root := filepath.Join("..", "..")
	roots := []string{"cmd", "internal", "web", "deploy", "scripts"}
	binaryExt := map[string]bool{
		".png": true, ".webp": true, ".jpg": true, ".jpeg": true, ".gif": true,
		".ico": true, ".woff": true, ".woff2": true, ".ttf": true, ".otf": true,
		".wasm": true, ".gz": true, ".zip": true,
	}
	scanned := 0
	for _, dir := range roots {
		base := filepath.Join(root, dir)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if rel == "scripts/test" || rel == "web/vendor" || strings.HasSuffix(rel, "/testdata") {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(rel, "_test.go") || binaryExt[strings.ToLower(filepath.Ext(rel))] {
				return nil
			}
			data, err := os.ReadFile(path) //nolint:gosec // G304: walking the repository tree under test
			if err != nil {
				return err
			}
			if bytes.IndexByte(data, 0) >= 0 {
				return nil
			}
			scanned++
			for _, hit := range findPublicIPs(data) {
				t.Errorf("%s holds a public IP address (%s); gateways are reached by DNS name", rel, hit)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	if scanned < 50 {
		t.Fatalf("scanned only %d files, expected the repository sources", scanned)
	}
}
