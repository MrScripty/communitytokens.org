package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/chromedp"
)

// TestLiveWalk walks the onboarding against the deployed site, with nothing simulated. A producer
// in a fresh headless Chrome at 1440x900 enters an invite made over SSH, gets the command, copies
// it and runs it with an empty HOME in a session of its own, with no terminal (it installs the
// agent, which has no terminal to ask "Share which model?" and enrolls this computer with the
// model its engine lists first), types the confirmation code the agent prints, presses Confirm
// and sees the box live. A consumer in a second fresh Chrome at 390x844 gets a key, opens the
// messenger with it, sends one message on the box's own messenger and watches the answer stream,
// and opens the dashboard. Between the two, the agent is frozen (SIGSTOP, as a sleeping laptop)
// until the gateway marks the box offline, then thawed until it is back.
//
// The box is test-walk-1: test boxes are hidden from the cards, the totals and the dashboard's
// console. Whatever happens, the walk stops the agent, releases the name and disables the keys it
// made. Every secret is cut to its first characters in the screenshots and the saved terminal
// output.
//
// It runs only with CT_LIVE=1, since it changes the live site, and needs SSH to the gateway
// (deploy/admin.sh) and an engine on this computer:
//
//	CT_LIVE=1 go test -v -count=1 -run TestLiveWalk -timeout 20m ./test/browser/
//	python3 ../e2e/walk_gif.py ../../dist/walk
//
// Screenshots, the terminal output and frames.tsv go to dist/walk/; walk_gif.py makes walk.gif.
func TestLiveWalk(t *testing.T) {
	if os.Getenv("CT_LIVE") != "1" {
		t.Skip("set CT_LIVE=1 to walk the live site: it enrolls a test box on https://communitytokens.org")
	}
	w := newLiveWalk(t)

	if st, code := w.card(); code != http.StatusNotFound {
		t.Logf("%s is left from an earlier run (%s, %d); releasing it", liveBox, st, code)
		w.admin("release-name", liveBox)
	}
	invite := w.admin("invite", "live walk "+liveBox)
	if !regexp.MustCompile(`^cti_[a-z2-7]+$`).MatchString(invite) {
		t.Fatalf("invite has an unexpected form")
	}
	w.secret(invite)
	w.started = true

	// ---- Producer, at 1440x900 ----
	p := w.newTab(viewport{name: "producer", width: 1440, height: 900, scale: 1})
	w.grantClipboard(p)
	p.do("open the page", chromedp.Navigate(liveSite+"/"))
	p.wait("fonts", `document.fonts.status === "loaded"`, 20*time.Second)
	w.shot(p, "landing", "", 2500, "communitytokens.org")
	p.do("go to Share your computer", chromedp.ScrollIntoView(chromedp.CSS("#share-your-computer")))
	behindDoor(p, "share")
	p.next()
	p.typeInto("#invite", invite)
	p.next()
	p.typeInto("#box", liveBox)
	p.typeInto("#display-name", "Walk test")
	p.typeInto("#location", "Vancouver")
	w.shot(p, "share-form", "#share-your-computer", 2500, "Producer: the invite, a box name, a title and a city")
	p.click("#start-button")
	w.wait(p, "the command", `!document.querySelector("#enroll-command").hidden && document.querySelector("#command").textContent !== ""`, 20*time.Second)
	command := p.text("#command")
	m := regexp.MustCompile(`^curl -fsSL ` + regexp.QuoteMeta(liveSite) + `/install\.sh \| sh -s -- ([a-z2-7]+)$`).FindStringSubmatch(command)
	if m == nil {
		t.Fatalf("the command has an unexpected form")
	}
	w.secret(m[1])
	p.click(`#enroll-command .copyable button.copy`)
	w.wait(p, "Copied", `document.querySelector("#enroll-command .copyable button.copy").textContent === "Copied"`, 5*time.Second)
	copied := run(p, "clipboard", chromedp.Evaluate[string](`navigator.clipboard.readText()`, chromedp.EvalAwaitPromise))
	if copied != command {
		t.Fatalf("the copied command differs from the one on the page")
	}
	w.shot(p, "command", "#share-your-computer", 3000, "Producer: copy the command and run it on the computer to share")

	// The command, as copied, in a shell with an empty home folder: install.sh downloads the agent,
	// checks it, enrolls (the agent prints the confirmation code), then runs it.
	tStart := time.Now()
	agentOut := w.runCommand(copied)
	confirmRE := regexp.MustCompile(`Confirmation code: ([0-9A-HJKMNP-TV-Z]{3}-[0-9A-HJKMNP-TV-Z]{3})`)
	var confirm string
	for deadline := time.Now().Add(3 * time.Minute); confirm == ""; pause(context.WithoutCancel(t.Context()), 100*time.Millisecond) {
		if mm := confirmRE.FindStringSubmatch(agentOut.String()); mm != nil {
			confirm = mm[1]
		} else if time.Now().After(deadline) || w.cmdDone() {
			t.Fatalf("no confirmation code from the command:\n%s", w.masked(agentOut.String()))
		}
	}
	w.secret(confirm)
	tCode := time.Since(tStart)
	w.terminal("terminal-confirmation-code", agentOut.String(), 4000, "Producer's terminal: the agent installs, lists the models and prints a confirmation code")
	// With no terminal in its session, the agent cannot ask and shares the model listed first.
	first := regexp.MustCompile(`(?m)^  1\. (\S+): `).FindStringSubmatch(agentOut.String())
	if first == nil {
		t.Fatalf("the agent listed no models:\n%s", w.masked(agentOut.String()))
	}
	// From the release after 81f05ce, the Sharing line names the context the card reports.
	if want := regexp.MustCompile(`Share which model\? \[1\] 1 \(no terminal to ask\)\nSharing ` + regexp.QuoteMeta(first[1]) +
		`(: context \d+ \((served|model maximum)\))?\.\n`); !want.MatchString(agentOut.String()) {
		t.Errorf("the agent's model question: want %q in\n%s", want, w.masked(agentOut.String()))
	}

	w.wait(p, "the machine summary", `!document.querySelector("#enroll-machine").hidden`, 20*time.Second)
	tMachine := time.Since(tStart)
	facts := p.text("#machine-facts")
	t.Logf("machine summary: %s", strings.Join(strings.Fields(facts), " "))
	// The model's details end with its context and what that figure is, inside one pair of brackets.
	if !regexp.MustCompile(regexp.QuoteMeta(first[1])+` \([^()]*, context [0-9,]+, (served|model maximum)\)`).MatchString(facts) ||
		strings.Contains(facts, "))") {
		t.Errorf("machine summary's model line is not in the form %q", first[1]+" (..., context N, served|model maximum)")
	}
	w.shot(p, "machine", "#enroll-machine", 3000, "Producer: the page shows the computer that ran the command")
	p.typeInto("#confirm-code", confirm)
	w.shot(p, "confirm-typed", "#enroll-machine", 2000, "Producer: type the confirmation code, then Confirm")
	p.click("#confirm-button")
	w.wait(p, "Your computer has joined", `!document.querySelector("#enroll-live").hidden`, 20*time.Second)
	tConfirmed := time.Since(tStart)
	if got := p.text("#owner-key-value"); !regexp.MustCompile(`^ctk_\x{2022}{32}$`).MatchString(got) {
		// It may be the key itself: print no more than its first 8 characters.
		t.Errorf("owner key on screen begins %q, want ctk_ and 32 dots", got[:min(8, len(got))])
	}
	// The producer saves the owner key with Copy; the walk keeps it to disable it at the end.
	p.click(`#owner-key-once button.copy`)
	w.wait(p, "owner key copied", `["Copied", "Selected"].includes(document.querySelector("#owner-key-once button.copy").textContent)`, 5*time.Second)
	var ownerKey string
	if p.text(`#owner-key-once button.copy`) == "Copied" {
		ownerKey = run(p, "clipboard", chromedp.Evaluate[string](`navigator.clipboard.readText()`, chromedp.EvalAwaitPromise))
	} else { // the clipboard refused: the page showed the key to select it
		ownerKey = p.text("#owner-key-value")
		p.click("#owner-key-show")
	}
	if !regexp.MustCompile(`^ctk_[a-z2-7]{32}$`).MatchString(ownerKey) {
		t.Fatalf("the owner key read from the page has an unexpected form, so the walk cannot disable it: " +
			"disable it with deploy/admin.sh disable-key once its label is known")
	}
	w.ownerKey = ownerKey
	w.secret(ownerKey)
	w.shot(p, "live", "#enroll-live", 3000, "Producer: the box is live; the owner key shows once")

	for deadline := time.Now().Add(2 * time.Minute); ; pause(context.WithoutCancel(t.Context()), 250*time.Millisecond) {
		if st, _ := w.card(); st == "online" {
			break
		}
		if time.Now().After(deadline) || w.cmdDone() {
			t.Fatalf("%s not online:\n%s", liveBox, w.masked(agentOut.String()))
		}
	}
	tOnline := time.Since(tStart)
	w.agentPID = w.findAgent()
	w.terminal("terminal-online", agentOut.String(), 3500, "Producer's terminal: enrolled, and serving")
	t.Logf("producer: command started; confirmation code after %s; machine on the page after %s; Confirm done after %s; card online after %s (%s after Confirm)",
		tCode.Round(10*time.Millisecond), tMachine.Round(10*time.Millisecond), tConfirmed.Round(10*time.Millisecond),
		tOnline.Round(10*time.Millisecond), (tOnline - tConfirmed).Round(10*time.Millisecond))
	card := w.cardJSON()
	t.Logf("card: %s", card)

	// ---- Consumer, on a phone-sized screen ----
	c := w.newTab(viewport{name: "phone", width: 390, height: 844, scale: 2, mobile: true})
	c.do("open the key section", chromedp.Navigate(liveSite+"/#get-an-api-key"))
	c.wait("fonts", `document.fonts.status === "loaded"`, 20*time.Second)
	c.do("go to Get an API key", chromedp.ScrollIntoView(chromedp.CSS("#get-an-api-key")))
	w.shot(c, "phone-key-form", "", 2500, "Consumer on a phone: get an API key")
	c.click("#accept")
	c.typeInto("#key-label", "walk phone")
	c.click("#key-button")
	w.wait(c, "the key", `!document.querySelector("#key-result").hidden`, 20*time.Second)
	if got := c.text("#key-value"); !regexp.MustCompile(`^ctk_\x{2022}{32}$`).MatchString(got) {
		t.Errorf("consumer key on screen begins %q, want ctk_ and 32 dots", got[:min(8, len(got))])
	}
	c.click("#key-show")
	key := c.text("#key-value")
	c.click("#key-show")
	if !regexp.MustCompile(`^ctk_[a-z2-7]{32}$`).MatchString(key) {
		t.Fatalf("key has an unexpected form")
	}
	w.secret(key)
	w.key = key
	c.do("show the key", chromedp.ScrollIntoView(chromedp.CSS("#key-result")))
	w.shot(c, "phone-key", "", 2500, "Consumer: the key, with links to the messenger and the dashboard")
	to := followed(c, "#key-messenger")
	if to != liveSite+"/messenger#k="+key {
		t.Errorf("Open the messenger goes elsewhere")
	}
	c.do("open the messenger", chromedp.Navigate(to))
	w.wait(c, "the site's messenger", `document.fonts.status === "loaded" && document.querySelector("#status").textContent !== ""`, 20*time.Second)
	pause(context.WithoutCancel(t.Context()), 2*time.Second) // the box list has answered
	t.Logf("messenger on the site: status %q, key held %v", c.text("#status"),
		eval[bool](c, "key held", `!document.querySelector("#key-held").hidden`))
	w.shot(c, "phone-messenger-site", "", 2500, "Consumer: the site's messenger lists online boxes; test boxes are left out")

	// The box's own messenger, as a card's Chat link opens it.
	c.do("open the box's messenger", chromedp.Navigate("https://"+liveBox+"."+liveDomain+"/#k="+key))
	w.wait(c, "connected", `document.fonts.status === "loaded" && document.querySelector("#status").textContent === "Connected to the Vancouver Community Gateway"`, 30*time.Second)
	if got := eval[string](c, "address", `location.href`); strings.Contains(got, key) {
		t.Errorf("the address still holds the key")
	}
	w.shot(c, "phone-messenger-box", "", 2500, "Consumer: the box's own messenger, connected")
	msg := "Write two lines about sharing a laptop."
	c.typeInto("#message", msg)
	tSend := time.Now()
	c.click("#send")
	answered := `[...document.querySelectorAll(".convo:not([hidden]) .meta")].some(e => e.textContent.includes("completion tokens")) && !document.querySelector("#send").disabled`
	w.shot(c, "phone-sent", "", 1500, "Consumer: the message goes to the producer's computer")
	var firstText time.Duration
	for streamed := 0; ; {
		if eval[bool](c, "answered", answered) {
			break
		}
		if firstText == 0 && eval[bool](c, "answer text", `[...document.querySelectorAll(".convo:not([hidden]) .them .text")].some(e => e.textContent.trim() !== "")`) {
			firstText = time.Since(tSend)
		}
		if time.Since(tSend) > 3*time.Minute {
			w.shot(c, "phone-no-answer", "", 1000, "no answer")
			t.Fatalf("no answer within 3 minutes")
		}
		if firstText > 0 && streamed < 30 { // frames of the answer as it grows
			streamed++
			w.shot(c, fmt.Sprintf("phone-answer-%02d", streamed), "", 300, "Consumer: the answer streams in from the producer's computer")
		}
		pause(context.WithoutCancel(t.Context()), 200*time.Millisecond)
	}
	tAnswer := time.Since(tSend)
	w.shot(c, "phone-answered", "", 4000, "Consumer: the answer, with its token counts")
	lines := run(c, "lines", chromedp.Evaluate[[]string](`[...document.querySelectorAll(".convo:not([hidden]) .line")].map(e => e.textContent)`))
	metas := run(c, "metas", chromedp.Evaluate[[]string](`[...document.querySelectorAll(".convo:not([hidden]) .meta")].map(e => e.textContent)`))
	t.Logf("messenger: first answer text after %s, answered after %s", firstText.Round(10*time.Millisecond), tAnswer.Round(10*time.Millisecond))
	for _, l := range lines {
		t.Logf("  line: %s", l)
	}
	for _, l := range metas {
		t.Logf("  note: %s", l)
	}

	// ---- The producer's laptop sleeps: SIGSTOP until the gateway marks the box offline ----
	if w.agentPID > 0 {
		tStop := time.Now()
		if err := syscall.Kill(w.agentPID, syscall.SIGSTOP); err != nil {
			t.Fatal(err)
		}
		var offlineAfter time.Duration
		for deadline := time.Now().Add(2 * time.Minute); ; pause(context.WithoutCancel(t.Context()), 500*time.Millisecond) {
			if st, _ := w.card(); st == "offline" {
				offlineAfter = time.Since(tStop)
				break
			}
			if time.Now().After(deadline) {
				_ = syscall.Kill(w.agentPID, syscall.SIGCONT)
				t.Fatalf("%s still online 2 minutes after the agent froze", liveBox)
			}
		}
		w.wait(c, "the messenger shows offline", `document.querySelector("#status").textContent.includes("offline")`, 30*time.Second)
		w.shot(c, "phone-box-offline", "", 2500, "The producer's laptop sleeps: the box goes offline")
		tCont := time.Now()
		if err := syscall.Kill(w.agentPID, syscall.SIGCONT); err != nil {
			t.Fatal(err)
		}
		var backAfter time.Duration
		for deadline := time.Now().Add(2 * time.Minute); ; pause(context.WithoutCancel(t.Context()), 250*time.Millisecond) {
			if st, _ := w.card(); st == "online" {
				backAfter = time.Since(tCont)
				break
			}
			if time.Now().After(deadline) || w.cmdDone() {
				t.Fatalf("%s not back online after the agent thawed:\n%s", liveBox, w.masked(agentOut.String()))
			}
		}
		w.wait(c, "the messenger shows the box back", `document.querySelector("#status").textContent === "Connected to the Vancouver Community Gateway"`, 30*time.Second)
		w.shot(c, "phone-box-back", "", 2500, "The laptop wakes: the agent reconnects by itself")
		t.Logf("heartbeat: agent frozen -> card offline after %s; thawed -> card online after %s", offlineAfter.Round(10*time.Millisecond),
			backAfter.Round(10*time.Millisecond))
	} else {
		t.Error("no ct-agent run process found in the command's session, so the heartbeat leg (SIGSTOP until offline) did not run")
	}

	// ---- The dashboard on the phone ----
	c.do("leave the messenger", chromedp.Navigate("about:blank"))
	c.do("open the dashboard", chromedp.Navigate(liveSite+"/dashboard#k="+key))
	w.wait(c, "the dashboard", `document.fonts.status === "loaded" && !document.querySelector("#key-held").hidden`, 30*time.Second)
	pause(context.WithoutCancel(t.Context()), 3*time.Second) // stats, boxes and the console have polled
	w.shot(c, "phone-dashboard", "", 2500, "Consumer: the dashboard")
	c.do("go to the console", chromedp.ScrollIntoView(chromedp.CSS("#console-window")))
	consoleText := strings.Join(strings.Fields(c.text("#live-console")), " ")
	t.Logf("dashboard console: %s", consoleText)
	w.shot(c, "phone-console", "", 2500, "The live console lists calls to public boxes; test boxes stay off it")

	// ---- Ctrl-C on the producer's terminal ----
	tInt := time.Now()
	w.stopAgent()
	var offline time.Duration
	for deadline := time.Now().Add(time.Minute); ; pause(context.WithoutCancel(t.Context()), 250*time.Millisecond) {
		if st, _ := w.card(); st == "offline" {
			offline = time.Since(tInt)
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s still online a minute after Ctrl-C", liveBox)
		}
	}
	t.Logf("Ctrl-C -> card offline after %s", offline.Round(10*time.Millisecond))
	w.terminal("terminal-stopped", agentOut.String(), 3000, "Producer's terminal: Ctrl-C, and the box is offline")

	for _, tb := range []*tab{p, c} {
		w.finish(tb)
	}
	if err := os.WriteFile(filepath.Join(w.dir, "frames.tsv"), []byte(strings.Join(w.frames, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("frames: %s", filepath.Join(w.dir, "frames.tsv"))
}

const (
	liveSite   = "https://communitytokens.org"
	liveDomain = "communitytokens.org"
	liveBox    = "test-walk-1"
)

// liveWalk holds what the walk must clean up and hide: the agent it started, the name, the keys,
// and every secret it has seen.
type liveWalk struct {
	t      *testing.T
	repo   string
	dir    string // dist/walk
	tmp    string // HOME for the command, and the agent's files; mode 0700
	client *http.Client
	n      int
	frames []string

	mu      sync.Mutex
	secrets []string

	started  bool
	cmd      *exec.Cmd
	done     chan struct{}
	agentPID int
	ownerKey string
	key      string
}

func newLiveWalk(t *testing.T) *liveWalk {
	t.Helper()
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(repo, "dist", "walk")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, pat := range []string{"*.png", "*.txt", "frames.tsv", "walk.gif"} {
		old, _ := filepath.Glob(filepath.Join(dir, pat))
		for _, f := range old {
			_ = os.Remove(f)
		}
	}
	w := &liveWalk{t: t, repo: repo, dir: dir, tmp: t.TempDir(), client: &http.Client{Timeout: 30 * time.Second}}
	t.Cleanup(w.cleanUp)
	return w
}

// cleanUp stops the agent, releases the name and disables the keys, whatever the walk reached. A
// step that fails is reported and the rest still run.
func (w *liveWalk) cleanUp() {
	w.stopAgent()
	if w.started {
		if _, code := w.card(); code == http.StatusOK {
			w.t.Logf("releasing %s", liveBox)
			if _, err := w.adminTry("release-name", liveBox); err != nil {
				w.t.Errorf("cleanup: %v", err)
			}
		}
		if _, code := w.card(); code != http.StatusNotFound {
			w.t.Errorf("cleanup: /api/boxes/%s answers %d after release-name; expected 404", liveBox, code)
		}
	}
	for _, k := range []string{w.key, w.ownerKey} {
		if len(k) < 10 { // set only once it matched ^ctk_[a-z2-7]{32}$
			continue
		}
		if _, err := w.adminTry("disable-key", k[4:10]); err != nil { // by the label the ledger shows
			w.t.Errorf("cleanup: %v", err)
		}
	}
}

// admin runs `ct-gateway admin ARG...` on the gateway over SSH and returns what it printed. It
// ends the test when the command fails.
func (w *liveWalk) admin(args ...string) string {
	w.t.Helper()
	s, err := w.adminTry(args...)
	if err != nil {
		w.t.Fatal(err)
	}
	return s
}

// adminTry is admin that returns a failure instead of ending the test, for the cleanup.
func (w *liveWalk) adminTry(args ...string) (string, error) {
	w.t.Helper()
	//nolint:gosec // G204: the repository's deploy/admin.sh, with the walk's own arguments
	cmd := exec.CommandContext(context.WithoutCancel(w.t.Context()), filepath.Join(w.repo, "deploy", "admin.sh"), args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("admin %s: %w", args[0], err)
	}
	s := strings.TrimSpace(string(out))
	if args[0] != "invite" {
		w.t.Logf("admin %s: %s", args[0], s)
	}
	return s, nil
}

// card returns the box's status from /api/boxes/<box> and the HTTP status.
func (w *liveWalk) card() (string, int) {
	resp, err := w.get(liveSite + "/api/boxes/" + liveBox)
	if err != nil {
		return "", 0
	}
	defer func() { _ = resp.Body.Close() }()
	var c struct {
		Status string `json:"status"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&c) // a body that is not a card leaves the status ""
	return c.Status, resp.StatusCode
}

// get sends a GET on the walk's client. Like client.Get, it is not cut short when the test's
// context ends, so the cleanup can still read the card.
func (w *liveWalk) get(url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.WithoutCancel(w.t.Context()), http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return w.client.Do(req)
}

// cardJSON is the box's card as the site serves it, on one line.
func (w *liveWalk) cardJSON() string {
	resp, err := w.get(liveSite + "/api/boxes/" + liveBox)
	if err != nil {
		return err.Error()
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return strings.TrimSpace(string(b))
}

func (w *liveWalk) secret(s string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.secrets = append(w.secrets, s)
}

// cut is what the walk shows of a secret: its first 8 characters, or half of a short one.
func cut(s string) string { return s[:min(8, len(s)/2)] + "…" }

// masked is text with every secret cut.
func (w *liveWalk) masked(text string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, s := range w.secrets {
		text = strings.ReplaceAll(text, s, cut(s))
	}
	return text
}

// runCommand runs the copied command in a shell with HOME set to an empty folder, its output going
// to the returned buffer, in a session of its own with no controlling terminal. In the test's own
// session it would be a background process group: when a terminal runs the test, the agent's read
// of /dev/tty for "Share which model?" would stop it with SIGTTIN. Without a terminal the agent
// shares the model its engine lists first. The session's id is the shell's process id, so
// kill(-pid) still reaches every process in it.
func (w *liveWalk) runCommand(command string) *lockedBuffer {
	w.t.Helper()
	home := filepath.Join(w.tmp, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		w.t.Fatal(err)
	}
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "HOME=") && !strings.HasPrefix(kv, "CT_SERVER=") {
			env = append(env, kv)
		}
	}
	out := &lockedBuffer{}
	//nolint:gosec // G204: the install command the landing page shows, as a producer pastes it
	cmd := exec.CommandContext(context.WithoutCancel(w.t.Context()), "/bin/sh", "-c", command)
	cmd.Env = append(env, "HOME="+home)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		w.t.Fatal(err)
	}
	w.cmd, w.done = cmd, make(chan struct{})
	go func() {
		_ = cmd.Wait() // the exit shows in the output and in cmdDone
		close(w.done)
	}()
	return out
}

func (w *liveWalk) cmdDone() bool {
	select {
	case <-w.done:
		return true
	default:
		return false
	}
}

// findAgent is the process id of `ct-agent run`, which install.sh execs in the command's group.
func (w *liveWalk) findAgent() int {
	w.t.Helper()
	//nolint:gosec // G204: pgrep on the process group the walk started
	out, err := exec.CommandContext(context.WithoutCancel(w.t.Context()), "pgrep", "-g", strconv.Itoa(w.cmd.Process.Pid), "-f", "ct-agent run").Output()
	if err != nil {
		w.t.Logf("no ct-agent run process found: %v", err)
		return 0
	}
	pid, err := strconv.Atoi(strings.Fields(string(out))[0])
	if err != nil {
		return 0
	}
	return pid
}

// stopAgent sends SIGINT to the agent, as Ctrl-C does, and kills the command's group after 10 s.
func (w *liveWalk) stopAgent() {
	if w.cmd == nil || w.cmdDone() {
		return
	}
	if w.agentPID > 0 {
		_ = syscall.Kill(w.agentPID, syscall.SIGCONT)
		_ = syscall.Kill(w.agentPID, syscall.SIGINT)
	} else {
		_ = syscall.Kill(-w.cmd.Process.Pid, syscall.SIGINT)
	}
	select {
	case <-w.done:
	case <-time.After(10 * time.Second):
		_ = syscall.Kill(-w.cmd.Process.Pid, syscall.SIGKILL)
		<-w.done
	}
}

// newTab starts a fresh headless Chrome (its own temporary profile) for one person in the walk.
func (w *liveWalk) newTab(vp viewport) *tab {
	w.t.Helper()
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.WindowSize(int(vp.width), int(vp.height)))
	actx, cancel := chromedp.NewExecAllocator(context.Background(), opts...)
	w.t.Cleanup(cancel)
	ctx, cancel := chromedp.NewContext(actx)
	w.t.Cleanup(cancel)
	ctx, cancelT := context.WithTimeout(ctx, 15*time.Minute)
	w.t.Cleanup(cancelT)
	p := &tab{t: w.t, ctx: ctx, vp: vp, dir: w.dir}
	if err := chromedp.Do(ctx); err != nil {
		w.t.Fatal(err)
	}
	p.setUp()
	return p
}

func (w *liveWalk) grantClipboard(p *tab) {
	w.t.Helper()
	for _, perm := range []string{"clipboard-read", "clipboard-write"} {
		if _, err := chromedp.CallBrowser(p.ctx, cdpbrowser.SetPermission, cdpbrowser.SetPermissionParams{
			Permission: &cdpbrowser.PermissionDescriptor{Name: perm}, Setting: cdpbrowser.PermissionSettingGranted, Origin: liveSite}); err != nil {
			w.t.Fatal(err)
		}
	}
}

// wait is tab.wait with a screenshot, secrets cut, when it times out.
func (w *liveWalk) wait(p *tab, what, predicate string, d time.Duration) {
	w.t.Helper()
	_, err := chromedp.Run(p.ctx, chromedp.Poll[chromedp.Void](predicate,
		chromedp.WithPollingInterval(100*time.Millisecond), chromedp.WithPollingTimeout(d)))
	if err != nil {
		w.shot(p, "failed-"+strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(what), "-"), "-"), "", 1000, "failed: "+what)
		w.t.Fatalf("waiting %v for %s: %v", d, what, err)
	}
}

// jsMask cuts every secret in the page's text and fields, keeping what it changed in
// window.__ctSaved; jsUnmask puts it back; jsHolds reports whether a secret is in the page.
const (
	jsMask = `((pairs) => {
		const fix = (s) => { for (const [x, y] of pairs) s = s.split(x).join(y); return s; };
		const saved = [];
		const tw = document.createTreeWalker(document.documentElement, NodeFilter.SHOW_TEXT);
		for (let n = tw.nextNode(); n; n = tw.nextNode()) {
			const v = fix(n.nodeValue);
			if (v !== n.nodeValue) { saved.push([n, "nodeValue", n.nodeValue]); n.nodeValue = v; }
		}
		for (const el of document.querySelectorAll("input, textarea")) {
			const v = fix(el.value);
			if (v !== el.value) { saved.push([el, "value", el.value]); el.value = v; }
		}
		window.__ctSaved = saved;
		return saved.length;
	})(%s)`
	jsUnmask = `(() => { for (const [n, k, v] of (window.__ctSaved || []).reverse()) n[k] = v; window.__ctSaved = []; })()`
	jsHolds  = `((xs) => { const t = document.documentElement.textContent + " " + [...document.querySelectorAll("input, textarea")].map(e => e.value).join(" ");
		return xs.some(x => t.includes(x)); })(%s)`
)

// shot saves a screenshot of the viewport (sel "") or an element, every secret cut, as the next
// frame of the GIF, shown for ms milliseconds above caption.
func (w *liveWalk) shot(p *tab, name, sel string, ms int, caption string) {
	w.t.Helper()
	w.mu.Lock()
	var pairs [][2]string
	for _, s := range w.secrets {
		pairs = append(pairs, [2]string{s, cut(s)})
	}
	secrets := append([]string(nil), w.secrets...)
	w.mu.Unlock()
	pj, _ := json.Marshal(pairs)
	sj, _ := json.Marshal(secrets)
	if secrets == nil {
		sj = []byte("[]")
	}
	if pairs == nil {
		pj = []byte("[]")
	}
	var a chromedp.Action[[]byte]
	if sel == "" {
		a = chromedp.CaptureScreenshot()
	} else {
		a = chromedp.Screenshot(chromedp.CSS(sel))
	}
	for try := 0; try < 3; try++ {
		run(p, "mask", chromedp.Evaluate[int](fmt.Sprintf(jsMask, pj)))
		b, err := chromedp.Run(p.ctx, a)
		held := run(p, "check", chromedp.Evaluate[bool](fmt.Sprintf(jsHolds, sj)))
		run(p, "unmask", chromedp.Evaluate[chromedp.Void](jsUnmask))
		if err != nil {
			w.t.Fatalf("screenshot %s: %v", name, err)
		}
		if held { // the page drew a secret again before the capture: take it again
			continue
		}
		w.n++
		file := fmt.Sprintf("%02d-%s.png", w.n, name)
		if err := os.WriteFile(filepath.Join(w.dir, file), b, 0o600); err != nil {
			w.t.Fatal(err)
		}
		w.frames = append(w.frames, file+"\t"+strconv.Itoa(ms)+"\t"+caption)
		w.t.Logf("screenshot %s", filepath.Join(w.dir, file))
		return
	}
	w.t.Fatalf("screenshot %s: a secret stayed on the page", name)
}

// terminal saves the command's output so far, every secret cut, as a terminal frame of the GIF.
func (w *liveWalk) terminal(name, text string, ms int, caption string) {
	w.t.Helper()
	w.n++
	file := fmt.Sprintf("%02d-%s.txt", w.n, name)
	text = strings.ReplaceAll(w.masked(text), w.tmp, "/tmp/walk")
	text = regexp.MustCompile(`\r[^\n]*\r`).ReplaceAllString(text, "") // curl's progress bar, when there is one
	if err := os.WriteFile(filepath.Join(w.dir, file), []byte(text), 0o600); err != nil {
		w.t.Fatal(err)
	}
	w.frames = append(w.frames, file+"\t"+strconv.Itoa(ms)+"\t"+caption)
	w.t.Logf("terminal %s", filepath.Join(w.dir, file))
}

// finish reports what the tab recorded: console errors, failed requests, error answers, CSP
// violations, and requests to any host but the site and the walk's box.
func (w *liveWalk) finish(p *tab) {
	w.t.Helper()
	csp := eval[[]string](p, "CSP violations", `window.__csp || []`)
	for _, v := range csp {
		p.fail("CSP violation: %s", v)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	hosts := map[string]int{}
	for _, u := range p.urls {
		pu, err := url.Parse(u)
		if err != nil || pu.Scheme == "data" || pu.Scheme == "about" {
			continue
		}
		hosts[pu.Host]++
		if pu.Host != liveDomain && pu.Host != liveBox+"."+liveDomain {
			p.problems = append(p.problems, "request to another site: "+w.masked(u))
		}
	}
	for _, pr := range p.problems {
		w.t.Error(w.masked(pr))
	}
	w.t.Logf("%s: requests by host %v", p.vp.name, hosts)
}
