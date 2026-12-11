// Package browser walks the landing page in headless Chrome against a real gateway, a real agent
// and a stub engine, all in this process: the producer enrolls a computer, a consumer gets a key
// and calls it, the ledger shows the call, and the card turns offline when the agent stops.
//
// It runs only with CT_BROWSER=1, since it starts Chrome:
//
//	cd test/browser && CT_BROWSER=1 go test -v -count=1 ./...
//
// Screenshots of every section and step go to dist/screenshots/ at the repository root.
package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	cdplog "github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
	"github.com/past5/communitytokens.org/web"
)

const (
	domain       = "communitytokens.localhost"
	box          = "sevslaptop"
	model        = "qwen4:35b-a3b"
	offlineAfter = 8 * time.Second // the hub's, shortened from 45 s; above one page refresh
	refresh      = 5 * time.Second // the page's card and ledger refresh
)

type viewport struct {
	name          string
	width, height int64
	scale         float64
	mobile        bool
}

func TestLandingPage(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	for _, vp := range []viewport{
		{name: "1920x1080", width: 1920, height: 1080, scale: 1},
		{name: "390x844", width: 390, height: 844, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) { walk(t, vp) })
	}
}

// site is a gateway on the .localhost domain with its origin on a free port, as
// `ct-gateway serve --domain communitytokens.localhost --origin http://communitytokens.localhost:<port>` runs.
type site struct {
	origin, server string // the page's origin; the address the agent uses
	port           int
	st             *store.Store
	hub            *gateway.Hub
}

func startSite(t *testing.T) *site {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	hub := gateway.NewHub(st, time.Now)
	hub.PingEvery, hub.OfflineAfter = 2*time.Second, offlineAfter
	proxy := gateway.NewProxy(hub)
	proxy.Domain = domain
	gw := gateway.NewGateway(hub, proxy)
	gw.Site = web.Handler()
	srv := httptest.NewUnstartedServer(gw)
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	origin := "http://" + domain + ":" + strconv.Itoa(port)
	if err := gw.SetOrigin(origin); err != nil {
		t.Fatal(err)
	}
	srv.Start()
	t.Cleanup(func() {
		hub.Close()
		srv.CloseClientConnections()
		srv.Close()
		st.Close()
	})
	return &site{origin: origin, server: srv.URL, port: port, st: st, hub: hub}
}

// stubEngine answers Ollama's detection calls and streams a short chat completion with a usage
// report. It exists only in this test.
func stubEngine(t *testing.T) string {
	t.Helper()
	m := http.NewServeMux()
	m.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"version":"0.40.21"}`)
	})
	m.HandleFunc("GET /api/tags", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"models":[{"name":"qwen4:35b-a3b","details":{"parameter_size":"56.8B","quantization_level":"nvfp4"}},`+
			`{"name":"qwen2.5:0.5b","details":{"parameter_size":"494.03M","quantization_level":"Q4_K_M"}}]}`)
	})
	m.HandleFunc("POST /api/show", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Model string }
		json.NewDecoder(r.Body).Decode(&req)
		if req.Model == "qwen4:35b-a3b" {
			io.WriteString(w, `{"model_info":{"qwen3moe.context_length":1048576},"capabilities":["completion","tools","thinking"]}`)
			return
		}
		io.WriteString(w, `{"model_info":{"qwen2.context_length":32768},"capabilities":["completion"]}`)
	})
	m.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Stream bool }
		json.NewDecoder(r.Body).Decode(&req)
		words := []string{"Two ", "screens ", "glow ", "on ", "one ", "street,\n", "a ", "neighbour's ", "laptop ", "answers ", "mine."}
		if !req.Stream {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":%q}}],"usage":{"prompt_tokens":21,"completion_tokens":%d}}`,
				strings.Join(words, ""), len(words))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		f := w.(http.Flusher)
		for _, word := range words {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(60 * time.Millisecond):
			}
			b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]string{"content": word}}}})
			fmt.Fprintf(w, "data: %s\n\n", b)
			f.Flush()
		}
		fmt.Fprintf(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":21,\"completion_tokens\":%d}}\n\n", len(words))
		io.WriteString(w, "data: [DONE]\n\n")
		f.Flush()
	})
	srv := httptest.NewServer(m)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	return srv.URL
}

// enrollOverHTTP enrolls a box through the API as an agent and a browser would, with no agent
// left running: the box exists and is offline.
func enrollOverHTTP(t *testing.T, s *site, name string) {
	t.Helper()
	var inv bytes.Buffer
	if err := gateway.Admin(s.st, []string{"invite", "browser test, " + name}, &inv); err != nil {
		t.Fatal(err)
	}
	post := func(path string, body any, hdr map[string]string, out any) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", s.server+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			msg, _ := io.ReadAll(resp.Body)
			t.Fatalf("%s for %s: %d %s", path, name, resp.StatusCode, msg)
		}
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	var st struct {
		Code          string `json:"code"`
		BrowserSecret string `json:"browser_secret"`
	}
	post("/api/enroll/start", map[string]string{"invite": strings.TrimSpace(inv.String()), "box": name}, nil, &st)
	var rd struct {
		ConfirmCode string `json:"confirm_code"`
	}
	post("/api/enroll/redeem", map[string]any{"code": st.Code, "card": proto.Card{Hostname: "other-" + name,
		Hardware: proto.Hardware{Chip: "Apple M2", MemoryGB: 16, OS: "macOS 15.7.4"},
		Engine:   proto.EngineInfo{Name: "Ollama", Version: "0.40.21"}, Models: []proto.Model{{Name: "qwen2.5:0.5b"}}}}, nil, &rd)
	var cf map[string]any
	post("/api/enroll/confirm", map[string]string{"code": st.Code, "confirm_code": rd.ConfirmCode},
		map[string]string{"X-Browser-Secret": st.BrowserSecret}, &cf)
}

// lockedBuffer collects the agent's output, which its goroutines write.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// tab drives one Chrome tab and records what must not happen on the page.
type tab struct {
	t    *testing.T
	ctx  context.Context
	vp   viewport
	dir  string
	shot int

	mu       sync.Mutex
	problems []string
	urls     []string
	expected []expectedFailure // API errors a step asks for on purpose
}

type expectedFailure struct {
	path   string
	status int64
}

func (p *tab) fail(format string, args ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.problems = append(p.problems, fmt.Sprintf(format, args...))
}

// expect allows one kind of error answer for the rest of the walk: a step that shows an error on
// purpose (a wrong confirmation code, a call to an offline box).
func (p *tab) expect(path string, status int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expected = append(p.expected, expectedFailure{path, status})
}

func (p *tab) isExpected(rawURL string, status int64) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, e := range p.expected {
		if u.Path == e.path && (status == 0 || status == e.status) {
			return true
		}
	}
	return false
}

// listen records console errors, uncaught exceptions, CSP violations and other browser log
// errors, failed requests, error answers, and every URL the page requests.
func (p *tab) listen() {
	failedStatus := regexp.MustCompile(`status of (\d{3})`)
	err := chromedp.Listen(p.ctx, func(ev any) {
		switch e := ev.(type) {
		case *runtime.EventConsoleAPICalled:
			if e.Type == runtime.ConsoleAPICalledTypeError || e.Type == runtime.ConsoleAPICalledTypeAssert {
				var args []string
				for _, a := range e.Args {
					args = append(args, string(a.Value)+a.Description)
				}
				p.fail("console.%s: %s", e.Type, strings.Join(args, " "))
			}
		case *runtime.EventExceptionThrown:
			d := e.ExceptionDetails
			msg := d.Text
			if d.Exception != nil {
				msg += " " + d.Exception.Description
			}
			p.fail("uncaught exception: %s (%s:%d)", msg, d.URL, d.LineNumber)
		case *cdplog.EventEntryAdded:
			en := e.Entry
			if en.Level != cdplog.EntryLevelError {
				if en.Level == cdplog.EntryLevelWarning {
					p.t.Logf("browser warning (%s): %s", en.Source, en.Text)
				}
				return
			}
			if en.Source == cdplog.EntrySourceNetwork {
				if m := failedStatus.FindStringSubmatch(en.Text); m != nil {
					status, _ := strconv.ParseInt(m[1], 10, 64)
					if p.isExpected(en.URL, status) {
						return
					}
				}
			}
			p.fail("browser log error (%s): %s %s", en.Source, en.Text, en.URL)
		case *network.EventRequestWillBeSent:
			p.mu.Lock()
			p.urls = append(p.urls, e.Request.URL)
			p.mu.Unlock()
		case *network.EventResponseReceived:
			if s := e.Response.Status; s >= 400 && !p.isExpected(e.Response.URL, s) {
				p.fail("%d from %s", s, e.Response.URL)
			}
		case *network.EventLoadingFailed:
			if !e.Canceled {
				p.fail("request failed: %s %s (blocked %q)", e.ErrorText, e.Type, e.BlockedReason)
			}
		}
	})
	if err != nil {
		p.t.Fatal(err)
	}
}

func (p *tab) do(what string, steps ...chromedp.Action[chromedp.Void]) {
	p.t.Helper()
	if err := chromedp.Do(p.ctx, steps...); err != nil {
		p.t.Fatalf("%s: %v", what, err)
	}
}

func run[T any](p *tab, what string, a chromedp.Action[T]) T {
	p.t.Helper()
	v, err := chromedp.Run(p.ctx, a)
	if err != nil {
		p.t.Fatalf("%s: %v", what, err)
	}
	return v
}

func (p *tab) text(sel string) string {
	p.t.Helper()
	return strings.TrimSpace(run(p, "text of "+sel, chromedp.TextContent(chromedp.CSS(sel))))
}

// wait polls a JavaScript predicate until it is true, for at most d.
func (p *tab) wait(what, predicate string, d time.Duration) {
	p.t.Helper()
	_, err := chromedp.Run(p.ctx, chromedp.Poll[chromedp.Void](predicate,
		chromedp.WithPollingInterval(100*time.Millisecond), chromedp.WithPollingTimeout(d)))
	if err != nil {
		p.t.Fatalf("waiting %v for %s: %v", d, what, err)
	}
}

// snap saves a screenshot of the element sel, or of the viewport when sel is "".
func (p *tab) snap(name, sel string) {
	p.t.Helper()
	p.shot++
	var a chromedp.Action[[]byte]
	if sel == "" {
		a = chromedp.CaptureScreenshot()
	} else {
		a = chromedp.Screenshot(chromedp.CSS(sel))
	}
	b := run(p, "screenshot "+name, a)
	path := filepath.Join(p.dir, fmt.Sprintf("%s-%02d-%s.png", p.vp.name, p.shot, name))
	if err := os.WriteFile(path, b, 0o644); err != nil {
		p.t.Fatal(err)
	}
	p.t.Logf("screenshot %s", path)
}

func (p *tab) click(sel string) {
	p.t.Helper()
	p.do("click "+sel, chromedp.Click(chromedp.CSS(sel)))
}

func (p *tab) typeInto(sel, s string) {
	p.t.Helper()
	p.do("type into "+sel, chromedp.SendKeys(chromedp.CSS(sel), s))
}

func newTab(t *testing.T, vp viewport) *tab {
	t.Helper()
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.WindowSize(int(vp.width), int(vp.height)))
	actx, cancel := chromedp.NewExecAllocator(context.Background(), opts...)
	t.Cleanup(cancel)
	ctx, cancel := chromedp.NewContext(actx)
	t.Cleanup(cancel)
	ctx, cancelT := context.WithTimeout(ctx, 3*time.Minute)
	t.Cleanup(cancelT)
	dir := filepath.Join("..", "..", "dist", "screenshots")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	old, _ := filepath.Glob(filepath.Join(dir, vp.name+"-*.png"))
	for _, f := range old {
		os.Remove(f)
	}
	p := &tab{t: t, ctx: ctx, vp: vp, dir: dir}
	if err := chromedp.Do(ctx); err != nil { // starts Chrome and opens the tab
		t.Fatal(err)
	}
	p.listen()
	vopts := []chromedp.EmulateViewportOption{chromedp.EmulateScale(vp.scale)}
	if vp.mobile {
		vopts = append(vopts, chromedp.EmulateMobile, chromedp.EmulateTouch)
	}
	p.do("emulate", chromedp.EmulateViewport(vp.width, vp.height, vopts...),
		chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
			// Steady screenshots, and a check that the page honours the setting.
			_, err := cdp.Call(ctx, tg, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{
				Features: []*emulation.MediaFeature{{Name: "prefers-reduced-motion", Value: "reduce"}}})
			if err != nil {
				return err
			}
			// CSP violations also reach the page as events; count them in case the log misses one.
			_, err = cdp.Call(ctx, tg, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
				Source: `window.__csp = []; document.addEventListener("securitypolicyviolation",
					(e) => window.__csp.push(e.violatedDirective + " " + e.blockedURI));`})
			return err
		}))
	return p
}

func walk(t *testing.T, vp viewport) {
	s := startSite(t)
	engineURL := stubEngine(t)
	var inv bytes.Buffer
	if err := gateway.Admin(s.st, []string{"invite", "browser test"}, &inv); err != nil {
		t.Fatal(err)
	}
	invite := strings.TrimSpace(inv.String())

	p := newTab(t, vp)
	p.do("open the page", chromedp.Navigate(s.origin+"/"))
	p.wait("fonts and first refresh", `document.fonts.status === "loaded" && document.querySelector("#rows-body tr") !== null`, 10*time.Second)
	checkPage(t, p)
	p.snap("page-top", "")
	p.snap("header", "header.hero")
	p.snap("how-it-works", "#how-it-works")
	p.snap("share-form", "#share-your-computer")
	p.snap("compute-empty", "#compute-you-can-use")
	p.snap("get-an-api-key", "#get-an-api-key")
	p.snap("ledger-empty", "#usage-ledger")
	p.snap("footer", "footer")

	// Boxes named after page elements: a card must never take a page element's id, or a producer
	// could break key issuance (#accept) or every new card (#card-template) for everyone.
	for _, name := range []string{"accept", "card-template"} {
		enrollOverHTTP(t, s, name)
	}
	p.wait("the two offline cards", `document.querySelector("#box-accept") && document.querySelector("#box-card-template")`, 2*refresh)
	if ok := run(p, "page ids intact", chromedp.Evaluate[bool](`document.querySelectorAll('[id="accept"]').length === 1 &&
		document.getElementById("accept").type === "checkbox" &&
		document.getElementById("card-template").tagName === "TEMPLATE"`)); !ok {
		t.Error("a box name took over a page element's id")
	}

	// Producer: invite, box name and display name; the command; the agent runs it.
	p.typeInto("#invite", invite)
	p.typeInto("#box", box)
	p.typeInto("#display-name", "Studio laptop")
	p.click("#start-button")
	p.wait("the command", `!document.querySelector("#enroll-command").hidden && document.querySelector("#command").textContent !== ""`, 10*time.Second)
	command := p.text("#command")
	prefix := "curl -fsSL " + s.origin + "/install.sh | sh -s -- "
	code, ok := strings.CutPrefix(command, prefix)
	if !ok || code == "" || strings.ContainsAny(code, " ;|&") {
		t.Fatalf("command %q, want %q followed by the code", command, prefix)
	}
	if !strings.Contains(p.text("#waiting-status"), "Checking every 2 seconds") {
		t.Errorf("waiting status %q", p.text("#waiting-status"))
	}
	p.snap("command-waiting", "#share-your-computer")

	cfgDir := t.TempDir()
	out := &lockedBuffer{}
	env := agent.Env{
		ConfigPath: filepath.Join(cfgDir, "config.json"),
		Out:        out,
		EngineURL:  engineURL,
		Hardware: func(context.Context) (proto.Hardware, error) {
			return proto.Hardware{Chip: "Apple M4 Pro", MemoryGB: 48, GPU: "Apple M4 Pro", GPUCores: 20, OS: "macOS 15.7.4", Arch: "arm64"}, nil
		},
		Hostname:  func() string { return "studio-mbp" },
		PollEvery: 500 * time.Millisecond,
		PingEvery: time.Second,
		Silence:   5 * time.Second,
	}
	enrolled := make(chan error, 1)
	go func() { enrolled <- agent.Enroll(context.Background(), env, code, s.server, model) }()
	confirmRE := regexp.MustCompile(`Confirmation code: ([0-9A-HJKMNP-TV-Z]{3}-[0-9A-HJKMNP-TV-Z]{3})`)
	var confirmCode string
	for deadline := time.Now().Add(10 * time.Second); confirmCode == ""; time.Sleep(100 * time.Millisecond) {
		if m := confirmRE.FindStringSubmatch(out.String()); m != nil {
			confirmCode = m[1]
		} else if time.Now().After(deadline) {
			t.Fatalf("no confirmation code in the agent's output:\n%s", out.String())
		}
	}

	p.wait("the machine summary", `!document.querySelector("#enroll-machine").hidden`, 10*time.Second)
	facts := p.text("#machine-facts")
	for _, want := range []string{"studio-mbp", "Apple M4 Pro", "48 GB", "20", "macOS 15.7.4", "Ollama 0.40.21", model, "context 1,048,576"} {
		if !strings.Contains(facts, want) {
			t.Errorf("machine summary %q lacks %q", facts, want)
		}
	}
	p.snap("machine-confirm", "#enroll-machine")

	wrong := "ZZZ-ZZZ"
	if wrong == confirmCode {
		wrong = "YYY-YYY"
	}
	p.expect("/api/enroll/confirm", 403)
	p.typeInto("#confirm-code", wrong)
	p.click("#confirm-button")
	p.wait("the wrong-code message", `document.querySelector("#confirm-message").textContent === "confirmation code does not match"`, 10*time.Second)
	p.snap("wrong-code", "#enroll-machine")
	p.do("clear the code", chromedp.Evaluate[chromedp.Void](`document.querySelector("#confirm-code").value = ""`))
	p.typeInto("#confirm-code", strings.ToLower(confirmCode))
	p.click("#confirm-button")
	p.wait("Your box is live", `!document.querySelector("#enroll-live").hidden`, 10*time.Second)
	if got := p.text("#live-title"); got != "Your box is live" {
		t.Errorf("live title %q", got)
	}
	// The owner key is masked on the screen; Copy copies it without showing it; Show shows it.
	if got := p.text("#owner-key-value"); !regexp.MustCompile(`^ctk_\x{2022}{32}$`).MatchString(got) {
		t.Errorf("owner key on screen %q, want ctk_ and 32 dots", got)
	}
	if got := run(p, "Show pressed", chromedp.AttributeValue(chromedp.CSS("#owner-key-show"), "aria-pressed")); got.Value != "false" {
		t.Errorf("Show aria-pressed %q before a click", got.Value)
	}
	for _, perm := range []string{"clipboard-read", "clipboard-write"} {
		if _, err := chromedp.CallBrowser(p.ctx, cdpbrowser.SetPermission, cdpbrowser.SetPermissionParams{
			Permission: &cdpbrowser.PermissionDescriptor{Name: perm}, Setting: cdpbrowser.PermissionSettingGranted, Origin: s.origin}); err != nil {
			t.Fatal(err)
		}
	}
	p.click(`#owner-key-once button.copy`)
	p.wait("Copied", `document.querySelector("#owner-key-once button.copy").textContent === "Copied"`, 5*time.Second)
	copied := run(p, "clipboard", chromedp.Evaluate[string](`navigator.clipboard.readText()`, chromedp.EvalAwaitPromise))
	if !regexp.MustCompile(`^ctk_[a-z2-7]{32}$`).MatchString(copied) {
		t.Errorf("copied owner key %q", copied)
	}
	if got := p.text("#owner-key-value"); strings.Contains(got, copied[4:]) {
		t.Error("Copy showed the owner key")
	}
	p.snap("box-live", "#enroll-live")
	p.snap("box-live-viewport", "")
	checkCode(t, p)
	p.click("#owner-key-show")
	ownerKey := p.text("#owner-key-value")
	if ownerKey != copied {
		t.Errorf("shown owner key %q, copied %q", ownerKey, copied)
	}
	if got := run(p, "Show pressed", chromedp.AttributeValue(chromedp.CSS("#owner-key-show"), "aria-pressed")); got.Value != "true" {
		t.Errorf("Show aria-pressed %q after a click", got.Value)
	}
	p.click("#owner-key-show")
	if got := p.text("#owner-key-value"); got == ownerKey {
		t.Error("Hide left the owner key on the screen")
	}
	boxURL := "http://" + box + "." + domain + ":" + strconv.Itoa(s.port)
	if got := p.text("#live-address"); got != boxURL {
		t.Errorf("live address %q, want %q", got, boxURL)
	}
	if !strings.Contains(p.text("#enroll-live"), "Save it now: it lets your own calls go first and proves you own this box") {
		t.Error("the owner key lacks its warning")
	}

	select {
	case err := <-enrolled:
		if err != nil {
			t.Fatalf("enroll: %v\n%s", err, out.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("enroll did not end after Confirm:\n%s", out.String())
	}
	runCtx, stopAgent := context.WithCancel(context.Background())
	var runErr error
	ran := make(chan struct{}) // closed when Run returns
	go func() {
		defer close(ran)
		runErr = agent.Run(runCtx, env)
	}()
	t.Cleanup(func() {
		stopAgent()
		<-ran
	})

	card := "#box-" + box
	p.wait("the card online", `document.querySelector("`+card+`")?.dataset.status === "online"`, 2*refresh)
	cardText := p.text(card)
	for _, want := range []string{"Studio laptop", "Online", "Apple M4 Pro, 48 GB memory, 20 GPU cores, macOS 15.7.4", "Ollama 0.40.21",
		model, "56.8B, nvfp4, context 1,048,576", boxURL + "/v1", "0 waiting, 0 running", "0 requests, 0 tokens"} {
		if !strings.Contains(cardText, want) {
			t.Errorf("card %q lacks %q", cardText, want)
		}
	}
	p.snap("card-online", card)
	p.snap("compute-online", "#compute-you-can-use")
	// The agent prints https://<site>/#<box>: the page follows that to the card.
	p.do("follow #"+box, chromedp.Evaluate[chromedp.Void](`location.hash = "#`+box+`"`))
	p.wait("the card scrolled to the top", `Math.abs(document.querySelector("`+card+`").getBoundingClientRect().top) < 60`, 5*time.Second)

	// Consumer: accept the notice, get a key, call the box from the card, find the ledger row.
	p.click("#key-button")
	p.wait("the notice reminder", `document.querySelector("#key-message").textContent.includes("accept the notice")`, 5*time.Second)
	p.click("#accept")
	p.typeInto("#key-label", "phone")
	p.click("#key-button")
	p.wait("the key", `!document.querySelector("#key-result").hidden`, 10*time.Second)
	key := p.text("#key-value")
	if !regexp.MustCompile(`^ctk_[a-z2-7]{32}$`).MatchString(key) {
		t.Errorf("key %q", key)
	}
	curl, python := p.text("#example-curl"), p.text("#example-python")
	for _, want := range []string{"curl " + boxURL + "/v1/chat/completions", "Bearer " + key, `"model": "` + model + `",` + "\n"} {
		if !strings.Contains(curl, want) {
			t.Errorf("curl example %q lacks %q", curl, want)
		}
	}
	for _, want := range []string{`base_url="` + boxURL + `/v1"`, `api_key="` + key + `"`, `model="` + model + `"`} {
		if !strings.Contains(python, want) {
			t.Errorf("Python example %q lacks %q", python, want)
		}
	}
	p.snap("key-issued", "#get-an-api-key")
	checkCode(t, p)

	p.click(card + " button[type=submit]")
	p.wait("the streamed answer", `document.querySelector("`+card+` [data-f=meta]").textContent.includes("completion tokens")`, 15*time.Second)
	answer := p.text(card + " [data-f=answer]")
	if answer != "Two screens glow on one street,\na neighbour's laptop answers mine." {
		t.Errorf("answer %q", answer)
	}
	meta := p.text(card + " [data-f=meta]")
	if !regexp.MustCompile(`^21 prompt and 11 completion tokens, first token in \d+\.\d\d s, \d+\.\d\d s in all\.$`).MatchString(meta) {
		t.Errorf("Try it summary %q", meta)
	}
	p.snap("try-it", card)

	p.wait("the ledger row", `[...document.querySelectorAll("#rows-body tr")].some(r => r.textContent.includes("`+box+`") && r.textContent.includes("200"))`, 10*time.Second)
	row := p.text("#rows-body tr")
	for _, want := range []string{box, model, key[4:10], "21", "11", "200"} {
		if !strings.Contains(row, want) {
			t.Errorf("ledger row %q lacks %q", row, want)
		}
	}
	if totals := p.text("#totals-body"); !strings.Contains(totals, box) || !strings.Contains(totals, "32") {
		t.Errorf("ledger totals %q", totals)
	}
	p.snap("ledger-row", "#usage-ledger")
	p.wait("the card's count", `document.querySelector("`+card+` [data-f=served]").textContent === "1 request, 32 tokens"`, 2*refresh)

	// Stop the agent: the card turns offline, and a call gets the gateway's "box offline".
	stopped := time.Now()
	stopAgent()
	<-ran
	if runErr != nil {
		t.Errorf("run: %v", runErr)
	}
	p.wait("the card offline", `document.querySelector("`+card+`")?.dataset.status === "offline"`, offlineAfter)
	t.Logf("card offline on the page %.1f s after the agent stopped", time.Since(stopped).Seconds())
	if got := p.text(card + " .status"); got != "Offline" {
		t.Errorf("status label %q", got)
	}
	p.expect("/v1/chat/completions", 503)
	p.click(card + " button[type=submit]")
	p.wait("the offline message", `document.querySelector("`+card+` [data-f=meta]").textContent === "box offline"`, 10*time.Second)
	p.snap("card-offline", card)

	// A taken name: the page offers the owner key, which proves the box at start.
	inv.Reset()
	if err := gateway.Admin(s.st, []string{"invite", "browser test, second"}, &inv); err != nil {
		t.Fatal(err)
	}
	p.click("#share-another")
	p.typeInto("#invite", strings.TrimSpace(inv.String()))
	p.click("#start-button")
	p.wait("the taken note", `!document.querySelector("#taken").hidden`, 10*time.Second)
	if got := p.text("#taken .note"); got != "This name is taken. To re-enroll that box, run the command on the computer that serves it, or enter its owner key." {
		t.Errorf("taken note %q", got)
	}
	if typ := run(p, "owner key field type", chromedp.AttributeValue(chromedp.CSS("#owner-key"), "type")); typ.Value != "password" {
		t.Errorf("owner key field type %q", typ.Value)
	}
	p.snap("name-taken", "#enroll-command")
	p.typeInto("#owner-key", ownerKey)
	p.click("#owner-button")
	p.wait("the owner key accepted", `!document.querySelector("#proved").hidden && document.querySelector("#taken").hidden`, 10*time.Second)
	if v := run(p, "owner key field", chromedp.Value(chromedp.CSS("#owner-key"))); v != "" {
		t.Error("the owner key stays in its field after it was used")
	}
	p.snap("owner-key-accepted", "#enroll-command")

	// Five wrong confirmation codes expire the enrollment: the server's message and Start again.
	code, ok = strings.CutPrefix(p.text("#command"), prefix)
	if !ok {
		t.Fatalf("command %q", p.text("#command"))
	}
	redeem, _ := json.Marshal(map[string]any{"code": code, "card": proto.Card{Hostname: "studio-mbp",
		Hardware: proto.Hardware{Chip: "Apple M4 Pro", MemoryGB: 48, OS: "macOS 15.7.4"},
		Engine:   proto.EngineInfo{Name: "Ollama", Version: "0.40.21"}, Models: []proto.Model{{Name: model}}}})
	resp, err := http.Post(s.server+"/api/enroll/redeem", "application/json", bytes.NewReader(redeem))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("redeem: %d", resp.StatusCode)
	}
	p.wait("the machine summary again", `!document.querySelector("#enroll-machine").hidden`, 10*time.Second)
	for i := 1; i <= 5; i++ {
		p.do("clear the code", chromedp.Evaluate[chromedp.Void](`document.querySelector("#confirm-code").value = ""`))
		p.typeInto("#confirm-code", wrong)
		p.click("#confirm-button")
		p.wait(fmt.Sprintf("wrong code %d", i), `document.querySelector("#confirm-message").textContent.startsWith("confirmation code does not match") &&
			!document.querySelector("#confirm-button").disabled`, 10*time.Second)
	}
	p.wait("Start again", `!document.querySelector("#enroll-expired").hidden`, 10*time.Second)
	if got := p.text("#expired-message"); got != "confirmation code does not match: that was the fifth wrong code, so this enrollment has expired; start again" {
		t.Errorf("expired message %q", got)
	}
	p.snap("expired-start-again", "#share-your-computer")
	p.click("#start-again")
	p.wait("the form again", `document.querySelector("#enroll-expired").hidden && document.querySelector("#enroll-machine").hidden`, 5*time.Second)

	p.snap("page-full", "body")
	checkNames(t, p)
	checkCode(t, p)

	if !strings.Contains(out.String(), "stopped: "+box+" is offline") {
		t.Errorf("agent output lacks the stop line:\n%s", out.String())
	}
	csp := run(p, "CSP violations", chromedp.Evaluate[[]string](`window.__csp`))
	for _, v := range csp {
		p.fail("CSP violation: %s", v)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, u := range p.urls {
		pu, err := url.Parse(u)
		if err != nil || pu.Scheme == "data" {
			continue
		}
		if h := pu.Host; h != domain+":"+strconv.Itoa(s.port) && h != box+"."+domain+":"+strconv.Itoa(s.port) {
			p.problems = append(p.problems, "request to another site: "+u)
		}
	}
	for _, pr := range p.problems {
		t.Error(pr)
	}
	t.Logf("%d requests, all to %s and %s", len(p.urls), domain, box+"."+domain)
}

// checkPage checks the layout rules the screenshots cannot prove: the fonts are the self-hosted
// ones, text is large enough for the room, the phone layout has one column and no sideways
// scroll, and every control has a name.
func checkPage(t *testing.T, p *tab) {
	t.Helper()
	fonts := run(p, "fonts", chromedp.Evaluate[[]string](
		`[...document.fonts].filter(f => f.status === "loaded").map(f => f.family.replace(/"/g, "") + " " + f.style)`))
	for _, want := range []string{"Instrument Sans normal", "Instrument Serif normal", "Instrument Serif italic"} {
		if !strings.Contains(strings.Join(fonts, ","), want) {
			t.Errorf("fonts loaded %q, want %q", fonts, want)
		}
	}
	size := run(p, "body font size", chromedp.Evaluate[float64](`parseFloat(getComputedStyle(document.body).fontSize)`))
	h1 := run(p, "h1 weight", chromedp.Evaluate[string](`getComputedStyle(document.querySelector("h1")).fontWeight`))
	if h1 != "400" {
		t.Errorf("h1 font-weight %s: Instrument Serif is set at one weight", h1)
	}
	if p.vp.width >= 1920 && size < 20 {
		t.Errorf("body text %.1f px at %d wide, want at least 20", size, p.vp.width)
	}
	if p.vp.mobile {
		if size < 16 {
			t.Errorf("body text %.1f px on a phone", size)
		}
		over := run(p, "sideways scroll", chromedp.Evaluate[float64](`document.documentElement.scrollWidth - window.innerWidth`))
		if over > 0 {
			t.Errorf("the page scrolls sideways by %.0f px on a phone", over)
		}
		cols := run(p, "grid columns", chromedp.Evaluate[[]string](
			`[".cards", ".steps", ".fields"].map(s => getComputedStyle(document.querySelector(s)).gridTemplateColumns)`))
		for _, c := range cols {
			if strings.Contains(strings.TrimSpace(c), " ") {
				t.Errorf("a grid has more than one column on a phone: %q", cols)
			}
		}
	}
	checkNames(t, p)
}

// checkCode checks what the room reads: at 1920 wide the command, keys, addresses and examples
// are at least 20 px; at every size no code block, table or the page itself is cut off sideways.
func checkCode(t *testing.T, p *tab) {
	t.Helper()
	if p.vp.width >= 1920 {
		small := run(p, "code sizes", chromedp.Evaluate[[]string](`[...document.querySelectorAll(".code")]
			.map(el => [el.id || el.className, parseFloat(getComputedStyle(el).fontSize)])
			.filter(([, size]) => size < 20).map(([id, size]) => id + " " + size + "px")`))
		if len(small) > 0 {
			t.Errorf("code under 20 px at %d wide: %q", p.vp.width, small)
		}
	}
	cut := run(p, "cut off", chromedp.Evaluate[[]string](`[...document.querySelectorAll(".code, .table-wrap, .answer")]
		.filter(el => el.offsetParent !== null && el.scrollWidth > el.clientWidth + 1)
		.map(el => (el.id || el.className) + " " + el.scrollWidth + ">" + el.clientWidth)
		.concat(document.documentElement.scrollWidth > window.innerWidth ? ["page " + document.documentElement.scrollWidth] : [])`))
	if len(cut) > 0 {
		t.Errorf("cut off sideways at %s: %q", p.vp.name, cut)
	}
}

// checkNames checks that every control on the page has an accessible name: a label, an
// aria-label or its own text.
func checkNames(t *testing.T, p *tab) {
	t.Helper()
	unnamed := run(p, "control names", chromedp.Evaluate[[]string](`[...document.querySelectorAll("button, input, select, textarea, a[href]")]
		.filter(el => !(el.closest("template")))
		.filter(el => {
			const label = el.labels && el.labels.length ? el.labels[0].textContent.trim() : "";
			return !(label || el.getAttribute("aria-label") || el.getAttribute("aria-labelledby") || el.textContent.trim());
		})
		.map(el => el.outerHTML.slice(0, 80))`))
	if len(unnamed) > 0 {
		t.Errorf("controls without a name: %q", unnamed)
	}
}
