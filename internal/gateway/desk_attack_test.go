package gateway

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
)

var hiddenRE = regexp.MustCompile(`<input type="hidden" name="(at|revision)" value="([^"]*)">`)

// hidden are the values in a page that say what the steward saw there.
func hidden(page string) url.Values {
	v := url.Values{}
	for _, m := range hiddenRE.FindAllStringSubmatch(page, -1) {
		v.Set(m[1], m[2])
	}
	return v
}

// takeBack presses Undo or Forget on the page at path.
func (e deskEnv) takeBack(path, act string) deskAnswer {
	e.t.Helper()
	return e.at("POST", "/n/moss-garden/"+act, hidden(e.at("GET", path, nil).page))
}

// TestDeskUndoesWhatTheStewardSaw: Undo on one device takes back the decision that this device shows. When
// another device decided again since, the press changes nothing and says so.
func TestDeskUndoesWhatTheStewardSaw(t *testing.T) {
	t.Parallel()
	for _, act := range []string{"undo", "forget"} {
		e := newDeskEnv(t)
		sent := e.sent(nil)
		path := "/e/" + sent.Revision
		e.at("POST", path+"/ask", url.Values{"reason": {"Louder."}})
		seen := hidden(e.at("GET", path, nil).page)
		if !seen.Has("at") {
			t.Fatalf("the page does not say which decision it shows")
		}
		e.clock.Advance(time.Minute)
		e.mustAdmin("showcase-decline", sent.Revision, "It breaks the rules.") // as from another device
		for name, form := range map[string]url.Values{"the older decision": seen, "no decision named": nil} {
			wantStatus(t, act+", "+name, e.at("POST", "/n/moss-garden/"+act, form), http.StatusConflict, "another answer since")
		}
		if es := e.mine("ctk_ada"); es[0].State != store.EntryDeclined {
			t.Errorf("%s: the entry is %s", act, es[0].State)
		}
		goes(t, act+" of what stands", e.takeBack(path, act), path)
	}
}

// TestDeskDressesTheVersionSeen: the form for the box of a live entry holds for the version that it shows.
func TestDeskDressesTheVersionSeen(t *testing.T) {
	t.Parallel()
	e := newDeskEnv(t)
	first := e.sent(nil)
	e.mustAdmin("showcase-approve", first.Revision)
	form := formValues(t, e.at("GET", "/n/moss-garden", nil).page)
	form.Set("side", "3")
	form.Set("revision", first.Revision)
	next := e.change("ctk_ada", "moss-garden", nil)
	e.mustAdmin("showcase-approve", next.Revision)
	before := e.mustAdmin("showcase-dress", "moss-garden")
	wantStatus(t, "a dress for the older version", e.at("POST", "/n/moss-garden/dress", form), http.StatusConflict, "Another version is live now")
	wantText(t, "the box", e.mustAdmin("showcase-dress", "moss-garden"), before)
	seen := hidden(e.at("GET", "/n/moss-garden", nil).page)
	if seen.Get("revision") != next.Revision {
		t.Errorf("the form is for %q, want %q", seen.Get("revision"), next.Revision)
	}
	form.Set("revision", next.Revision)
	goes(t, "a dress for the live version", e.at("POST", "/n/moss-garden/dress", form), "/n/moss-garden")
}

// TestDeskTellsOfAWaitingChange: the page of a live entry leads to a version of it that waits, since taking
// the entry down takes that one along.
func TestDeskTellsOfAWaitingChange(t *testing.T) {
	t.Parallel()
	e := newDeskEnv(t)
	first := e.sent(nil)
	e.mustAdmin("showcase-approve", first.Revision)
	if a := e.at("GET", "/n/moss-garden", nil); strings.Contains(a.page, "A change waits") {
		t.Error("the page tells of a change that there is not")
	}
	next := e.change("ctk_ada", "moss-garden", nil)
	wantStatus(t, "the live entry", e.at("GET", "/n/moss-garden", nil), http.StatusOK, "A change waits", `href="/e/`+next.Revision+`"`)
}

// TestDeskFilesAlone: the ways to a file outside the pictures and the fonts lead nowhere on the desk's host.
func TestDeskFilesAlone(t *testing.T) {
	t.Parallel()
	e := newDeskEnv(t)
	for _, p := range []string{"/img/../dashboard", "/img/%2e%2e/dashboard", "/img/..%2fdashboard.html", "/img//..//index.html", "/fonts/../app.js", "/img/", "/fonts/", "/img/../api/site",
		"/img/..;/api/boxes", "/fonts/%2e%2e/%2e%2e/etc/passwd", "//img/../v1/models"} {
		if a := e.at("GET", p, nil); a.Code != http.StatusNotFound && (a.Code/100 != 3 || strings.Contains(a.Header().Get("Location"), "img")) {
			t.Errorf("%s answers %d to %q", p, a.Code, a.Header().Get("Location"))
		}
	}
	for _, host := range []string{"STEWARD." + deskDomain, "steward." + deskDomain + ".", "steward." + deskDomain + ":443"} { // the desk too, and closed
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/api/boxes", nil)
		r.Host, r.RemoteAddr = host, "127.0.0.1:1"
		r.Header.Set("X-Forwarded-Host", deskDomain)
		w := httptest.NewRecorder()
		e.gw.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", host, w.Code)
		}
	}
}

// TestMailFolderHoldsNoTrap: the unit that sends the mails reaches the internet and may write in the folder,
// so a link that stands where the gateway writes leads the gateway nowhere. The unit runs as a user of its own
// and reads a mail as the folder's group.
func TestMailFolderHoldsNoTrap(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "out"), 0o700); err != nil {
		t.Fatal(err)
	}
	ledger := filepath.Join(dir, "ledger")
	if err := os.WriteFile(ledger, []byte("rows"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(ledger, filepath.Join(dir, "out", "new-1.new")); err != nil {
		t.Fatal(err)
	}
	box := mailbox{dir}
	for range 2 { // the same mail again, as after a note that failed
		if err := box.put(mail{Name: "new-1", Subject: "S", Text: "T"}); err != nil {
			t.Fatal(err)
		}
	}
	if raw, err := os.ReadFile(ledger); err != nil || string(raw) != "rows" { //nolint:gosec // G304: the test's own folder
		t.Errorf("the file behind the link holds %q, %v", raw, err)
	}
	sent := filepath.Join(dir, "out", "new-1.mail")
	info, err := os.Lstat(sent)
	if err != nil || info.Mode() != 0o640 {
		t.Fatalf("the mail: %v, %v", info, err)
	}
	if raw, err := os.ReadFile(sent); err != nil || string(raw) != "S\n\nT" { //nolint:gosec // G304: the test's own folder
		t.Errorf("the mail holds %q, %v", raw, err)
	}
}

// TestMailUnitHasItsOwnUser: the unit that reaches the internet runs as another user than the gateway, which
// holds the database, and the two share the folder of the mails alone.
func TestMailUnitHasItsOwnUser(t *testing.T) {
	t.Parallel()
	for file, lines := range map[string][]string{
		"../../deploy/ct-gateway.service": {"User=ct", "Group=ct"},
		"../../deploy/ct-alert.service":   {"User=ct-alert", "Group=ct-alert", "ReadWritePaths=/var/lib/ct-alert", "InaccessiblePaths=/var/lib/ct", "CapabilityBoundingSet=", "NoNewPrivileges=yes"},
	} {
		raw, err := os.ReadFile(file) //nolint:gosec // G304: a file of this repository
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range lines {
			if !strings.Contains(string(raw), "\n"+l+"\n") {
				t.Errorf("%s lacks %q", file, l)
			}
		}
	}
	raw, err := os.ReadFile("../../deploy/remote.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^\s*ensure_user ct-alert /nonexistent\n(\s*#.*\n)*\s*install -d -m 2770 -o ct -g ct-alert .*/out" .*/refused"$`).Match(raw) {
		t.Error("deploy/remote.sh does not share the folder of the mails between the two users")
	}
}

// TestDeskClosedMeanwhile: a press on a page whose session ended changes nothing and leads to that page, where the
// door stands. After the passkey the page loads again without sending the press anew.
func TestDeskClosedMeanwhile(t *testing.T) {
	t.Parallel()
	e := newDeskEnv(t)
	sent := e.sent(nil)
	entry := "/e/" + sent.Revision
	e.mustAdmin("desk-close")
	for from, to := range map[string]string{entry + "/approve": entry, entry + "/decline": entry, "/n/moss-garden/remove": "/n/moss-garden", "/n/moss-garden/undo": "/n/moss-garden",
		"/test-mail": "/", "/sign-out": "/"} {
		goes(t, "a press on "+from, e.at("POST", from, url.Values{"reason": {"no"}}), to)
	}
	wantStatus(t, "the page", e.at("GET", entry, nil), http.StatusUnauthorized, "Open with my passkey")
	if es := e.mine("ctk_ada"); es[0].State != store.EntryWaiting {
		t.Errorf("the entry is %s", es[0].State)
	}
}
