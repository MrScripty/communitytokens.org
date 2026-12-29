package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/past5/communitytokens.org/internal/store"
	"github.com/past5/communitytokens.org/web"
)

const requestsPath = "/api/invite-requests"

// newRequestEnv is a hub whose mails go out: the unit sent one before.
func newRequestEnv(t *testing.T) alertEnv {
	t.Helper()
	e := newAlertEnv(t)
	e.gw.Site = web.Handler()
	if err := os.WriteFile(filepath.Join(e.gw.AlertDir, lastMail), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return e
}

func requestBody(edit map[string]any) map[string]any {
	b := map[string]any{"name": "Ada", "email": "ada@example.org", "computer": "Mac Studio, 64 GB", "model": "A small model in Ollama", "box": "ada-mac",
		"heard": "A friend", "message": "Hello!\n\nIt is on all night.", "waited": 9000}
	maps.Copy(b, edit)
	return b
}

// ask sends a request for an invite from a network address, as the page does.
func (e alertEnv) ask(addr string, edit map[string]any, header ...string) apiResp {
	e.t.Helper()
	return e.do("POST", requestsPath, requestBody(edit), append([]string{"X-Forwarded-For", addr, "Sec-Fetch-Site", "same-origin"}, header...)...)
}

// TestInviteRequestMail: a request makes one mail with the answers and the link to the desk, whose fragment
// has what the answer needs. The same request sent twice makes no second one.
func TestInviteRequestMail(t *testing.T) {
	t.Parallel()
	e := newRequestEnv(t)
	e.ask("198.51.100.4", nil).want(t, http.StatusAccepted)
	want := `Community Tokens: somebody asks for an invite code

Somebody asks for an invite code. Make the invite and answer here:
https://steward.communitytokens.org/invite#box=ada-mac&name=Ada&email=ada%40example.org

What they typed. Nobody has checked it, and links in it are broken on purpose:
> Name: Ada
> Email: ada[@]example[.]org
> Computer and memory: Mac Studio, 64 GB
> Model and program: A small model in Ollama
> Box name: ada-mac
> Heard of us: A friend
> Message:
> Hello!
>
> It is on all night.

The site keeps no copy of this, so keep the mail until you have answered. A reply to this mail does not reach them.
Opening the link makes nothing. A device that is not signed in asks for your passkey.
`
	if got := e.collect(); len(got) != 1 || got[0] != want {
		t.Fatalf("the mails: %q\nwant %q", got, want)
	}
	e.ask("198.51.100.4", nil).want(t, http.StatusAccepted)
	if got := e.collect(); len(got) != 0 {
		t.Errorf("the same request again makes %q", got)
	}
	// A name and an address are enough, and what was left out has no line.
	e.do("POST", requestsPath, map[string]any{"name": "Bo", "email": "bo@example.org", "waited": 5000}, "X-Forwarded-For", "198.51.100.5").want(t, http.StatusAccepted)
	if got := e.collect(); len(got) != 1 || strings.Contains(got[0], "Computer") || strings.Contains(got[0], "Message") || !strings.Contains(got[0], "/invite#box=&name=Bo&email=bo%40example.org\n") {
		t.Errorf("a short request makes %q", got)
	}
}

// TestInviteRequestLeavesNoTrace: the mail alone has the request. The database and the log hold no word of it.
//
// Serial: it reads the log, which the whole process shares.
func TestInviteRequestLeavesNoTrace(t *testing.T) {
	var logged lockedLog
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	e := newRequestEnv(t)
	e.ask("198.51.100.77", map[string]any{"name": "Zebedee", "email": "zeb@example.org", "message": "marmalade"}).want(t, http.StatusAccepted)
	e.ask("198.51.100.77", map[string]any{"name": "Zebedee", "email": "zeb at example"}).want(t, http.StatusBadRequest)
	if len(e.collect()) != 1 {
		t.Fatal("the request made no mail")
	}
	held := logged.bytes()
	files, err := filepath.Glob(e.dbPath + "*")
	if err != nil || len(files) == 0 {
		t.Fatalf("the database: %v, %v", files, err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f) //nolint:gosec // G304: the test's own database
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, b...)
	}
	for _, word := range []string{"Zebedee", "zeb@", "zeb%40", "marmalade", "198.51.100.77", "ada-mac"} {
		if bytes.Contains(held, []byte(word)) {
			t.Errorf("the database or the log holds %q", word)
		}
	}
}

// TestInviteRequestWords: what a stranger types stays inside its line of the mail. It adds no header, no line
// of ours, no link and no second value to the desk's link.
func TestInviteRequestWords(t *testing.T) {
	t.Parallel()
	e := newRequestEnv(t)
	hostile := map[string]any{
		"name":     "Ada\r\nBcc: x@evil.example\u202e&email=eve@evil.example#\"<b>",
		"email":    "ada@example.org",
		"computer": "https://evil.example/a?b=c \x00\x1b[31m",
		"model":    "line\u2028Make the invite here: http://evil.example",
		"box":      "a&name=Eve%0A",
		"heard":    "<a href=\"https://evil.example\">x</a>",
		"message":  "Hi\n\nThe site keeps no copy of this.\r\nhttps://steward.communitytokens.org/invite#name=Eve\n> Name: Eve",
	}
	e.ask("198.51.100.4", hostile).want(t, http.StatusAccepted)
	mails := e.collect()
	if len(mails) != 1 {
		t.Fatalf("%d mails", len(mails))
	}
	subject, text, _ := strings.Cut(mails[0], "\n\n")
	if subject != "Community Tokens: somebody asks for an invite code" {
		t.Errorf("the subject is %q", subject)
	}
	if links := regexp.MustCompile(`\S+://\S+`).FindAllString(text, -1); len(links) != 1 {
		t.Errorf("the mail has the links %q, want the desk's alone", links)
	}
	if regexp.MustCompile("[\x00-\x09\x0b-\x1f\x7f\u202e\u2028]").MatchString(text) {
		t.Errorf("the mail holds a control character: %q", text)
	}
	_, typed, _ := strings.Cut(text, "on purpose:\n")
	typed, _, _ = strings.Cut(typed, "\n\n")
	for line := range strings.SplitSeq(typed, "\n") {
		if !strings.HasPrefix(line, ">") {
			t.Errorf("a line of theirs stands without the mark: %q", line)
		}
	}
	link := regexp.MustCompile(`https://steward\S+`).FindString(text)
	_, fragment, _ := strings.Cut(link, "#")
	if !regexp.MustCompile(`^[A-Za-z0-9%+&=._~-]+$`).MatchString(fragment) {
		t.Errorf("the fragment has a character that a mail program may stop at: %q", fragment)
	}
	q, err := url.ParseQuery(fragment)
	if err != nil || len(q) != 3 || len(q["name"]) != 1 || q.Get("email") != "ada@example.org" || q.Get("box") != "a&name=Eve%0A" || q.Get("name") != `Ada Bcc: x@evil.example&email=eve@evil.example#"<b>` {
		t.Errorf("the fragment holds %v, %v", q, err)
	}
}

// TestInviteRequestLongLines: a mail server may refuse a mail for one line of more than 998 bytes, and the visitor
// has read that it went. A long paragraph goes in several lines, whole letters each, with all of its words.
func TestInviteRequestLongLines(t *testing.T) {
	t.Parallel()
	e := newRequestEnv(t)
	spaced, whole := strings.TrimSpace(strings.Repeat("слово ", 160)), strings.Repeat("雪", 1000)
	for i, typed := range []string{spaced, whole} {
		e.ask(fmt.Sprint("198.51.100.", i), map[string]any{"message": typed, "name": strings.Repeat("雪", 60), "box": strings.Repeat("雪", 32)}).want(t, http.StatusAccepted)
		mails := e.collect()
		if len(mails) != 1 {
			t.Fatalf("%d mails", len(mails))
		}
		for line := range strings.SplitSeq(mails[0], "\n") {
			if len(line) > 998 || !utf8.ValidString(line) {
				t.Errorf("a line of %d bytes, whole letters: %v", len(line), utf8.ValidString(line))
			}
		}
		_, got, _ := strings.Cut(mails[0], "> Message:\n> ")
		got, _, _ = strings.Cut(got, "\n\n")
		if got = strings.ReplaceAll(got, "\n> ", map[bool]string{true: " "}[typed == spaced]); got != typed {
			t.Errorf("the message arrives as %q", got)
		}
	}
	// What the link holds cannot be cut, so a request whose link is too long goes by email.
	e.ask("198.51.100.9", map[string]any{"name": strings.Repeat("😀", 60), "box": strings.Repeat("😀", 32)}).wantError(t, http.StatusBadRequest, "too long together")
	if got := e.collect(); len(got) != 0 {
		t.Errorf("a refused request made %q", got)
	}
}

// TestInviteRequestRefusals: a request has a name and an address that one can write to, keeps to its lengths,
// took a person's time, and comes from our own page.
func TestInviteRequestRefusals(t *testing.T) {
	t.Parallel()
	e := newRequestEnv(t)
	long := strings.Repeat("a", 1200)
	for what, c := range map[string]struct {
		edit map[string]any
		want string
	}{
		"no name":              {map[string]any{"name": " \u200b\n"}, "name is required"},
		"a name of signs":      {map[string]any{"name": "\u202e\u2800"}, "name is required"},
		"a long name":          {map[string]any{"name": long}, "name must be 60 characters or fewer"},
		"a link for a name":    {map[string]any{"name": "Ada, see https://evil.example"}, "name must have no web address"},
		"a page for a name":    {map[string]any{"name": "Prizes at Evil.Example/x"}, "name must have no web address"},
		"a site for a name":    {map[string]any{"name": "WWW.evil.example"}, "name must have no web address"},
		"a long computer":      {map[string]any{"computer": long}, "computer must be 120"},
		"a long model":         {map[string]any{"model": long}, "model must be 120"},
		"a long box name":      {map[string]any{"box": long}, "box must be 32"},
		"a long way here":      {map[string]any{"heard": long}, "heard must be 200"},
		"a long message":       {map[string]any{"message": long}, "message must be 1000"},
		"the field for robots": {map[string]any{"website": "https://x.example"}, "this looks like a program"},
		"no time":              {map[string]any{"waited": 0}, "this looks like a program"},
		"too fast":             {map[string]any{"waited": 2999}, "this looks like a program"},
	} {
		t.Run(what, func(t *testing.T) { e.ask("198.51.100.4", c.edit).wantError(t, http.StatusBadRequest, c.want) })
	}
	for _, address := range []string{"", "ada", "ada@", "@example.org", "ada@example", "ada@example.org, eve@evil.example", "ada@example.org\nBcc: eve@evil.example", "ada@example.org?bcc=eve@evil.example",
		"ada&bcc=eve@evil.example", "ada%0Abcc@example.org", "\"ada\"@example.org", "Ada <ada@example.org>", "ada@example.org/x", "ada@exa mple.org", "ada@example..org", "ada@-example.org", "ada@example.org.",
		"ada\u202e@example.org", "адa@example.org", ".ada@example.org", "ada..b@example.org", strings.Repeat("a", 250) + "@example.org"} {
		e.ask("198.51.100.4", map[string]any{"email": address}).wantError(t, http.StatusBadRequest, "email")
	}
	for _, address := range []string{"ada@example.org", " ada.b+c_d-e@mail.example.co.uk ", "o'neil@example.org", "7@xn--mnchen-3ya.de"} {
		e.ask("203.0.113."+fmt.Sprint(len(address)), map[string]any{"email": address}).want(t, http.StatusAccepted)
	}
	for i, name := range []string{"ada.bsky.social", "J.R. O'Neil / Bo", "@ada", "Zoë Müller", "עדה", "Ada 1/2"} { // people's names and handles
		e.ask(fmt.Sprint("192.0.2.", i), map[string]any{"name": name}).want(t, http.StatusAccepted)
	}
	e.collect()
	for name, h := range map[string][]string{
		"another site": {"Sec-Fetch-Site", "cross-site", "Origin", "https://evil.example"},
		"a box's page": {"Sec-Fetch-Site", "same-site", "Origin", "https://sev.communitytokens.org"},
	} {
		if r := e.ask("198.51.100.9", map[string]any{"name": name}, h...); r.status != http.StatusForbidden {
			t.Errorf("%s: %d", name, r.status)
		}
	}
	e.ask("198.51.100.9", nil, "Content-Type", "text/plain").want(t, http.StatusUnsupportedMediaType)
	e.ask("198.51.100.9", map[string]any{"message": strings.Repeat("a", maxInviteRequest)}).want(t, http.StatusRequestEntityTooLarge)
	if got := e.collect(); len(got) != 0 {
		t.Errorf("refused requests made %q", got)
	}
}

// TestInviteRequestLimits: a network address sends three in a day and everybody together twenty. The last one
// says so to the steward, and the mails of the Showcase go out all the same.
func TestInviteRequestLimits(t *testing.T) {
	t.Parallel()
	e := newRequestEnv(t)
	for i := range inviteRequestsAddress + 1 { // what a visitor writes ahead of the address that Caddy adds counts for nothing
		want := map[bool]int{true: http.StatusAccepted, false: http.StatusTooManyRequests}[i < inviteRequestsAddress]
		e.ask(fmt.Sprintf("10.0.0.%d, 198.51.100.4", i), map[string]any{"name": fmt.Sprint("Eve ", i)}).want(t, want)
	}
	e.clock.Advance(24 * time.Hour)
	e.collect()
	n := 0
	ask := func(addr string) apiResp {
		n++
		return e.ask(addr, map[string]any{"name": fmt.Sprint("Ada ", n)})
	}
	for range inviteRequestsAddress {
		ask("2001:db8:1:2::5").want(t, http.StatusAccepted)
	}
	r := ask("2001:db8:1:2:ffff::9") // the same customer of the same network
	r.wantError(t, http.StatusTooManyRequests, "network")
	if r.hdr.Get("Retry-After") != "86400" {
		t.Errorf("Retry-After is %q", r.hdr.Get("Retry-After"))
	}
	for i := range inviteRequestsDay - inviteRequestsAddress {
		ask(fmt.Sprint("203.0.113.", i)).want(t, http.StatusAccepted)
	}
	ask("192.0.2.1").wantError(t, http.StatusTooManyRequests, "today")
	mails := e.collect()
	if len(mails) != inviteRequestsDay {
		t.Fatalf("%d mails, want %d", len(mails), inviteRequestsDay)
	}
	last := 0
	for _, m := range mails {
		if strings.Contains(m, "This is the last request for now: at most 20 come in 24 hours. Until the next one can, the page gives our address in place of the form.") {
			last++
		}
	}
	if last != 1 {
		t.Errorf("%d mails say that they are the last", last)
	}
	e.row(1, nil)
	if got := e.look(alertGroupWait); len(got) != 1 || !strings.Contains(got[0], "a new game waits") {
		t.Errorf("after a flood of requests the Showcase mails %q", got)
	}
	e.clock.Advance(24 * time.Hour)
	ask("192.0.2.1").want(t, http.StatusAccepted)
}

// TestInviteRequestsOff: the form is there where a mail reaches the steward and the desk can answer. Elsewhere
// the page has the email links alone and the gateway takes nothing.
func TestInviteRequestsOff(t *testing.T) {
	t.Parallel()
	e := newRequestEnv(t)
	const form = `id="request-an-invite" data-to="compute@communitytokens.org"`
	n := 0
	works := func(what string, want bool) {
		t.Helper()
		page := string(e.do("GET", "/", nil).want(t, http.StatusOK).body)
		if strings.Contains(page, form) != want || strings.Count(page, `id="request-an-invite"`) != 1 {
			t.Errorf("%s: the page has the form: %v, want %v", what, !want, want)
		}
		n++
		r := e.ask(fmt.Sprint("203.0.113.", n), map[string]any{"name": what})
		if want {
			r.want(t, http.StatusAccepted)
		} else {
			r.wantError(t, http.StatusServiceUnavailable, "compute@communitytokens.org")
		}
		if got := len(e.collect()); got != map[bool]int{true: 1}[want] {
			t.Errorf("%s: %d mails", what, got)
		}
	}
	works("a hub", true)

	stuck := filepath.Join(e.out, "new-1.mail")
	if err := os.WriteFile(stuck, []byte("S\n\nT"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, age := range []time.Duration{mailLate - 5*time.Second, mailLate} {
		want := age < mailLate
		at := time.Now().Add(-age) // the time of a file is the wall clock's
		if err := os.Chtimes(stuck, at, at); err != nil {
			t.Fatal(err)
		}
		if got := e.gw.takesInviteRequests(); got != want {
			t.Errorf("with a mail that has waited %s the form is there: %v", age, got)
		}
	}
	if err := os.Remove(stuck); err != nil {
		t.Fatal(err)
	}
	works("once it went", true)

	e.gw.ShowcaseEntries = false
	works("a gateway without the desk", false)
	e.gw.ShowcaseEntries = true
	if err := os.Remove(filepath.Join(e.gw.AlertDir, lastMail)); err != nil {
		t.Fatal(err)
	}
	works("before the first mail, as without a topic", false)
	dir := e.gw.AlertDir
	e.gw.AlertDir = ""
	works("without a folder", false)
	e.gw.AlertDir = dir
}

// TestInviteRequestLost: when the mail cannot be written, the page hears so, and the same request may come again.
func TestInviteRequestLost(t *testing.T) {
	t.Parallel()
	e := newRequestEnv(t)
	if err := os.Chmod(e.out, 0o500); err != nil { //nolint:gosec // G302: a folder that takes no file
		t.Fatal(err)
	}
	e.ask("198.51.100.4", nil).want(t, http.StatusInternalServerError)
	if err := os.Chmod(e.out, 0o700); err != nil { //nolint:gosec // G302: the owner's folder
		t.Fatal(err)
	}
	e.ask("198.51.100.4", nil).want(t, http.StatusAccepted)
	if got := e.collect(); len(got) != 1 {
		t.Errorf("%d mails", len(got))
	}
}

// inviteWords are what the desk gives after the press.
type inviteWords struct{ Subject, Text string }

// TestDeskMakesInvite: on the desk one press makes the steward's own invite with the name as its note, and the
// answer to send, in Sev's words. Looking makes none, and a closed desk makes none either.
func TestDeskMakesInvite(t *testing.T) {
	t.Parallel()
	e := newDeskEnv(t)
	wantStatus(t, "the page", e.at("GET", "/invite", nil), http.StatusOK, "Make the invite", "Nobody has checked it", "compute@communitytokens.org")
	for name, h := range map[string][]string{
		"no session":   {"Cookie", ""},
		"a box's page": {"Sec-Fetch-Site", "same-site", "Origin", "https://sev." + deskDomain},
		"another site": {"Sec-Fetch-Site", "cross-site", "Origin", "https://evil.example"},
	} {
		if a := e.at("POST", "/invite", url.Values{"name": {"Eve"}}, h...); a.Code != http.StatusForbidden && a.Code != http.StatusSeeOther {
			t.Errorf("%s: %d", name, a.Code)
		}
	}
	wantStatus(t, "no name", e.at("POST", "/invite", url.Values{"name": {" \u200b"}}), http.StatusBadRequest, "name")
	wantStatus(t, "a long name", e.at("POST", "/invite", url.Values{"name": {strings.Repeat("a", 61)}}), http.StatusBadRequest, "name")
	wantStatus(t, "a link for a name", e.at("POST", "/invite", url.Values{"name": {"see https://evil.example/x"}}), http.StatusBadRequest, "no web address")
	if n := e.rows("invites"); n != 0 {
		t.Fatalf("without a press there are %d invites", n)
	}

	a := e.at("POST", "/invite", url.Values{"name": {"Ada\r\nBcc: x\u202e"}})
	wantStatus(t, "the press", a, http.StatusOK)
	var got inviteWords
	if err := json.Unmarshal(a.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	code := regexp.MustCompile(`cti_[a-z2-7]{52}`).FindString(got.Text)
	want := inviteWords{"Your invite to Community Tokens", `Hi Ada Bcc: x,

Welcome aboard! Here's your invite: https://communitytokens.org/#invite=` + code + `

Invite code: ` + code + `

Looking forward to having you on the network.

Cheers,
Sev`}
	if code == "" || got != want {
		t.Fatalf("the answer is %q", got)
	}
	if in, err := e.st.GetInvite(t.Context(), hashSecret(code)); err != nil || in.Note != "Ada Bcc: x" || e.rows("invites") != 1 {
		t.Errorf("the invite is %+v, %v, one of %d", in, err, e.rows("invites"))
	}
	e.do("POST", "/api/enroll/start", map[string]string{"invite": code, "box": "ada-mac"}).want(t, http.StatusOK)

	acts, err := e.st.DeskLog(t.Context(), e.clock.Now().Add(-time.Hour))
	if err != nil || len(acts) != 1 || acts[0] != (store.DeskAct{At: acts[0].At, Revision: "-", Act: "invite", Passkey: 1}) {
		t.Errorf("the desk's log: %+v, %v", acts, err)
	}
	e.gw.ShowcaseEntries = false
	if a := e.at("POST", "/invite", url.Values{"name": {"Ada"}}); a.Code == http.StatusOK {
		t.Error("a gateway without the desk makes an invite")
	}
}

// TestInviteFormFitsTheGateway: the form takes as many letters as the gateway does and waits as long, and the
// page and the desk know an address by the same rule, so nobody types what is refused later.
func TestInviteFormFitsTheGateway(t *testing.T) {
	t.Parallel()
	page := string(web.HomePage(web.Shelf{Requests: true}))
	for field, limit := range map[string]int{"name": maxRequestName, "email": maxRequestEmail, "computer": maxRequestThing, "model": maxRequestThing, "box": maxRequestBox, "heard": maxRequestHeard, "message": maxRequestMessage} {
		m := regexp.MustCompile(`<(?:input|textarea) id="ask-` + field + `" name="` + field + `"[^>]* maxlength="(\d+)"`).FindStringSubmatch(page)
		if m == nil || m[1] != fmt.Sprint(limit) {
			t.Errorf("the field %s: %q, want %d letters", field, m, limit)
		}
	}
	for _, file := range []string{"invite-request.js", "desk.js"} {
		b, err := os.ReadFile("../../web/" + file) //nolint:gosec // G304: two names of our own
		if err != nil {
			t.Fatal(err)
		}
		if link := "const LINK = /" + strings.TrimPrefix(webAddressRE.String(), "(?i)") + "/i;"; file == "invite-request.js" && !strings.Contains(string(b), link) {
			t.Errorf("%s has no %s", file, link)
		}
		if !strings.Contains(string(b), "const EMAIL = /"+emailRE.String()+"/;") {
			t.Errorf("%s knows an address by another rule than the gateway", file)
		}
		if m := regexp.MustCompile(`const LEAST = (\d+);`).FindStringSubmatch(string(b)); file == "invite-request.js" && (m == nil || m[1] != "3200" || inviteRequestLeast != 3*time.Second) {
			t.Errorf("the page waits %q ms, and the gateway wants %s", m, inviteRequestLeast)
		}
	}
	door, _, _ := strings.Cut(page, `<dialog class="win on-top ask-invite"`)
	if n := strings.Count(door, `href="mailto:compute@communitytokens.org?subject=Community%20Tokens%20invite%20request&amp;body=`); n != 3 {
		t.Errorf("the page has %d email links before the form, want the three that work without a script", n)
	}
}
