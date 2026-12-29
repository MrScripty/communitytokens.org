package web

import (
	"regexp"
	"strings"
	"testing"
)

// ourStorage is every line of js outside comments that names the browser's storage.
func ourStorage(js string) []string {
	var out []string
	for _, line := range strings.Split(regexp.MustCompile(`(?m)^\s*//.*$|\s// .*$`).ReplaceAllString(js, ""), "\n") {
		if strings.Contains(line, "Storage") {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}

// TestPresenceOnEveryPage (#436, ADR 0070): an owner's status is renewed from whichever page of the
// site is open, so each one loads presence.js, the messenger of a box from its own folder.
func TestPresenceOnEveryPage(t *testing.T) {
	for _, page := range pages {
		if !strings.Contains(read(t, page), `<script src="/presence.js" defer></script>`) {
			t.Errorf("%s does not load presence.js", page)
		}
	}
	for path, want := range map[string]string{"/messenger": "/presence.js", "/": "/_/presence.js"} {
		if !strings.Contains(chatAnswer(t, path), `<script src="`+want+`" defer></script>`) {
			t.Errorf("the messenger at %s does not load %s", path, want)
		}
	}
}

// TestPresenceStorage: presence.js is the one script of the site's pages that keeps a secret in the
// browser, in localStorage and through one pair of helpers: the pass and the time of the last input.
// (frame.js keeps whether motion is paused: TestShowcaseRemembersPause.) The owner key goes in one Authorization header and is kept nowhere.
func TestPresenceStorage(t *testing.T) {
	js := read(t, "presence.js")
	got := ourStorage(js)
	want := []string{"window.localStorage.getItem(key)", "window.localStorage.setItem(key, value)", "window.localStorage.removeItem(key)"}
	if len(got) != len(want) {
		t.Errorf("presence.js names storage on %d lines, want %d: %q", len(got), len(want), got)
	}
	for _, w := range want {
		if !strings.Contains(strings.Join(got, "\n"), w) {
			t.Errorf("presence.js lacks %q", w)
		}
	}
	for _, bad := range []string{"document.cookie", "indexedDB", "http://", "https://", "console.", "sendBeacon", ".style.", "cssText"} {
		if strings.Contains(js, bad) {
			t.Errorf("presence.js uses %q", bad)
		}
	}
	for _, m := range regexp.MustCompile(`write\([^)]*\)`).FindAllString(js, -1) {
		if strings.Contains(strings.ToLower(m), "ownerkey") {
			t.Errorf("presence.js keeps the owner key: %s", m)
		}
	}
}

// TestPresenceTimes: the page renews well inside the gateway's three minutes, says away after ten
// quiet minutes and pauses after an hour.
func TestPresenceTimes(t *testing.T) {
	js := read(t, "presence.js")
	for _, want := range []string{"const RENEW = 60 * 1000;", "const AWAY_AFTER = 10 * 60 * 1000;", "const PAUSE_AFTER = 60 * 60 * 1000;"} {
		if !strings.Contains(js, want) {
			t.Errorf("presence.js lacks %q", want)
		}
	}
}

// TestPresenceCopy: the hero profile says who sees the status before anyone turns it on, the card and
// the profile label the box's status and the owner's apart, and the dashboard lists the people.
func TestPresenceCopy(t *testing.T) {
	hero, dash := squash(read(t, "hero.html")), squash(read(t, "dashboard.html"))
	for _, want := range []string{
		"Off until you turn it on.",
		"Everyone can see it, on this profile, on your box's card and in the dashboard's list of people online.",
		`<button type="button" class="btn" id="own-share" aria-describedby="own-share-who">Show when I am online</button>`,
		`<span id="hero-owner" class="hero-status" hidden></span>`,
	} {
		if !strings.Contains(hero, want) {
			t.Errorf("hero.html lacks %q", want)
		}
	}
	for _, want := range []string{
		`<h3 id="people-title" class="visually-hidden">People online</h3>`,
		`<ul id="people" class="people-list" role="list" aria-labelledby="people-title"></ul>`,
		`<p class="status owner" data-f="owner" hidden><span class="dot" aria-hidden="true"></span><span data-f="owner-status"></span></p>`,
	} {
		if !strings.Contains(dash, want) {
			t.Errorf("dashboard.html lacks %q", want)
		}
	}
	if people := regexp.MustCompile(`(?s)<section id="people-window".*?</section>`).FindString(read(t, "dashboard.html")); strings.Contains(people, "aria-live") ||
		strings.Contains(people, `role="status"`) {
		t.Error("the list of people is a live region, which would speak each time someone comes or goes")
	}
	for name, wants := range map[string][]string{
		"dashboard.js": {`"Box: online"`, `"Owner: " + `},
		"hero.js":      {`"Box: online"`, `"Owner: " + `},
	} {
		for _, want := range wants {
			if !strings.Contains(read(t, name), want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
	}
	report := regexp.MustCompile(`(?s)async function downloadNetworkReport.*?const filename`).FindString(read(t, "dashboard.js"))
	if !strings.Contains(report, "delete box.owner_status") {
		t.Error("the network report saves people's statuses to a file")
	}
	if sec := visible(read(t, "security.html")); !strings.Contains(sec, "A box owner's own status") || !strings.Contains(sec, "It keeps no history") {
		t.Error("security.html does not say what is held of an owner's status")
	}
}
