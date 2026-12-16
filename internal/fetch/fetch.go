// Package fetch is a plugin's one way out of the sandbox. A Guard performs a request only when
// its manifest allows the method, scheme, host and port, every address the host resolves to is
// public, and the answer is text or JSON within the manifest's limits. It refuses everything
// else with one fixed error code (docs/adr/0021-plugin-interface.md).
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
	"maps"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"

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
// of secrets. It refuses a secret the manifest names that starts or ends with a space or tab,
// which the transport trims on the wire, or that holds no field of minSecretBytes or more, split
// on spaces and tabs. A secret the operator has not set is refused at each request with
// not_allowed.
func New(m plugin.Manifest, secrets map[string]string, userAgent string) (*Guard, error) {
	scan := map[string][]string{}
	for _, name := range m.Secrets {
		v, ok := secrets[name]
		if !ok {
			continue
		}
		if v != strings.Trim(v, " \t") {
			return nil, fmt.Errorf("fetch: secret %s starts or ends with a space or tab", name)
		}
		var long []string
		for _, f := range strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == '\t' }) {
			if len(f) >= minSecretBytes {
				long = append(long, f)
			}
		}
		if len(long) == 0 {
			return nil, fmt.Errorf("fetch: secret %s holds no field of %d bytes", name, minSecretBytes)
		}
		if long[0] != v {
			long = append(long, v)
		}
		scan[name] = long
	}
	d := &net.Dialer{Control: checkSocket}
	return &Guard{
		manifest:  m,
		secrets:   maps.Clone(secrets),
		scan:      scan,
		userAgent: userAgent,
		resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
		dial: d.DialContext,
	}, nil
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
// the first check that fails. The checks run in the order of ADR 0021's table.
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
		v := g.secrets[h.Secret]
		if v == "" || !validHeaderValue(v) {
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
	if reflects(t.secret, b, ct) {
		return nil, codeSecretReflected
	}
	out, err := json.Marshal(response{Status: resp.StatusCode, ContentType: ct, Body: base64.StdEncoding.EncodeToString(b)})
	if err != nil {
		return nil, codeUnreachable
	}
	return out, ""
}

// reflects reports whether the body, or the media type in any case, holds one of the secret's
// strings.
func reflects(secret []string, body []byte, mediaType string) bool {
	for _, s := range secret {
		if bytes.Contains(body, []byte(s)) || strings.Contains(mediaType, strings.ToLower(s)) {
			return true
		}
	}
	return false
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

// contentType accepts text/*, application/json and any type ending in +json, and answers the
// media type alone, in lower case, with its parameters dropped.
func contentType(v string) (string, bool) {
	mt, _, err := mime.ParseMediaType(v)
	if err != nil {
		return "", false
	}
	if !strings.HasPrefix(mt, "text/") && mt != "application/json" && !strings.HasSuffix(mt, "+json") {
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
