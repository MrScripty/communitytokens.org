// Package fetch is a plugin's one way out of the sandbox. A Guard performs a request only when
// its manifest allows the method, scheme, host and port, every address the host resolves to is
// public, and the answer is text or JSON within the manifest's limits. It refuses everything
// else with one fixed error code (docs/adr/0022-plugin-interface.md).
package fetch

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/past5/communitytokens.org/internal/plugin"
)

const (
	// maxBodyBytes bounds a request body. The sandbox bounds the whole request JSON at 1 MiB.
	maxBodyBytes = 65536
	// maxHeaderBytes bounds the response headers the transport reads.
	maxHeaderBytes = 65536
	// minSecretBytes is the shortest operator secret a Guard takes, so that finding the secret in
	// a response cannot misfire on ordinary text.
	minSecretBytes = 16
)

// The error codes a refused or failed request answers with.
const (
	codeBadRequest      = "bad_request"
	codeTooMany         = "too_many_requests"
	codeNotAllowed      = "not_allowed"
	codeAddressRefused  = "address_refused"
	codeUnreachable     = "unreachable"
	codeRedirect        = "redirect"
	codeBadContentType  = "bad_content_type"
	codeTooLarge        = "too_large"
	codeTimeout         = "timeout"
	codeSecretReflected = "secret_reflected"
	codeBadResponse     = "bad_response"
	errorPrefix, suffix = `{"error":"`, `"}`
)

// guestHeaders are the request headers a guest may set; every other header it sends is dropped.
var guestHeaders = map[string]bool{"Accept": true, "Accept-Language": true, "Content-Type": true}

// Guard performs the requests of one plugin. It is safe for concurrent use.
type Guard struct {
	manifest  plugin.Manifest
	secrets   map[string]string
	scan      map[string][]string // per secret name: the value and its fields of minSecretBytes or more
	userAgent string

	// Seams for this package's tests. resolve answers a host's addresses; dial connects to one
	// checked address; roots, when set, replaces the system's root certificates.
	resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	dial    func(ctx context.Context, network, addr string) (net.Conn, error)
	roots   *x509.CertPool
}

// New returns a guard for the plugin m. secrets maps each secret name in the manifest to the
// operator's value, and userAgent is the User-Agent every request carries. New keeps its own copy
// of the secrets the manifest names, and drops the rest. It refuses a secret the manifest names
// whose value CheckSecret refuses. A secret the operator has not set is refused at each request
// with not_allowed.
func New(m plugin.Manifest, secrets map[string]string, userAgent string) (*Guard, error) {
	kept := map[string]string{}
	scan := map[string][]string{}
	for _, name := range m.Secrets {
		v, ok := secrets[name]
		if !ok {
			continue
		}
		long, err := secretFields(v)
		if err != nil {
			return nil, fmt.Errorf("fetch: secret %s %w", name, err)
		}
		scan[name] = long
		kept[name] = v
	}
	d := &net.Dialer{Control: checkSocket}
	return &Guard{
		manifest:  m,
		secrets:   kept,
		scan:      scan,
		userAgent: userAgent,
		resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
		dial: d.DialContext,
	}, nil
}

// CheckSecret reports why a value cannot be an operator secret, or nil when New takes it. The
// error names no part of the value.
func CheckSecret(v string) error {
	_, err := secretFields(v)
	return err
}

// secretFields checks v as CheckSecret does and returns what the reflection scan looks for: each
// field of minSecretBytes or more, and the whole value when it is not one of them.
func secretFields(v string) ([]string, error) {
	if !validHeaderValue(v) {
		return nil, errors.New("holds a control character")
	}
	if v != strings.Trim(v, " \t") {
		return nil, errors.New("starts or ends with a space or tab")
	}
	var long []string
	for _, f := range strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == '\t' }) {
		if len(f) >= minSecretBytes {
			long = append(long, f)
		}
	}
	if len(long) == 0 {
		return nil, fmt.Errorf("holds no field of %d bytes", minSecretBytes)
	}
	if long[0] != v {
		long = append(long, v)
	}
	return long, nil
}

// Session counts the requests of one tool call. Start one per call.
func (g *Guard) Session() *Session { return &Session{g: g} }

// Session is one tool call's use of a Guard. It satisfies sandbox.Fetcher.
type Session struct {
	g  *Guard
	mu sync.Mutex
	n  int
}

type request struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    []byte            `json:"body"`
}

type response struct {
	Status      int    `json:"status"`
	ContentType string `json:"content_type"`
	Body        string `json:"body"`
}

// target is a request that passed the decoding checks.
type target struct {
	method, host string
	port         int
	secret       []string // the operator's value sent on this request and its long fields, or nil
	url          *url.URL
	headers      http.Header
	body         []byte
}

// Fetch performs one request JSON and answers with one response JSON, or {"error":"<code>"} at
// the first check that fails. The checks run in the order of ADR 0022's table.
func (s *Session) Fetch(ctx context.Context, req []byte) []byte {
	out, code := s.fetch(ctx, req)
	if code != "" {
		return []byte(errorPrefix + code + suffix)
	}
	return out
}

func (s *Session) fetch(ctx context.Context, raw []byte) ([]byte, string) {
	g := s.g
	t, ok := parse(raw)
	if !ok {
		return nil, codeBadRequest
	}
	if !s.count() {
		return nil, codeTooMany
	}
	h, ok := g.manifest.Allows(t.method, t.url.Scheme, t.host, t.port, t.url.EscapedPath())
	if !ok || t.url.Scheme != "https" {
		return nil, codeNotAllowed
	}
	if h.Secret != "" {
		// New kept only the secrets it checked, so v is a valid header value or unset.
		v := g.secrets[h.Secret]
		if v == "" {
			return nil, codeNotAllowed
		}
		t.headers.Set(h.SecretHeader, v)
		t.secret = g.scan[h.Secret]
	}
	addrs, err := g.resolve(ctx, t.host)
	if err != nil {
		return nil, failure(ctx, codeAddressRefused)
	}
	if len(addrs) == 0 {
		return nil, codeAddressRefused
	}
	for _, a := range addrs {
		if !AddrAllowed(a) {
			return nil, codeAddressRefused
		}
	}
	checked := netip.AddrPortFrom(addrs[0].Unmap(), uint16(t.port)) //nolint:gosec // G115: parse bounds the port to 1..65535
	return g.do(ctx, t, checked.String())
}

// count takes one request from the session's allowance.
func (s *Session) count() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.n >= s.g.manifest.Limits.MaxRequests {
		return false
	}
	s.n++
	return true
}

// parse applies check 1: the JSON decodes, the URL is absolute with no userinfo and no
// fragment, and a body comes with POST alone and within maxBodyBytes.
func parse(raw []byte) (target, bool) {
	var r request
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return target{}, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return target{}, false
	}
	if len(r.Body) > maxBodyBytes || (len(r.Body) > 0 && r.Method != http.MethodPost) {
		return target{}, false
	}
	if strings.ContainsAny(r.URL, "#\\") || strings.IndexFunc(r.URL, func(c rune) bool { return c <= ' ' || c == 0x7f }) >= 0 {
		return target{}, false
	}
	u, err := url.Parse(r.URL)
	if err != nil || !u.IsAbs() || u.Opaque != "" || u.User != nil || u.Host == "" || u.Fragment != "" {
		return target{}, false
	}
	name := u.Hostname()
	if name == "" || !ascii(name) {
		return target{}, false
	}
	port := 443
	if u.Scheme == "http" {
		port = 80
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return target{}, false
		}
		port = n
	}
	host := strings.ToLower(name)
	// The outgoing URL names the checked host alone, so Go's URL rules cannot reinterpret it.
	out := *u
	out.Host = host
	if port != 443 {
		out.Host = net.JoinHostPort(host, strconv.Itoa(port))
	}
	headers := http.Header{}
	for k, v := range r.Headers {
		ck := http.CanonicalHeaderKey(k)
		if !guestHeaders[ck] {
			continue
		}
		if _, dup := headers[ck]; dup || !validHeaderValue(v) {
			return target{}, false
		}
		headers.Set(ck, v)
	}
	return target{method: r.Method, host: host, port: port, url: &out, headers: headers, body: r.Body}, true
}

// do applies checks 6 to 11 on one connection to the checked address.
func (g *Guard) do(ctx context.Context, t target, checked string) ([]byte, string) {
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			ap, err := netip.ParseAddrPort(checked)
			if err != nil || !AddrAllowed(ap.Addr()) {
				return nil, errAddressRefused
			}
			return g.dial(ctx, network, checked)
		},
		TLSClientConfig:        &tls.Config{ServerName: t.host, RootCAs: g.roots, MinVersion: tls.VersionTLS12},
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: maxHeaderBytes,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport:     tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	var body io.Reader
	if t.body != nil {
		body = bytes.NewReader(t.body)
	}
	req, err := http.NewRequestWithContext(ctx, t.method, t.url.String(), body)
	if err != nil {
		return nil, codeBadRequest
	}
	req.Header = t.headers
	req.Header.Set("User-Agent", g.userAgent)
	req.Close = true
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, errAddressRefused) {
			return nil, failure(ctx, codeAddressRefused)
		}
		return nil, failure(ctx, codeUnreachable)
	}
	defer func() { _ = resp.Body.Close() }()
	// The transport can return a response that raced the call's deadline, such as the one a
	// server sends when it sees the connection close for the cancel. The deadline answers first.
	if ctx.Err() != nil {
		return nil, codeTimeout
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, codeRedirect
	}
	// The transport removes Content-Encoding when it undoes gzip. One that is left is a coding
	// the scan of step 11 could not read through.
	if resp.Header.Get("Content-Encoding") != "" {
		return nil, codeBadResponse
	}
	ct, ok := contentType(resp.Header.Get("Content-Type"))
	if !ok {
		return nil, codeBadContentType
	}
	b, ok := readBody(resp.Body, g.manifest.Limits.MaxResponseBytes)
	if ctx.Err() != nil {
		return nil, codeTimeout
	}
	if !ok {
		if b == nil {
			return nil, codeTooLarge
		}
		return nil, codeUnreachable
	}
	// Text and JSON in UTF-8 hold no NUL. A body with one is most likely UTF-16 sent with no
	// charset or a wrong one, which carries the key in bytes the scan of step 11 cannot read.
	if bytes.IndexByte(b, 0) >= 0 {
		return nil, codeBadResponse
	}
	if reflects(t.secret, b, ct) {
		return nil, codeSecretReflected
	}
	out, err := json.Marshal(response{Status: resp.StatusCode, ContentType: ct, Body: base64.StdEncoding.EncodeToString(b)})
	if err != nil {
		return nil, codeUnreachable
	}
	return out, ""
}

// decoders are the escape kinds step 11 reads through: JSON string escapes, percent-escapes and
// HTML character references. Each reads its input once and answers at most len(b) bytes.
var decoders = [...]func([]byte) []byte{jsonUnescape, percentDecode, htmlUnescape}

// readings answers b as sent, with each decoder applied once, and with each ordered pair of
// different decoders composed one level: at most 1 + 3 + 3*2 = 10 readings. Every decoded escape
// shortens its input, so a decoder that changed nothing, and the pairs that start with it, are left
// out.
func readings(b []byte) [][]byte {
	out := [][]byte{b}
	for i, first := range decoders {
		one := first(b)
		if len(one) == len(b) {
			continue
		}
		out = append(out, one)
		for j, second := range decoders {
			if j == i {
				continue
			}
			if two := second(one); len(two) < len(one) {
				out = append(out, two)
			}
		}
	}
	return out
}

// reflects reports whether the body, or the media type in any case, holds one of the secret's
// strings in any of the readings.
func reflects(secret []string, body []byte, mediaType string) bool {
	if len(secret) == 0 {
		return false
	}
	bodies, types := readings(body), readings([]byte(mediaType))
	for _, s := range secret {
		for _, b := range bodies {
			if bytes.Contains(b, []byte(s)) {
				return true
			}
		}
		low := strings.ToLower(s)
		for _, t := range types {
			if strings.Contains(strings.ToLower(string(t)), low) {
				return true
			}
		}
	}
	return false
}

// jsonUnescape answers b with the escapes of JSON strings decoded: \" \\ \/ \b \f \n \r \t and
// \uXXXX, a surrogate pair included. An escape it cannot read stays as its bytes.
func jsonUnescape(b []byte) []byte {
	if bytes.IndexByte(b, '\\') < 0 {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); {
		if b[i] != '\\' || i+1 == len(b) {
			out = append(out, b[i])
			i++
			continue
		}
		switch e := b[i+1]; e {
		case '"', '\\', '/':
			out = append(out, e)
			i += 2
		case 'b', 'f', 'n', 'r', 't':
			out = append(out, "\b\f\n\r\t"[strings.IndexByte("bfnrt", e)])
			i += 2
		case 'u':
			r, ok := hex4(b[i+2:])
			if !ok {
				out = append(out, b[i])
				i++
				continue
			}
			n := 6
			if utf16.IsSurrogate(r) && len(b) >= i+12 && b[i+6] == '\\' && b[i+7] == 'u' {
				if r2, ok := hex4(b[i+8:]); ok {
					if d := utf16.DecodeRune(r, r2); d != utf8.RuneError {
						r, n = d, 12
					}
				}
			}
			out = utf8.AppendRune(out, r)
			i += n
		default:
			out = append(out, b[i])
			i++
		}
	}
	return out
}

// hex4 reads four hexadecimal digits at the start of b.
func hex4(b []byte) (rune, bool) {
	if len(b) < 4 {
		return 0, false
	}
	var r rune
	for _, c := range b[:4] {
		v, ok := unhex(c)
		if !ok {
			return 0, false
		}
		r = r<<4 | rune(v)
	}
	return r, true
}

// percentDecode answers b with each %XX decoded. A '%' that two hexadecimal digits do not follow
// stays as it is, and '+' stays '+'.
func percentDecode(b []byte) []byte {
	if bytes.IndexByte(b, '%') < 0 {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); {
		if b[i] == '%' && i+2 < len(b) {
			hi, ok1 := unhex(b[i+1])
			lo, ok2 := unhex(b[i+2])
			if ok1 && ok2 {
				out = append(out, hi<<4|lo)
				i += 3
				continue
			}
		}
		out = append(out, b[i])
		i++
	}
	return out
}

// htmlUnescape answers b with HTML character references decoded: &#N; and &#xH; (either case of
// the x and of the hex digits) up to U+10FFFF, and the five named references &amp; &lt; &gt;
// &quot; &apos;. A reference it cannot read, one without its ';' included, stays as its bytes; a
// surrogate becomes U+FFFD. The shortest reference for a character of k UTF-8 bytes is longer
// than k.
func htmlUnescape(b []byte) []byte {
	if bytes.IndexByte(b, '&') < 0 {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); {
		if b[i] == '&' {
			if r, n := charRef(b[i:]); n > 0 {
				out = utf8.AppendRune(out, r)
				i += n
				continue
			}
		}
		out = append(out, b[i])
		i++
	}
	return out
}

// namedRefs are the named references htmlUnescape reads: XML's five, which every HTML encoder
// writes.
var namedRefs = [...]struct {
	ref string
	r   rune
}{{"&amp;", '&'}, {"&lt;", '<'}, {"&gt;", '>'}, {"&quot;", '"'}, {"&apos;", '\''}}

// charRef reads one character reference at the start of b, which starts with '&'. It answers the
// character and the reference's length, or a length of 0 when b starts with no reference it reads.
func charRef(b []byte) (rune, int) {
	for _, nr := range namedRefs {
		if bytes.HasPrefix(b, []byte(nr.ref)) {
			return nr.r, len(nr.ref)
		}
	}
	if len(b) < 4 || b[1] != '#' {
		return 0, 0
	}
	i, base := 2, rune(10)
	if b[2] == 'x' || b[2] == 'X' {
		i, base = 3, 16
	}
	start := i
	var r rune
	for ; i < len(b) && b[i] != ';'; i++ {
		v, ok := unhex(b[i])
		if !ok || rune(v) >= base {
			return 0, 0
		}
		if r = r*base + rune(v); r > utf8.MaxRune {
			return 0, 0
		}
	}
	if i == start || i == len(b) {
		return 0, 0
	}
	return r, i + 1
}

func unhex(c byte) (byte, bool) {
	switch {
	case '0' <= c && c <= '9':
		return c - '0', true
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10, true
	case 'A' <= c && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// readBody reads at most limit+1 bytes from r. It answers the body and true when the body fits,
// nil and false when it is longer than limit, and a non-nil empty slice and false when the read
// fails.
func readBody(r io.Reader, limit int) ([]byte, bool) {
	b, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return []byte{}, false
	}
	if len(b) > limit {
		return nil, false
	}
	return b, true
}

// contentType accepts text/*, application/json and any type ending in +json, with no charset or a
// charset of utf-8 or us-ascii, and answers the media type alone, in lower case, with its
// parameters dropped. Another charset would carry text the scan of step 11 cannot read.
func contentType(v string) (string, bool) {
	mt, params, err := mime.ParseMediaType(v)
	if err != nil {
		return "", false
	}
	if !strings.HasPrefix(mt, "text/") && mt != "application/json" && !strings.HasSuffix(mt, "+json") {
		return "", false
	}
	if cs, ok := params["charset"]; ok && !strings.EqualFold(cs, "utf-8") && !strings.EqualFold(cs, "us-ascii") {
		return "", false
	}
	return mt, true
}

// failure answers timeout when the call's deadline has passed, and code otherwise.
func failure(ctx context.Context, code string) string {
	if ctx.Err() != nil {
		return codeTimeout
	}
	return code
}

func ascii(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// validHeaderValue refuses control characters other than tab, and DEL.
func validHeaderValue(v string) bool {
	for i := range len(v) {
		if c := v[i]; (c < 0x20 && c != '\t') || c == 0x7f {
			return false
		}
	}
	return true
}
