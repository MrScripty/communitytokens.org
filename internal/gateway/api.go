package gateway

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

const (
	enrollTTL          = 10 * time.Minute // an enrollment code's life, and the box token window after Confirm
	defaultKeyRate     = 5                // consumer keys per client address per hour, until admin key-rate
	maxJSONBody        = 64 << 10
	maxRedeemBody      = 1 << 20 // a redeem carries the machine's card
	maxNote            = 64      // runes kept of a display name or key label
	defaultLedgerLimit = 50
	maxLedgerLimit     = 500

	settingKeysPaused = "keys_paused" // "1" while admin pause-keys is on
	settingKeyRate    = "key_rate"    // keys per address per hour, set by admin key-rate
)

// Gateway is the public listener's top-level handler. Requests for the apex domain or www get the
// site: the enrollment and key APIs, cards, the ledger, downloads, the landing page and
// /agent/connect. Every other host is a box, served by the Proxy. Internal routes are served only
// by Internal, on a separate listener.
type Gateway struct {
	Site  http.Handler // the landing page; nil answers 404
	DLDir string       // install.sh and the agent binaries, served at /install.sh and /dl/{file}; "" serves none

	// scheme and port of the site's public URL, set by SetOrigin: the site is
	// scheme://<domain>[:port] and each box scheme://<box>.<domain>[:port]. "" is https, no port.
	scheme, port string

	hub   *Hub
	proxy *Proxy
	st    *store.Store
	now   func() time.Time
	mux   *http.ServeMux
}

// NewGateway returns the gateway for h and p, sharing their store, clock and domain.
func NewGateway(h *Hub, p *Proxy) *Gateway {
	g := &Gateway{hub: h, proxy: p, st: h.st, now: h.now, mux: http.NewServeMux()}
	m := g.mux
	m.HandleFunc("POST /api/enroll/start", g.enrollStart)
	m.HandleFunc("POST /api/enroll/redeem", g.enrollRedeem)
	m.HandleFunc("GET /api/enroll/status", g.enrollStatus)
	m.HandleFunc("POST /api/enroll/confirm", g.enrollConfirm)
	m.HandleFunc("GET /api/enroll/token", g.enrollToken)
	m.HandleFunc("POST /api/keys", g.issueKey)
	m.HandleFunc("GET /api/boxes", g.listCards)
	m.HandleFunc("GET /api/boxes/{name}", g.getCard)
	m.HandleFunc("GET /api/ledger", g.ledger)
	m.HandleFunc("GET /install.sh", g.installScript)
	m.HandleFunc("GET /dl/{file}", g.download)
	m.HandleFunc("/agent/connect", h.ServeAgent)
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { writeError(w, http.StatusNotFound, "not found") })
	m.HandleFunc("/internal/", http.NotFound) // never the site's, whatever the site serves
	m.HandleFunc("/", g.site)
	return g
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !g.isApex(r) {
		g.proxy.ServeHTTP(w, r)
		return
	}
	hd := w.Header()
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", g.csp())
	hd.Set("Referrer-Policy", "no-referrer")
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Cache-Control", "no-store") // responses carry secrets shown once
	}
	g.mux.ServeHTTP(w, r)
}

// Internal is the handler for the internal listener (127.0.0.1:8081): Caddy's on-demand TLS ask.
// Caddy's proxied requests also arrive from 127.0.0.1, so this never shares the public listener.
func (g *Gateway) Internal() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /internal/tls-ask", g.tlsAsk)
	return m
}

// isApex reports whether r is for the site: the apex domain or www. For local runs, an IP address
// or localhost is the site too, unless X-CT-Box names a box.
func (g *Gateway) isApex(r *http.Request) bool {
	host := strings.ToLower(r.Host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(host, ".")
	if d := g.proxy.Domain; host == d || host == "www."+d {
		return true
	}
	return (net.ParseIP(host) != nil || host == "localhost") && r.Header.Get("X-CT-Box") == ""
}

func (g *Gateway) site(w http.ResponseWriter, r *http.Request) {
	if g.Site == nil {
		http.NotFound(w, r)
		return
	}
	g.Site.ServeHTTP(w, r)
}

// SetOrigin sets the site's public URL: http or https on the gateway's domain, with an optional
// port, as `ct-gateway serve --origin` gives it. Boxes are then served at
// scheme://<box>.<domain>[:port]; the install command, the boxes' allowed origin and the page's
// connect-src follow. A default port is dropped, as a browser's Origin header drops it.
func (g *Gateway) SetOrigin(origin string) error {
	bad := func(why string) error { return fmt.Errorf("origin %q: %s", origin, why) }
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil {
		return bad(err.Error())
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return bad("must start with https:// or http://")
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return bad("must be scheme://host[:port] with nothing after it")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host != g.proxy.Domain {
		return bad("its host must be the domain, " + g.proxy.Domain)
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return bad("port must be a number from 1 to 65535")
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return bad("port must be a number from 1 to 65535")
	}
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	g.scheme, g.port = scheme, port
	g.proxy.AllowOrigin = g.baseURL()
	return nil
}

// hostURL is scheme://host[:port] on the site's scheme and port.
func (g *Gateway) hostURL(host string) string {
	scheme := g.scheme
	if scheme == "" {
		scheme = "https"
	}
	if g.port != "" {
		host = net.JoinHostPort(host, g.port)
	}
	return scheme + "://" + host
}

// baseURL is the site's public URL, used in the install command.
func (g *Gateway) baseURL() string { return g.hostURL(g.proxy.Domain) }

// boxURL is a box's public URL; its API is at boxURL + "/v1".
func (g *Gateway) boxURL(name string) string { return g.hostURL(name + "." + g.proxy.Domain) }

// csp is the site's Content-Security-Policy: every resource from the site itself, and calls to
// the boxes, which the page's Try it makes from the browser.
func (g *Gateway) csp() string {
	return "default-src 'self'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; " +
		"connect-src 'self' " + g.hostURL("*."+g.proxy.Domain) + "; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
}

// tlsAsk answers Caddy before it gets a certificate on demand: 200 for the apex, www and every
// enrolled box name, 404 for anything else.
func (g *Gateway) tlsAsk(w http.ResponseWriter, r *http.Request) {
	d := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.URL.Query().Get("domain"))), ".")
	apex := g.proxy.Domain
	if d == apex || d == "www."+apex {
		w.WriteHeader(http.StatusOK)
		return
	}
	if name, ok := strings.CutSuffix(d, "."+apex); ok && validBoxName(name) {
		_, err := g.st.GetBox(name)
		if err == nil {
			w.WriteHeader(http.StatusOK)
			return
		}
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("tls-ask: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
	w.WriteHeader(http.StatusNotFound)
}

// clientIP is the address a request came from. Behind Caddy (a request from loopback) it is the
// last X-Forwarded-For entry, the one Caddy appended; a client can forge the entries before it.
// From anywhere else X-Forwarded-For is ignored.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			entries := strings.Split(xff, ",")
			if fwd := net.ParseIP(strings.TrimSpace(entries[len(entries)-1])); fwd != nil {
				return fwd.String()
			}
		}
	}
	return host
}

// Secrets are random bytes in lowercase base32 behind a prefix secret scanners can recognise.
const (
	prefixKey    = "ctk_" // consumer and owner keys
	prefixToken  = "ctt_" // box tokens
	prefixSecret = "cts_" // enrollment browser and redeem secrets
	prefixInvite = "cti_" // producer invites
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func randomB32(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail on supported systems
	}
	return strings.ToLower(b32.EncodeToString(b))
}

// newSecret is 32 random bytes (52 characters) behind prefix; an enrollment code has no prefix.
func newSecret(prefix string) string { return prefix + randomB32(32) }

// newKey is ctk_ plus 32 base32 characters (20 random bytes). Its label is the 6 after ctk_.
func newKey() string { return prefixKey + randomB32(20) }

func keyLabel(key string) string { return key[len(prefixKey) : len(prefixKey)+6] }

func newKeyID() string { return "key_" + randomB32(10) }

// secretOK compares a presented secret with a stored hash in constant time.
func secretOK(presented, storedHash string) bool {
	if presented == "" || storedHash == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hashSecret(presented)), []byte(storedHash)) == 1
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// decodeJSON reads a JSON body of at most limit bytes into v, or writes the error and returns false.
// Every state-changing apex POST reads its body here, so each one takes only Content-Type
// application/json (415 otherwise): another site's page can send a text/plain, form or multipart
// body without the browser asking first, while a JSON one needs a CORS preflight, which the apex
// never grants.
func decodeJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return false
	}
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		writeError(w, http.StatusRequestEntityTooLarge, "request too large")
	case err != nil:
		writeError(w, http.StatusBadRequest, "request body must be a JSON object")
	default:
		return true
	}
	return false
}

// internalError logs what failed (never a secret: callers pass store errors) and answers 500.
func internalError(w http.ResponseWriter, what string, err error) {
	log.Printf("%s: %v", what, err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

// clip trims s and keeps at most maxNote runes.
func clip(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > maxNote {
		s = string(r[:maxNote])
	}
	return s
}

// keyRate is the per-address keys an hour, from the database so admin key-rate applies live.
func (g *Gateway) keyRate() (int, error) {
	v, err := g.st.Setting(settingKeyRate)
	if err != nil || v == "" {
		return defaultKeyRate, err
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return defaultKeyRate, nil
	}
	return n, nil
}

// issueKey issues a consumer key once the consumer accepts the notice. Limits: admin pause-keys,
// and key_rate keys an hour from one client address.
func (g *Gateway) issueKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Accept bool   `json:"accept"`
		Label  string `json:"label"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	if !req.Accept {
		writeError(w, http.StatusBadRequest, "accept the notice to get a key")
		return
	}
	paused, err := g.st.Setting(settingKeysPaused)
	if err != nil {
		internalError(w, "keys", err)
		return
	}
	if paused == "1" {
		writeError(w, http.StatusServiceUnavailable, "key issuance is paused")
		return
	}
	rate, err := g.keyRate()
	if err != nil {
		internalError(w, "keys", err)
		return
	}
	now := g.now()
	key := newKey()
	k := store.Key{ID: newKeyID(), Label: keyLabel(key), Hash: hashSecret(key), CreatedAt: now, IP: clientIP(r), Note: clip(req.Label)}
	ok, err := g.st.InsertKeyLimited(k, now.Add(-time.Hour), rate)
	if err != nil {
		internalError(w, "keys", err)
		return
	}
	if !ok {
		writeError(w, http.StatusTooManyRequests, "key limit reached: "+strconv.Itoa(rate)+" keys an hour from one address")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"key": key, "key_id": k.ID, "label": k.Label})
}

// Card JSON. The hostname (a machine id input), the engine's URL and ThinkOff stay private.
type cardView struct {
	Name         string       `json:"name"`
	Address      string       `json:"address"`
	APIBase      string       `json:"api_base"`
	DisplayName  string       `json:"display_name"` // declared by the producer
	Description  string       `json:"description"`  // declared by the producer
	Status       string       `json:"status"`       // online or offline
	LastSeen     *time.Time   `json:"last_seen"`
	HoursOnline  float64      `json:"hours_online"`
	Queue        int          `json:"queue"`
	InFlight     int          `json:"in_flight"`
	Hardware     hardwareView `json:"hardware"` // detected by the agent
	Engine       engineView   `json:"engine"`   // detected by the agent
	Models       []modelView  `json:"models"`   // detected from the engine
	AgentVersion string       `json:"agent_version"`
	Usage        totalsView   `json:"usage"` // from the ledger: 2xx rows since the box was created
	Test         bool         `json:"test"`
}

type hardwareView struct {
	Chip     string `json:"chip"`
	MemoryGB int    `json:"memory_gb"`
	GPU      string `json:"gpu"`
	GPUCores int    `json:"gpu_cores"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
}

type engineView struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type modelView struct {
	Name          string `json:"name"`
	Parameters    string `json:"parameters"`
	Quantization  string `json:"quantization"`
	ContextLength int    `json:"context_length"`
}

// totalsView counts served requests (2xx rows) and the tokens the engine reported for them.
type totalsView struct {
	Box              string `json:"box,omitempty"`
	Requests         int    `json:"requests_served"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	Tokens           int64  `json:"tokens_served"`
}

func totalsOf(t store.Totals) totalsView {
	return totalsView{Box: t.Box, Requests: t.Requests, PromptTokens: t.PromptTokens,
		CompletionTokens: t.CompletionTokens, Tokens: t.PromptTokens + t.CompletionTokens}
}

func hardwareOf(h proto.Hardware) hardwareView {
	return hardwareView{Chip: h.Chip, MemoryGB: h.MemoryGB, GPU: h.GPU, GPUCores: h.GPUCores, OS: h.OS, Arch: h.Arch}
}

func modelsOf(ms []proto.Model) []modelView {
	out := make([]modelView, 0, len(ms))
	for _, m := range ms {
		out = append(out, modelView{Name: m.Name, Parameters: m.Parameters, Quantization: m.Quantization, ContextLength: m.ContextLength})
	}
	return out
}

func isTest(box string) bool { return strings.HasPrefix(box, "test-") }

// cards returns the cards of the enabled boxes keep accepts, online first, then by name.
func (g *Gateway) cards(keep func(store.Box) bool) ([]cardView, error) {
	boxes, err := g.st.ListBoxes()
	if err != nil {
		return nil, err
	}
	totals, err := g.st.BoxTotals()
	if err != nil {
		return nil, err
	}
	now := g.now()
	conns, err := g.st.ConnectionStats(now)
	if err != nil {
		return nil, err
	}
	out := []cardView{}
	for _, b := range boxes {
		if b.Disabled || !keep(b) {
			continue
		}
		var c proto.Card
		if b.CardJSON != "" {
			if err := json.Unmarshal([]byte(b.CardJSON), &c); err != nil {
				log.Printf("box %s: card: %v", b.Name, err)
			}
		}
		cs := conns[b.Name]
		v := cardView{Name: b.Name, Address: g.boxURL(b.Name), APIBase: g.boxURL(b.Name) + "/v1",
			DisplayName: b.DisplayName, Description: b.Description, Status: "offline",
			HoursOnline: math.Round(cs.Online.Hours()*100) / 100, Queue: g.hub.Queue(b.Name),
			InFlight: g.hub.running(b.Name), Hardware: hardwareOf(c.Hardware),
			Engine: engineView{Name: c.Engine.Name, Version: c.Engine.Version}, Models: modelsOf(c.Models),
			AgentVersion: c.AgentVersion, Usage: totalsOf(totals[b.Name]), Test: isTest(b.Name)}
		v.Usage.Box = ""
		if g.hub.Online(b.Name) {
			v.Status = "online"
			if seen := g.hub.lastSeen(b.Name); !seen.IsZero() {
				seen = seen.UTC()
				v.LastSeen = &seen
			}
		} else {
			v.LastSeen = cs.Disconnected
		}
		out = append(out, v)
	}
	slices.SortStableFunc(out, func(a, b cardView) int {
		if (a.Status == "online") != (b.Status == "online") {
			if a.Status == "online" {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

// listCards serves the cards; test boxes only with include_test=1.
func (g *Gateway) listCards(w http.ResponseWriter, r *http.Request) {
	withTest := includeTest(r)
	cs, err := g.cards(func(b store.Box) bool { return withTest || !isTest(b.Name) })
	if err != nil {
		internalError(w, "cards", err)
		return
	}
	writeJSON(w, http.StatusOK, cs)
}

// getCard serves one box's card, a test box's too.
func (g *Gateway) getCard(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	cs, err := g.cards(func(b store.Box) bool { return b.Name == name })
	if err != nil {
		internalError(w, "card", err)
		return
	}
	if len(cs) == 0 {
		writeError(w, http.StatusNotFound, "unknown box")
		return
	}
	writeJSON(w, http.StatusOK, cs[0])
}

func includeTest(r *http.Request) bool {
	v := r.URL.Query().Get("include_test")
	return v == "1" || v == "true"
}

// ledgerRowView is one public ledger row: counts and timings, never text, and the key's label.
type ledgerRowView struct {
	ID               string    `json:"id"`
	TS               time.Time `json:"ts"`
	Box              string    `json:"box"`
	Model            string    `json:"model"`
	Key              string    `json:"key"`
	PromptTokens     *int      `json:"prompt_tokens"`
	CompletionTokens *int      `json:"completion_tokens"`
	TTFTMS           *int      `json:"ttft_ms_including_queue"` // from arrival at the gateway
	DurationMS       int       `json:"duration_ms"`
	Status           int       `json:"status"`
	Test             bool      `json:"test"`
}

// ledger serves the newest rows (limit, default 50) and totals per box. Every call has a row with
// its status; totals count only 2xx rows. Test boxes only with include_test=1.
func (g *Gateway) ledger(w http.ResponseWriter, r *http.Request) {
	limit := defaultLedgerLimit
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 {
		limit = min(n, maxLedgerLimit)
	}
	withTest := includeTest(r)
	rows, err := g.st.LedgerRows(limit, withTest)
	if err != nil {
		internalError(w, "ledger", err)
		return
	}
	totals, err := g.st.LedgerTotals(withTest)
	if err != nil {
		internalError(w, "ledger", err)
		return
	}
	var resp struct {
		Rows   []ledgerRowView `json:"rows"`
		Totals struct {
			All   totalsView   `json:"all"`
			Boxes []totalsView `json:"boxes"`
		} `json:"totals"`
	}
	resp.Rows = make([]ledgerRowView, 0, len(rows))
	for _, u := range rows {
		resp.Rows = append(resp.Rows, ledgerRowView{ID: u.ID, TS: u.TS, Box: u.Box, Model: u.Model, Key: u.KeyLabel,
			PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, TTFTMS: u.TTFTMS,
			DurationMS: u.DurationMS, Status: u.Status, Test: u.Test})
	}
	resp.Totals.Boxes = make([]totalsView, 0, len(totals))
	var all store.Totals
	for _, t := range totals {
		resp.Totals.Boxes = append(resp.Totals.Boxes, totalsOf(t))
		all.Requests += t.Requests
		all.PromptTokens += t.PromptTokens
		all.CompletionTokens += t.CompletionTokens
	}
	resp.Totals.All = totalsOf(all)
	writeJSON(w, http.StatusOK, resp)
}

var dlName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func (g *Gateway) installScript(w http.ResponseWriter, r *http.Request) {
	g.serveFile(w, r, "install.sh")
}

func (g *Gateway) download(w http.ResponseWriter, r *http.Request) {
	g.serveFile(w, r, r.PathValue("file"))
}

// serveFile serves one regular file from DLDir. The name is one path element (the mux hands over
// "../x" for /dl/..%2Fx, so it is checked here), and os.Root refuses anything, symlinks included,
// that resolves outside the directory.
func (g *Gateway) serveFile(w http.ResponseWriter, r *http.Request, name string) {
	if g.DLDir == "" || !dlName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(g.DLDir)
	if err != nil {
		log.Printf("downloads: %v", err)
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	ct := "application/octet-stream"
	if strings.HasSuffix(name, ".sh") || strings.HasSuffix(name, ".txt") || name == "SHA256SUMS" {
		ct = "text/plain; charset=utf-8"
	}
	w.Header().Set("Content-Type", ct)
	http.ServeContent(w, r, name, fi.ModTime(), f)
}
