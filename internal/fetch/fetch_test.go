package fetch

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/past5/communitytokens.org/internal/plugin"
)

const (
	testHost   = "api.test.example"
	testSecret = "operator-secret-value-0123456789"
	testUA     = "ct-exec/test"
	maxResp    = 4096
)

var publicAddr = netip.MustParseAddr("93.184.216.34")

func testManifest() plugin.Manifest {
	return plugin.Manifest{
		Name:    "weather",
		Hosts:   []plugin.Host{{Scheme: "https", Host: testHost, Port: 443, Methods: []string{"GET", "POST"}, Secret: "API_KEY", SecretHeader: "X-Api-Key"}}, //nolint:gosec // G101: a secret name and header name, no credential
		Secrets: []string{"API_KEY"},
		Limits:  plugin.Limits{TimeoutMS: 10000, MemoryMB: 64, MaxResultBytes: 4096, MaxRequests: 4, MaxResponseBytes: maxResp},
	}
}

// testServer is a loopback TLS server whose certificate names testHost, so the guard's check of
// the host's name runs as it does in production.
type testServer struct {
	*httptest.Server
	roots *x509.CertPool
	mu    sync.Mutex
	seen  []*http.Request
}

func (s *testServer) requests() []*http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*http.Request(nil), s.seen...)
}

func newTestServer(t *testing.T, h http.HandlerFunc) *testServer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: testHost},
		DNSNames:     []string{testHost},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IsCA:         true,

		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	s := &testServer{roots: x509.NewCertPool()}
	s.roots.AddCert(cert)
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.seen = append(s.seen, r.Clone(r.Context())) // the tests read headers, host and URL alone
		s.mu.Unlock()
		h(w, r)
	}))
	s.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

// recorder holds what the resolve and dial seams saw.
type recorder struct {
	mu       sync.Mutex
	resolved []string
	dialled  []string
}

func (r *recorder) dials() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.dialled...)
}

func (r *recorder) resolves() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.resolved...)
}

// newGuard returns a guard whose resolve seam answers addrs and whose dial seam records the
// address and connects to srv's loopback listener. With srv nil the dial fails.
func newGuard(t *testing.T, m plugin.Manifest, srv *testServer, addrs ...netip.Addr) (*Guard, *recorder) {
	t.Helper()
	rec := &recorder{}
	g := mustNew(t, m, map[string]string{"API_KEY": testSecret})
	g.resolve = func(_ context.Context, host string) ([]netip.Addr, error) {
		rec.mu.Lock()
		rec.resolved = append(rec.resolved, host)
		rec.mu.Unlock()
		return addrs, nil
	}
	g.dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		rec.mu.Lock()
		rec.dialled = append(rec.dialled, addr)
		rec.mu.Unlock()
		if srv == nil {
			return nil, &net.OpError{Op: "dial", Net: network, Err: io.ErrUnexpectedEOF}
		}
		var d net.Dialer
		return d.DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}
	if srv != nil {
		g.roots = srv.roots
	}
	return g, rec
}

func mustNew(t testing.TB, m plugin.Manifest, secrets map[string]string) *Guard {
	t.Helper()
	g, err := New(m, secrets, testUA)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return g
}

type answer struct {
	Status      int    `json:"status"`
	ContentType string `json:"content_type"`
	Body        string `json:"body"`
	Error       string `json:"error"`
}

func decode(t *testing.T, b []byte) (answer, []byte) {
	t.Helper()
	var a answer
	if err := json.Unmarshal(b, &a); err != nil {
		t.Fatalf("response %q is no JSON: %v", b, err)
	}
	body, err := base64.StdEncoding.DecodeString(a.Body)
	if err != nil {
		t.Fatalf("body %q is no base64: %v", a.Body, err)
	}
	return a, body
}

func reqJSON(t *testing.T, method, url string, headers map[string]string, body []byte) []byte {
	t.Helper()
	v := map[string]any{"method": method, "url": url}
	if headers != nil {
		v["headers"] = headers
	}
	if body != nil {
		v["body"] = base64.StdEncoding.EncodeToString(body)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ctxFor(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func wantError(t *testing.T, got []byte, code string) {
	t.Helper()
	if want := `{"error":"` + code + `"}`; string(got) != want {
		t.Fatalf("response %s, want %s", got, want)
	}
}

func TestFetchAllowsManifestHost(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(201)
		_, _ = io.WriteString(w, `{"temp":21}`)
	})
	g, rec := newGuard(t, testManifest(), srv, publicAddr)
	got := g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/v1/now?city=x", nil, nil))
	a, body := decode(t, got)
	if a.Error != "" || a.Status != 201 || a.ContentType != "application/json" || string(body) != `{"temp":21}` {
		t.Fatalf("answer %+v body %q", a, body)
	}
	if d := rec.dials(); len(d) != 1 || d[0] != "93.184.216.34:443" {
		t.Fatalf("dials %v, want exactly [93.184.216.34:443]", d)
	}
	if r := rec.resolves(); len(r) != 1 || r[0] != testHost {
		t.Fatalf("resolves %v", r)
	}
	seen := srv.requests()
	if len(seen) != 1 || seen[0].Host != testHost || seen[0].URL.RequestURI() != "/v1/now?city=x" {
		t.Fatalf("server saw %v", seen)
	}
}

func TestFetchPost(t *testing.T) {
	var got []byte
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "ok")
	})
	g, _ := newGuard(t, testManifest(), srv, publicAddr)
	a, _ := decode(t, g.Session().Fetch(ctxFor(t), reqJSON(t, "POST", "https://"+testHost+"/in", map[string]string{"Content-Type": "application/json"}, []byte(`{"a":1}`))))
	if a.Status != 200 || string(got) != `{"a":1}` {
		t.Fatalf("answer %+v, server read %q", a, got)
	}
	if ct := srv.requests()[0].Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type %q", ct)
	}
}

func TestFetchBadRequest(t *testing.T) {
	big := bytes.Repeat([]byte("a"), maxBodyBytes+1)
	cases := map[string][]byte{
		"not json":            []byte(`{"method":`),
		"two values":          []byte(`{"method":"GET","url":"https://api.test.example/"} {}`),
		"unknown field":       []byte(`{"method":"GET","url":"https://api.test.example/","x":1}`),
		"relative url":        reqJSON(t, "GET", "/v1", nil, nil),
		"no host":             reqJSON(t, "GET", "https:///v1", nil, nil),
		"opaque":              reqJSON(t, "GET", "https:api.test.example", nil, nil),
		"userinfo":            reqJSON(t, "GET", "https://u:p@api.test.example/", nil, nil),
		"fragment":            reqJSON(t, "GET", "https://api.test.example/#x", nil, nil),
		"empty fragment":      reqJSON(t, "GET", "https://api.test.example/#", nil, nil),
		"body with GET":       reqJSON(t, "GET", "https://api.test.example/", nil, []byte("x")),
		"body too large":      reqJSON(t, "POST", "https://api.test.example/", nil, big),
		"bad base64":          []byte(`{"method":"POST","url":"https://api.test.example/","body":"!!"}`),
		"non-ascii host":      reqJSON(t, "GET", "https://api.test.examplK/", nil, nil),
		"bad port":            reqJSON(t, "GET", "https://api.test.example:99999999999/", nil, nil),
		"header newline":      reqJSON(t, "GET", "https://api.test.example/", map[string]string{"Accept": "a\r\nX-Evil: 1"}, nil),
		"header twice":        reqJSON(t, "GET", "https://api.test.example/", map[string]string{"Accept": "a", "accept": "b"}, nil),
		"header twice empty":  reqJSON(t, "GET", "https://api.test.example/", map[string]string{"Accept": "", "accept": "b"}, nil),
		"url with space":      reqJSON(t, "GET", "https://api.test.example/a b", nil, nil),
		"url with ctl":        reqJSON(t, "GET", "https://api.test.example/\x00", nil, nil),
		"backslash in host":   reqJSON(t, "GET", `https://api.test.example\@evil.example/`, nil, nil),
		"backslash only host": reqJSON(t, "GET", `https://evil.example\api.test.example/`, nil, nil),
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			g, rec := newGuard(t, testManifest(), nil, publicAddr)
			got := g.Session().Fetch(ctxFor(t), req)
			if string(got) != `{"error":"bad_request"}` && string(got) != `{"error":"not_allowed"}` {
				t.Fatalf("response %s, want bad_request or not_allowed", got)
			}
			if name != "backslash in host" && name != "backslash only host" && string(got) != `{"error":"bad_request"}` {
				t.Fatalf("response %s, want bad_request", got)
			}
			if len(rec.resolves())+len(rec.dials()) != 0 {
				t.Fatalf("resolved %v dialled %v", rec.resolves(), rec.dials())
			}
		})
	}
}

func TestFetchRefusesOffManifest(t *testing.T) {
	cases := map[string][]byte{
		"host":        reqJSON(t, "GET", "https://evil.example/", nil, nil),
		"sub host":    reqJSON(t, "GET", "https://x.api.test.example/", nil, nil),
		"port":        reqJSON(t, "GET", "https://api.test.example:8443/", nil, nil),
		"scheme":      reqJSON(t, "GET", "http://api.test.example/", nil, nil),
		"scheme port": reqJSON(t, "GET", "http://api.test.example:443/", nil, nil),
		"method":      reqJSON(t, "PUT", "https://api.test.example/", nil, nil),
		"lower get":   reqJSON(t, "get", "https://api.test.example/", nil, nil),
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			g, rec := newGuard(t, testManifest(), nil, publicAddr)
			wantError(t, g.Session().Fetch(ctxFor(t), req), "not_allowed")
			if len(rec.resolves())+len(rec.dials()) != 0 {
				t.Fatalf("resolved %v dialled %v", rec.resolves(), rec.dials())
			}
		})
	}
}

func TestFetchHostCaseAndPort(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
	})
	g, rec := newGuard(t, testManifest(), srv, publicAddr)
	for _, u := range []string{"https://API.Test.Example/", "https://api.test.example:443/", "https://api.test.example:0443/"} {
		a, _ := decode(t, g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", u, nil, nil)))
		if a.Status != 200 {
			t.Fatalf("%s: answer %+v", u, a)
		}
	}
	for _, r := range srv.requests() {
		if r.Host != testHost {
			t.Fatalf("server saw Host %q", r.Host)
		}
	}
	for _, h := range rec.resolves() {
		if h != testHost {
			t.Fatalf("resolved %q", h)
		}
	}
}

func TestFetchRefusesURLTricks(t *testing.T) {
	cases := []string{
		"https://api.test.example@evil.example/",
		"https://api.test.example./",
		"https://93.184.216.34/",
		"https://[2606:4700::1111]/",
		"https://api.test.example/#frag",
		`https://api.test.example\evil.example/`,
		"https://api.test.example%2eevil.example/",
	}
	for _, u := range cases {
		t.Run(u, func(t *testing.T) {
			g, rec := newGuard(t, testManifest(), nil, publicAddr)
			got := string(g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", u, nil, nil)))
			if got != `{"error":"bad_request"}` && got != `{"error":"not_allowed"}` {
				t.Fatalf("response %s", got)
			}
			if len(rec.dials()) != 0 {
				t.Fatalf("dialled %v", rec.dials())
			}
		})
	}
}

func TestFetchRefusesMixedAnswers(t *testing.T) {
	for _, private := range []string{"10.0.0.7", "127.0.0.1", "169.254.169.254", "fd00::1"} {
		for _, order := range [][2]netip.Addr{{publicAddr, netip.MustParseAddr(private)}, {netip.MustParseAddr(private), publicAddr}} {
			g, rec := newGuard(t, testManifest(), nil, order[0], order[1])
			wantError(t, g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)), "address_refused")
			if len(rec.dials()) != 0 {
				t.Fatalf("%v: dialled %v", order, rec.dials())
			}
		}
	}
	g, rec := newGuard(t, testManifest(), nil)
	wantError(t, g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)), "address_refused")
	if len(rec.dials()) != 0 {
		t.Fatalf("no answers: dialled %v", rec.dials())
	}
}

func TestFetchResolveFails(t *testing.T) {
	g, rec := newGuard(t, testManifest(), nil)
	g.resolve = func(context.Context, string) ([]netip.Addr, error) {
		return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
	}
	wantError(t, g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)), "address_refused")
	if len(rec.dials()) != 0 {
		t.Fatalf("dialled %v", rec.dials())
	}
}

func TestFetchRefusesMappedAddresses(t *testing.T) {
	for _, s := range []string{"::ffff:127.0.0.1", "::ffff:10.0.0.1", "64:ff9b::7f00:1"} {
		g, rec := newGuard(t, testManifest(), nil, netip.MustParseAddr(s))
		wantError(t, g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)), "address_refused")
		if len(rec.dials()) != 0 {
			t.Fatalf("%s: dialled %v", s, rec.dials())
		}
	}
}

func TestFetchDialsUnmapped(t *testing.T) {
	g, rec := newGuard(t, testManifest(), nil, netip.MustParseAddr("::ffff:93.184.216.34"))
	wantError(t, g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)), "unreachable")
	if d := rec.dials(); len(d) != 1 || d[0] != "93.184.216.34:443" {
		t.Fatalf("dials %v", d)
	}
}

func TestFetchDefaultDialRefusesLoopback(t *testing.T) {
	// The production dialler with its Control function, pointed at a loopback address that the
	// resolve check was made to pass: the socket check refuses it before any connection.
	g := mustNew(t, testManifest(), nil)
	_, err := g.dial(ctxFor(t), "tcp", "127.0.0.1:9")
	if err == nil || !strings.Contains(err.Error(), errAddressRefused.Error()) {
		t.Fatalf("dial error %v, want the address refused", err)
	}
}

func TestFetchFollowsNoRedirect(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	})
	g, rec := newGuard(t, testManifest(), srv, publicAddr)
	wantError(t, g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)), "redirect")
	if n := len(srv.requests()); n != 1 {
		t.Fatalf("server saw %d requests, want 1", n)
	}
	if n := len(rec.dials()); n != 1 {
		t.Fatalf("dial seam called %d times, want 1", n)
	}
}

func TestFetchContentTypes(t *testing.T) {
	cases := map[string]string{
		"text/plain":                        "text/plain",
		"text/html; charset=utf-8":          "text/html",
		"text/plain; charset=UTF-8":         "text/plain",
		`application/json; charset="utf-8"`: "application/json",
		"text/plain; charset=US-ASCII":      "text/plain",
		"text/plain; charset=utf-16le":      "",
		"text/plain; charset=utf-16":        "",
		`text/plain; charset="UTF-16BE"`:    "",
		"text/plain; charset=iso-8859-1":    "",
		"application/json; charset=utf-7":   "",
		"application/json":                  "application/json",
		"APPLICATION/JSON":                  "application/json",
		"application/problem+json":          "application/problem+json",
		"application/vnd.api+json; v=2":     "application/vnd.api+json",
		"image/png":                         "",
		"application/octet-stream":          "",
		"application/jsonx":                 "",
		"application/json-seq":              "",
		"application/x-json+jsonp":          "",
		"text":                              "",
		"text/plain; charset":               "",
		"application/javascript":            "",
		"multipart/mixed; boundary=xxxxxx":  "",
		"":                                  "",
	}
	for sent, want := range cases {
		t.Run(sent, func(t *testing.T) {
			srv := newTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header()["Content-Type"] = []string{sent}
				_, _ = io.WriteString(w, "x")
			})
			g, _ := newGuard(t, testManifest(), srv, publicAddr)
			got := g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil))
			if want == "" {
				wantError(t, got, "bad_content_type")
				return
			}
			a, _ := decode(t, got)
			if a.ContentType != want {
				t.Fatalf("content type %q, want %q", a.ContentType, want)
			}
		})
	}
}

func TestFetchSizeCap(t *testing.T) {
	for _, n := range []int{0, maxResp - 1, maxResp, maxResp + 1} {
		srv := newTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write(bytes.Repeat([]byte("z"), n))
		})
		g, _ := newGuard(t, testManifest(), srv, publicAddr)
		got := g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil))
		if n > maxResp {
			wantError(t, got, "too_large")
			continue
		}
		if _, body := decode(t, got); len(body) != n {
			t.Fatalf("body of %d bytes, want %d", len(body), n)
		}
	}
}

func gzipBomb(t *testing.T, size int) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zw.Write(make([]byte, size)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFetchSizeCapGzip(t *testing.T) {
	bomb := gzipBomb(t, 10<<20)
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			t.Errorf("request asked for no gzip: %q", r.Header.Get("Accept-Encoding"))
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(bomb)
	})
	g, _ := newGuard(t, testManifest(), srv, publicAddr)
	wantError(t, g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)), "too_large")

	// readBody, the function Fetch reads every body through, pulls at most the cap plus one byte
	// out of the inflating reader.
	zr, err := gzip.NewReader(bytes.NewReader(bomb))
	if err != nil {
		t.Fatal(err)
	}
	cr := &countingReader{r: zr}
	b, ok := readBody(cr, maxResp)
	if ok || b != nil {
		t.Fatalf("readBody of a 10 MiB stream gave %d bytes, ok=%v", len(b), ok)
	}
	if cr.n > maxResp+1 {
		t.Fatalf("read %d inflated bytes, want at most %d", cr.n, maxResp+1)
	}
}

type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func TestFetchRequestCap(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
	})
	m := testManifest()
	m.Limits.MaxRequests = 2
	g, rec := newGuard(t, m, srv, publicAddr)
	s := g.Session()
	req := reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)
	for i := range 2 {
		if a, _ := decode(t, s.Fetch(ctxFor(t), req)); a.Status != 200 {
			t.Fatalf("request %d: %+v", i+1, a)
		}
	}
	wantError(t, s.Fetch(ctxFor(t), req), "too_many_requests")
	wantError(t, s.Fetch(ctxFor(t), reqJSON(t, "GET", "https://evil.example/", nil, nil)), "too_many_requests")
	if n := len(rec.dials()); n != 2 {
		t.Fatalf("dialled %d times, want 2", n)
	}
	// A refused request counts too: the cap bounds the guest's attempts.
	s2 := g.Session()
	wantError(t, s2.Fetch(ctxFor(t), reqJSON(t, "GET", "https://evil.example/", nil, nil)), "not_allowed")
	wantError(t, s2.Fetch(ctxFor(t), reqJSON(t, "GET", "https://evil.example/", nil, nil)), "not_allowed")
	wantError(t, s2.Fetch(ctxFor(t), req), "too_many_requests")
	// A fresh session starts at zero.
	if a, _ := decode(t, g.Session().Fetch(ctxFor(t), req)); a.Status != 200 {
		t.Fatalf("fresh session: %+v", a)
	}
}

func TestFetchDeadline(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	g, _ := newGuard(t, testManifest(), srv, publicAddr)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	done := make(chan []byte, 1)
	go func() { done <- g.Session().Fetch(ctx, reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)) }()
	select {
	case got := <-done:
		wantError(t, got, "timeout")
	case <-time.After(5 * time.Second):
		t.Fatal("Fetch did not return within 5 s of a 100 ms deadline")
	}

	// A deadline that passed before the call refuses at once.
	expired, cancel2 := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer cancel2()
	g2, _ := newGuard(t, testManifest(), srv, publicAddr)
	wantError(t, g2.Session().Fetch(expired, reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)), "timeout")
}

// lateCtx stands for a deadline that passes as the response arrives. Done never closes, so the
// transport hands back the response; Err reports the deadline once passed is set.
type lateCtx struct {
	context.Context
	passed atomic.Bool
}

func (c *lateCtx) Err() error {
	if c.passed.Load() {
		return context.DeadlineExceeded
	}
	return nil
}

// A response that races the deadline answers timeout. Go's transport returns a response that
// arrived as it closed the connection for a cancel: here the empty 200, with no Content-Type, that
// a handler sends when the server sees the client close. CI saw bad_content_type in its place.
func TestFetchDeadlineRacesResponse(t *testing.T) {
	ctx := &lateCtx{Context: context.Background()}
	srv := newTestServer(t, func(http.ResponseWriter, *http.Request) {
		ctx.passed.Store(true)
	})
	g, _ := newGuard(t, testManifest(), srv, publicAddr)
	wantError(t, g.Session().Fetch(ctx, reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)), "timeout")
}

func TestFetchSecretHeader(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "fine")
	})
	g, _ := newGuard(t, testManifest(), srv, publicAddr)
	headers := map[string]string{
		"X-Api-Key": "guest-value", "Authorization": "Bearer guest", "Cookie": "a=b", "Host": "evil.example",
		"User-Agent": "guest-agent", "X-Forwarded-For": "10.0.0.1",
		"Accept": "application/json", "Accept-Language": "fr-CA",
	}
	got := g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", headers, nil))
	if strings.Contains(string(got), testSecret) {
		t.Fatal("the response holds the secret")
	}
	if a, _ := decode(t, got); a.Status != 200 {
		t.Fatalf("answer %+v", a)
	}
	r := srv.requests()[0]
	if v := r.Header.Values("X-Api-Key"); len(v) != 1 || v[0] != testSecret {
		t.Fatalf("X-Api-Key %q, want the operator's value", v)
	}
	for _, h := range []string{"Authorization", "Cookie", "X-Forwarded-For"} {
		if v := r.Header.Get(h); v != "" {
			t.Errorf("%s reached the server: %q", h, v)
		}
	}
	if r.Host != testHost {
		t.Errorf("Host %q", r.Host)
	}
	if ua := r.Header.Get("User-Agent"); ua != testUA {
		t.Errorf("User-Agent %q", ua)
	}
	if r.Header.Get("Accept") != "application/json" || r.Header.Get("Accept-Language") != "fr-CA" {
		t.Errorf("guest headers lost: %v", r.Header)
	}
	allowed := map[string]bool{"X-Api-Key": true, "User-Agent": true, "Accept": true, "Accept-Language": true, "Accept-Encoding": true, "Connection": true}
	for k := range r.Header {
		if !allowed[k] {
			t.Errorf("unexpected header %s reached the server", k)
		}
	}

	// Every error answer is one of the fixed texts, so none can carry the secret.
	errs := [][]byte{
		g.Session().Fetch(ctxFor(t), []byte(testSecret)),
		g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testSecret+".example/", nil, nil)),
		g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/#"+testSecret, nil, nil)),
	}
	for _, e := range errs {
		if strings.Contains(string(e), testSecret) || !strings.HasPrefix(string(e), `{"error":"`) {
			t.Errorf("error answer %s", e)
		}
	}
}

func TestFetchMissingSecretRefused(t *testing.T) {
	srv := newTestServer(t, func(http.ResponseWriter, *http.Request) {})
	g, rec := newGuard(t, testManifest(), srv, publicAddr)
	g.secrets = map[string]string{}
	wantError(t, g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)), "not_allowed")
	if len(rec.resolves())+len(rec.dials()) != 0 {
		t.Fatal("a request with no operator secret went out")
	}
}

func TestFetchUnreachable(t *testing.T) {
	g, _ := newGuard(t, testManifest(), nil, publicAddr)
	wantError(t, g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)), "unreachable")

	// A server whose certificate does not chain to the roots fails TLS.
	srv := newTestServer(t, func(http.ResponseWriter, *http.Request) {})
	g2, _ := newGuard(t, testManifest(), srv, publicAddr)
	g2.roots = x509.NewCertPool()
	wantError(t, g2.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)), "unreachable")
	if n := len(srv.requests()); n != 0 {
		t.Fatalf("server saw %d requests over an untrusted TLS connection", n)
	}
}

func TestFetchNoConnectionReuse(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
	})
	g, rec := newGuard(t, testManifest(), srv, publicAddr)
	s := g.Session()
	for range 3 {
		if a, _ := decode(t, s.Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil))); a.Status != 200 {
			t.Fatalf("answer %+v", a)
		}
	}
	if n := len(rec.dials()); n != 3 {
		t.Fatalf("dialled %d times for 3 requests, want 3", n)
	}
	for _, r := range srv.requests() {
		if !r.Close {
			t.Error("request did not ask to close its connection")
		}
	}
}

// A host that echoes the request's headers would hand the operator's secret to the plugin. The
// answer is refused before the guest sees it.
func TestFetchSecretReflected(t *testing.T) {
	const cred = "sk-operator-credential-0123456789" //nolint:gosec // G101: a made-up credential for a loopback test server
	echo := func(r *http.Request) string { return r.Header.Get("X-Api-Key") }
	tests := []struct {
		name   string
		header string // the manifest's secret header; empty is X-Api-Key
		secret string // the operator's value; empty is testSecret
		h      http.HandlerFunc
		want   string // the error code; empty is a 200 answer that holds no secret
	}{
		{name: "in the body alone", h: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "you sent "+echo(r)+" to "+r.URL.Path) //nolint:gosec // G705: the test server echoes the header on purpose, to a test client
		}, want: "secret_reflected"},
		{name: "in a JSON body", h: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"headers":{"X-Api-Key":"`+echo(r)+`"}}`)
		}, want: "secret_reflected"},
		{name: "in the media type alone", h: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/"+echo(r))
		}, want: "secret_reflected"},
		{name: "in the media type, upper case", h: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/"+strings.ToUpper(echo(r)))
		}, want: "secret_reflected"},
		// The guest gets the media type with its parameters dropped, so a parameter carries nothing.
		{name: "in a parameter", h: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; echo="+echo(r))
		}},
		{name: "in a quoted parameter", secret: `operator"secret-value-0123456789`, h: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", `text/plain; echo="`+strings.ReplaceAll(echo(r), `"`, `\"`)+`"`)
		}},
		// The credential of "Bearer <credential>", echoed without its scheme.
		{name: "a credential without its scheme", header: "Authorization", secret: "Bearer " + cred, h: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"error":"invalid api key: `+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")+`"}`) //nolint:gosec // G705: the test server echoes the header on purpose, to a test client
		}, want: "secret_reflected"},
		{name: "part of the secret", h: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, testSecret[:len(testSecret)-1])
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := testManifest()
			secret := testSecret
			if tc.header != "" {
				m.Hosts[0].SecretHeader = tc.header
			}
			if tc.secret != "" {
				secret = tc.secret
			}
			srv := newTestServer(t, tc.h)
			seams, _ := newGuard(t, m, srv, publicAddr)
			g := mustNew(t, m, map[string]string{"API_KEY": secret})
			g.resolve, g.dial, g.roots = seams.resolve, seams.dial, seams.roots
			got := g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/any/tenant/path", nil, nil))
			if tc.want != "" {
				wantError(t, got, tc.want)
				return
			}
			a, _ := decode(t, got)
			if a.Status != 200 || strings.Contains(string(got), "secret-value") {
				t.Fatalf("answer %s", got)
			}
		})
	}
}

// A JSON encoder or a URL encoder may write the secret with escapes: PHP writes '/' as '\/', .NET
// writes '+' as '\u002b'. Go's html/template writes '+' as '&#43;'. The scan reads
// the body as sent, with JSON string escapes, percent-escapes or HTML character references
// decoded, and with two of those composed one level. An encoding the server chose on purpose,
// such as base64, passes.
func TestFetchSecretReflectedEscaped(t *testing.T) {
	const (
		slashKey = "fixture/test-key/0123456789=="
		plusKey  = "fixture+test-key+0123456789=="
		mixKey   = "fixture/fixture+fixture=="
		quoteKey = `operator"secret\value-0123456789`
		emojiKey = "operator-secret-\U0001F600-0123456789"
		ampKey   = "fixture&test-key&0123456789=="
		namedKey = `fixture&<test>"key"'0123456789`
	)
	echo := func(r *http.Request) string { return r.Header.Get("X-Api-Key") }
	jsonBody := func(v string) string { return `{"headers":{"X-Api-Key":"` + v + `"}}` }
	// esc writes the JSON escape of the UTF-16 unit hex, built from its parts so no tool decodes it.
	esc := func(hex string) string { return `\` + "u" + hex }
	tests := []struct {
		name, secret, ctype string
		body                func(key string) string
		want                string // the error code; empty is a 200 answer
	}{
		{name: `'/' as '\/'`, secret: slashKey, ctype: "application/json",
			body: func(k string) string { return jsonBody(strings.ReplaceAll(k, "/", `\/`)) }, want: "secret_reflected"},
		{name: "'+' as a lower-case escape", secret: plusKey, ctype: "application/json",
			body: func(k string) string { return jsonBody(strings.ReplaceAll(k, "+", esc("002b"))) }, want: "secret_reflected"},
		{name: "'+' as an upper-case escape", secret: plusKey, ctype: "application/json",
			body: func(k string) string { return jsonBody(strings.ReplaceAll(k, "+", esc("002B"))) }, want: "secret_reflected"},
		{name: "a letter as its escape", secret: slashKey, ctype: "application/json",
			body: func(k string) string { return jsonBody(strings.ReplaceAll(k, "e", esc("0065"))) }, want: "secret_reflected"},
		{name: `'"' and '\' escaped`, secret: quoteKey, ctype: "application/json",
			body: func(k string) string {
				return jsonBody(strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(k))
			}, want: "secret_reflected"},
		{name: "a surrogate pair", secret: emojiKey, ctype: "application/json",
			body: func(k string) string {
				return jsonBody(strings.ReplaceAll(k, "\U0001F600", esc("d83d")+esc("de00")))
			}, want: "secret_reflected"},
		{name: "after a malformed escape", secret: slashKey, ctype: "application/json",
			body: func(k string) string { return `{"a":"\uzz \q \` + `","b":"` + strings.ReplaceAll(k, "/", `\/`) + `"}` }, want: "secret_reflected"},
		{name: "'/' as '%2F'", secret: slashKey, ctype: "text/plain",
			body: func(k string) string { return "key=" + strings.ReplaceAll(k, "/", "%2F") }, want: "secret_reflected"},
		{name: "'/' as '%2f' and '=' as '%3D'", secret: slashKey, ctype: "text/plain",
			body: func(k string) string {
				return "key=" + strings.NewReplacer("/", "%2f", "=", "%3D").Replace(k)
			}, want: "secret_reflected"},
		{name: "after a malformed percent-escape", secret: slashKey, ctype: "text/plain",
			body: func(k string) string { return "%zz %4 % key=" + strings.ReplaceAll(k, "/", "%2F") }, want: "secret_reflected"},
		{name: "percent-escaped in the media type", secret: slashKey,
			ctype: "text/" + strings.NewReplacer("/", "%2F", "=", "%3D").Replace(slashKey), want: "secret_reflected"},
		// A JSON echo of a URL that holds the key: JSON escapes the slashes, the URL encodes the plus.
		{name: "\\/ and %2B in the same key", secret: mixKey, ctype: "application/json",
			body: func(k string) string {
				return `{"url":"https:\/\/api.example\/?key=` + strings.NewReplacer("/", `\/`, "+", "%2B").Replace(k) + `"}`
			}, want: "secret_reflected"},
		// A percent-encoded JSON escape: %5C%2F is \/.
		{name: "/ as %5C%2F", secret: slashKey, ctype: "text/plain",
			body: func(k string) string { return "key=" + strings.ReplaceAll(k, "/", "%5C%2F") }, want: "secret_reflected"},
		// An HTML encoder writes '+' as &#43; (Go's html/template) and '&' as &amp;.
		{name: "'+' as '&#43;'", secret: plusKey, ctype: "text/html",
			body: func(k string) string { return "<pre>" + strings.ReplaceAll(k, "+", "&#43;") + "</pre>" }, want: "secret_reflected"},
		{name: "'+' as '&#x2B;'", secret: plusKey, ctype: "text/html",
			body: func(k string) string { return "<pre>" + strings.ReplaceAll(k, "+", "&#x2B;") + "</pre>" }, want: "secret_reflected"},
		{name: "'+' as '&#X2b;'", secret: plusKey, ctype: "text/html",
			body: func(k string) string { return "<pre>" + strings.ReplaceAll(k, "+", "&#X2b;") + "</pre>" }, want: "secret_reflected"},
		{name: "'&' as '&amp;'", secret: ampKey, ctype: "text/html",
			body: func(k string) string { return "<pre>" + strings.ReplaceAll(k, "&", "&amp;") + "</pre>" }, want: "secret_reflected"},
		{name: "the five named references", secret: namedKey, ctype: "text/xml",
			body: func(k string) string {
				return "<v>" + strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(k) + "</v>"
			}, want: "secret_reflected"},
		{name: "after malformed references", secret: plusKey, ctype: "text/html",
			body: func(k string) string {
				return "&#; &#x; &#xZZ; &#99999999; &bogus; &amp &#43 " + strings.ReplaceAll(k, "+", "&#43;")
			}, want: "secret_reflected"},
		// Percent then HTML: %26%2343%3B is &#43;, which is '+'.
		{name: "'+' as '%26%2343%3B'", secret: plusKey, ctype: "text/plain",
			body: func(k string) string { return "key=" + strings.ReplaceAll(k, "+", "%26%2343%3B") }, want: "secret_reflected"},
		// HTML then JSON: &#92;/ is \/, which is '/'.
		{name: "'/' as '&#92;/'", secret: slashKey, ctype: "text/html",
			body: func(k string) string { return "<pre>" + strings.ReplaceAll(k, "/", "&#92;/") + "</pre>" }, want: "secret_reflected"},
		// HTML then percent: &#37;2F is %2F, which is '/'.
		{name: "'/' as '&#37;2F'", secret: slashKey, ctype: "text/html",
			body: func(k string) string { return "<pre>" + strings.ReplaceAll(k, "/", "&#37;2F") + "</pre>" }, want: "secret_reflected"},
		// Malformed references in a page that holds no secret pass as they are.
		{name: "malformed references alone", secret: plusKey, ctype: "text/html",
			body: func(string) string { return "&#; &#x; &#xZZ; &#99999999; &bogus; &amp &#43 &#x110000; &" }},
		// The accepted case: an encoding the server applies on purpose hides nothing it echoes.
		{name: "a base64 echo", secret: slashKey, ctype: "application/json",
			body: func(k string) string { return jsonBody(base64.StdEncoding.EncodeToString([]byte(k))) }},
		{name: "part of the secret escaped", secret: slashKey, ctype: "application/json",
			body: func(k string) string { return jsonBody(strings.ReplaceAll(k[:len(k)-1], "/", `\/`)) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header()["Content-Type"] = []string{tc.ctype}
				if tc.body != nil {
					_, _ = io.WriteString(w, tc.body(echo(r)))
				}
			})
			seams, _ := newGuard(t, testManifest(), srv, publicAddr)
			g := mustNew(t, testManifest(), map[string]string{"API_KEY": tc.secret})
			g.resolve, g.dial, g.roots = seams.resolve, seams.dial, seams.roots
			got := g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil))
			if tc.want != "" {
				wantError(t, got, tc.want)
				return
			}
			if a, _ := decode(t, got); a.Status != 200 {
				t.Fatalf("answer %s", got)
			}
		})
	}
}

// The decoders read one byte of input for at most one byte of output, so each of the ten readings,
// the composed ones included, stays within the response cap.
func TestReadingsDoNotGrow(t *testing.T) {
	for _, in := range []string{``, `\`, `\u`, `\ud83d`, `\ud83d` + `\u0041`, `\udc00`, `%`, `%4`, `%41`, `%5C%2F`, `%5c%5C%2F`, `\%2F`, `\u0025` + `2F`, `\u0063%2F\/`, `plain`,
		`&`, `&#`, `&#;`, `&#0;`, `&#9;`, `&#128;`, `&#2048;`, `&#65536;`, `&#x10FFFF;`, `&#xD800;`, `&#x110000;`, `&#00000000043;`,
		`&amp;`, `&apos;`, `&#37;2F`, `&#92;/`, `%26%2343%3B`, `&#92;&#37;5C%26%2343%3B`} {
		rs := readings([]byte(in))
		if len(rs) > 10 {
			t.Errorf("%q has %d readings, want at most 10", in, len(rs))
		}
		for i, out := range rs {
			if len(out) > len(in) {
				t.Errorf("reading %d of %q answered %q, longer than its input", i, in, out)
			}
		}
	}
}

// A secret with a control character would be refused by the transport at every request, so New
// refuses it and the operator learns at start.
func TestNewRefusesControlCharacter(t *testing.T) {
	m := testManifest()
	for _, v := range []string{testSecret + "\n", "operator\r\nsecret-value-0123456789", "operator\x00secret-value-0123456789", "operator\x7fsecret-value-0123456789"} {
		if _, err := New(m, map[string]string{"API_KEY": v}, testUA); err == nil {
			t.Errorf("New accepted %q", v)
		}
	}
}

// New refuses a secret the scan could miss: one with a space or tab at either end, which the
// transport trims on the wire, and one with no space-separated field of minSecretBytes.
func TestNewRefusesSecretShape(t *testing.T) {
	m := testManifest()
	for _, v := range []string{" " + testSecret, testSecret + " ", "\t" + testSecret, testSecret + "\t", "Bearer short-key", "a b c d e f g h i j k l"} {
		if _, err := New(m, map[string]string{"API_KEY": v}, testUA); err == nil {
			t.Errorf("New accepted %q", v)
		}
	}
	for _, v := range []string{"Bearer " + testSecret, "Token\t" + testSecret, testSecret} {
		if _, err := New(m, map[string]string{"API_KEY": v}, testUA); err != nil {
			t.Errorf("New refused %q: %v", v, err)
		}
	}
}

// A content coding the transport did not undo would hand the guest bytes the scan cannot read.
func TestFetchRefusesContentEncoding(t *testing.T) {
	for _, enc := range []string{"deflate", "br", "identity, gzip"} {
		t.Run(enc, func(t *testing.T) {
			srv := newTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/plain")
				w.Header().Set("Content-Encoding", enc)
				_, _ = io.WriteString(w, "x")
			})
			g, _ := newGuard(t, testManifest(), srv, publicAddr)
			wantError(t, g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)), "bad_response")
		})
	}
}

// A UTF-16 body with no charset, or under a wrong charset=utf-8, carries the key with a NUL
// between its bytes, which the scan of step 11 cannot read. Text and JSON in UTF-8 hold no NUL,
// so a body with one answers bad_response.
func TestFetchRefusesNULByte(t *testing.T) {
	utf16le := func(s string) string {
		var b []byte
		for _, u := range utf16.Encode([]rune(s)) {
			b = binary.LittleEndian.AppendUint16(b, u)
		}
		return string(b)
	}
	for _, tc := range []struct {
		name, ctype string
		body        func(key string) string
	}{
		{name: "a UTF-16LE echo with no charset", ctype: "text/plain",
			body: func(k string) string { return utf16le("you sent " + k) }},
		{name: "a UTF-16LE echo under charset=utf-8", ctype: "text/plain; charset=utf-8",
			body: func(k string) string { return utf16le("you sent " + k) }},
		{name: "one NUL in JSON that echoes nothing", ctype: "application/json",
			body: func(string) string { return "{\"a\":\"b\x00\"}" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header()["Content-Type"] = []string{tc.ctype}
				_, _ = io.WriteString(w, tc.body(r.Header.Get("X-Api-Key")))
			})
			seams, _ := newGuard(t, testManifest(), srv, publicAddr)
			g := mustNew(t, testManifest(), map[string]string{"API_KEY": testSecret})
			g.resolve, g.dial, g.roots = seams.resolve, seams.dial, seams.roots
			wantError(t, g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil)), "bad_response")
		})
	}
}

// A secret shorter than minSecretBytes could match ordinary response text, so New refuses it.
func TestNewRefusesShortSecret(t *testing.T) {
	m := testManifest()
	if _, err := New(m, map[string]string{"API_KEY": strings.Repeat("k", minSecretBytes-1)}, testUA); err == nil {
		t.Fatal("New accepted a 15-byte secret")
	}
	if _, err := New(m, map[string]string{"API_KEY": strings.Repeat("k", minSecretBytes)}, testUA); err != nil {
		t.Fatalf("New refused a 16-byte secret: %v", err)
	}
	// A secret the operator has not set is refused at the request, with not_allowed.
	if _, err := New(m, map[string]string{}, testUA); err != nil {
		t.Fatalf("New refused a manifest whose secret is unset: %v", err)
	}
}

// New keeps its own copy of the secrets, so a node that changes its map leaves calls in flight
// alone.
func TestNewCopiesSecrets(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
	})
	secrets := map[string]string{"API_KEY": testSecret}
	g, _ := newGuard(t, testManifest(), srv, publicAddr)
	g2 := mustNew(t, testManifest(), secrets)
	g2.resolve, g2.dial, g2.roots = g.resolve, g.dial, g.roots
	secrets["API_KEY"] = "a-changed-value-0123456789"
	if a, _ := decode(t, g2.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/", nil, nil))); a.Status != 200 {
		t.Fatalf("answer %+v", a)
	}
	if v := srv.requests()[0].Header.Get("X-Api-Key"); v != testSecret {
		t.Fatalf("X-Api-Key %q, want the value New was given", v)
	}
}

func TestFetchPathPrefix(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
	})
	m := testManifest()
	m.Hosts[0].PathPrefix = "/v1"
	g, rec := newGuard(t, m, srv, publicAddr)
	if a, _ := decode(t, g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+"/v1/now?city=x", nil, nil))); a.Status != 200 {
		t.Fatalf("answer %+v", a)
	}
	for _, path := range []string{"/v2/now", "/v1/%2e%2e/admin", "/v1/../admin", "/v1%2Fadmin", "/v1x", "/"} {
		wantError(t, g.Session().Fetch(ctxFor(t), reqJSON(t, "GET", "https://"+testHost+path, nil, nil)), "not_allowed")
	}
	if n := len(rec.resolves()); n != 1 {
		t.Fatalf("resolved %d times, want once: a refused path reaches no network", n)
	}
	if got := srv.requests()[0].URL.Path; got != "/v1/now" {
		t.Fatalf("server saw %q", got)
	}
}

// TestWireGolden sends the request plugkit writes (plugkit's TestWireGolden pins it) through this
// package's parser, and checks that the answer is the response plugkit decodes.
func TestWireGolden(t *testing.T) {
	req, err := os.ReadFile("../plugkit/testdata/wire/request.json")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../plugkit/testdata/wire/response.json")
	if err != nil {
		t.Fatal(err)
	}
	var body []byte
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"temp":21}`)
	})
	g, _ := newGuard(t, testManifest(), srv, publicAddr)
	got := g.Session().Fetch(ctxFor(t), bytes.TrimSpace(req))
	if string(got) != string(bytes.TrimSpace(want)) {
		t.Fatalf("response\n got %s\nwant %s", got, bytes.TrimSpace(want))
	}
	r := srv.requests()[0]
	if r.Method != "POST" || r.URL.RequestURI() != "/v1/in?x=1" || string(body) != `{"city":"Kelowna"}` ||
		r.Header.Get("Accept") != "application/json" || r.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("server saw %s %s %v body %q", r.Method, r.URL.RequestURI(), r.Header, body)
	}
}
