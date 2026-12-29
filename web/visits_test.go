package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const wantVisitsTag = `<script src="/_/visits.js" defer></script>`

// TestEveryPageCountsItsVisit: with counting on, each page that the site and the messenger serve loads
// the script that counts it, once and before every other script that waits for the page. Without it no
// page names the script.
func TestEveryPageCountsItsVisit(t *testing.T) {
	paths := []string{"/hero/sevslaptop"}
	for _, p := range Previews() {
		if p.Path != "" {
			paths = append(paths, p.Path)
		}
	}
	if len(paths) < 10 {
		t.Fatalf("the site has %d pages: %q", len(paths), paths)
	}
	for _, path := range paths {
		h := Handler()
		if path == "/messenger" {
			h = Chat()
		}
		get := func(r *http.Request) (string, string) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != 200 {
				t.Fatalf("%s: %d", path, rec.Code)
			}
			return rec.Body.String(), rec.Header().Get("ETag")
		}
		r := httptest.NewRequestWithContext(t.Context(), "GET", path, nil)
		plain, plainTag := get(r)
		if strings.Contains(plain, "visits.js") {
			t.Errorf("%s names the script while nothing is counted", path)
		}
		counted, countedTag := get(Counting(At(r, "https://communitytokens.org")))
		if strings.Count(counted, wantVisitsTag) != 1 || strings.Count(counted, "visits.js") != 1 {
			t.Errorf("%s has the script %d times, want once", path, strings.Count(counted, "visits.js"))
		}
		if first := regexp.MustCompile(`<script[^>]* defer></script>`).FindString(counted); first != wantVisitsTag {
			t.Errorf("%s: %s comes before the script that reads the address", path, first)
		}
		if strings.Replace(counted, wantVisitsTag+"\n", "", 1) != plain || countedTag == plainTag {
			t.Errorf("%s: counting changes more than the one line, or keeps the ETag", path)
		}
	}
	for _, page := range [][]byte{EntryPage(Entries()[0].Head(firstSite)), ShowcasePage(Shelf{}), HeroPage(Preview{Title: "x", Picture: "/x.png"}, firstSite)} {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
		if got := string(WithVisits(Counting(r), page)); strings.Count(got, wantVisitsTag) != 1 {
			t.Errorf("a page written by the gateway lacks the script: %.80s", got)
		}
		if got := WithVisits(r, page); string(got) != string(page) {
			t.Error("a page changed while nothing is counted")
		}
	}
	// The script comes from the site and from a box's own host.
	rec := httptest.NewRecorder()
	Chat().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/_/visits.js", nil))
	if rec.Code != 200 || rec.Body.String() != read(t, "visits.js") {
		t.Errorf("/_/visits.js: %d", rec.Code)
	}
}

// visitCalls finds the names that a page's script counts, through common.js or through the event itself,
// and visitPresses those in the list of presses in visits.js.
var (
	visitCalls   = regexp.MustCompile(`(?:\.visit\(|"ct-visit", \{ detail: )"([^"]*)"`)
	visitPresses = regexp.MustCompile(`(?m)^    \["([^"]*)", `)
)

// TestVisitNames: every name that a page counts is on the script's list, the list holds no name that
// Google keeps for itself, and each one says what happened without a word that somebody typed.
func TestVisitNames(t *testing.T) {
	js := read(t, "visits.js")
	list := regexp.MustCompile(`(?s)const EVENTS = new Set\(\[(.*?)\]\)`).FindStringSubmatch(js)
	if list == nil {
		t.Fatal("visits.js has no list of names")
	}
	var names []string
	for _, m := range regexp.MustCompile(`"([^"]*)"`).FindAllStringSubmatch(list[1], -1) {
		names = append(names, m[1])
		if !regexp.MustCompile(`^[a-z][a-z0-9_]{2,39}$`).MatchString(m[1]) || regexp.MustCompile(`^(ga|google|firebase|gtag)_`).MatchString(m[1]) {
			t.Errorf("%q is no name for an event", m[1])
		}
	}
	used := map[string]bool{}
	use := func(name string, found [][]string) {
		for _, m := range found {
			used[m[1]] = true
			if !slices.Contains(names, m[1]) {
				t.Errorf("%s counts %q, which visits.js does not know", name, m[1])
			}
		}
	}
	use("visits.js", visitPresses.FindAllStringSubmatch(js, -1))
	doors := regexp.MustCompile(`const COUNTS = \{(.*?)\};`).FindStringSubmatch(read(t, "app.js"))
	if doors == nil {
		t.Fatal("app.js has no list of the doors' steps")
	}
	use("app.js", regexp.MustCompile(`"([^"]*)"`).FindAllStringSubmatch(doors[1], -1))
	use("messenger.js", visitCalls.FindAllStringSubmatch(readChat(t, "messenger.js"), -1))
	for _, name := range ourScripts {
		if !strings.HasPrefix(name, "chat/") && name != "visits-frame.js" && name != "desk.js" { // the steward's desk counts none
			use(name, visitCalls.FindAllStringSubmatch(read(t, name), -1))
		}
	}
	for _, want := range []string{"share_opened", "share_step_2", "share_step_3", "share_step_4", "share_command_shown", "share_command_ran", "share_computer_confirmed", "key_opened", "key_made", "chat_key_made", "try_public_ai", "game_opened"} {
		if !used[want] {
			t.Errorf("no page counts %q", want)
		}
	}
}

// TestVisitsScript: the script on our pages reads the few things that the design names and no field,
// no storage and no cookie, and says nothing of the address but whether it came by an invite.
func TestVisitsScript(t *testing.T) {
	js := regexp.MustCompile(`(?m)^\s*//.*$|\s// .*$`).ReplaceAllString(read(t, "visits.js"), "")
	for _, bad := range []string{"localStorage", "sessionStorage", "document.cookie", "indexedDB", "google", "http://", "https://",
		".value", "textContent", "innerText", "location.href", "location.search.", "allow-same-origin", "document.title"} {
		if strings.Contains(js, bad) {
			t.Errorf("visits.js uses %q", bad)
		}
	}
	if strings.Contains(js, "location.hash") || strings.Count(js, "CTInvite") != 2 || !strings.Contains(js, "window.CTInvite && window.CTInvite.brought()") {
		t.Error("visits.js reads the fragment or takes more from invite-link.js than whether an invite led here")
	}
	for _, want := range []string{`setAttribute("sandbox", "allow-scripts")`, "navigator.globalPrivacyControl", "navigator.doNotTrack"} {
		if !strings.Contains(js, want) {
			t.Errorf("visits.js lacks %q", want)
		}
	}
}
