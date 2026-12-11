package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// TestHandler: the page and its files are served by name with their types; nothing else is.
func TestHandler(t *testing.T) {
	h := Handler()
	for path, ct := range map[string]string{
		"/":                                    "text/html; charset=utf-8",
		"/dashboard":                           "text/html; charset=utf-8",
		"/app.js":                              "text/javascript; charset=utf-8",
		"/style.css":                           "text/css; charset=utf-8",
		"/icon.svg":                            "image/svg+xml",
		"/fonts/InstrumentSerif-Regular.woff2": "font/woff2",
		"/fonts/InstrumentSerif-Italic.woff2":  "font/woff2",
		"/fonts/InstrumentSans.woff2":          "font/woff2",
		"/fonts/OFL-InstrumentSerif.txt":       "text/plain; charset=utf-8",
		"/fonts/OFL-InstrumentSans.txt":        "text/plain; charset=utf-8",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 || rec.Header().Get("Content-Type") != ct || rec.Body.Len() == 0 {
			t.Errorf("%s: %d %q, %d bytes", path, rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
			continue
		}
		etag := rec.Header().Get("ETag")
		if etag == "" {
			t.Errorf("%s: no ETag", path)
			continue
		}
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("If-None-Match", etag)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotModified {
			t.Errorf("%s with its ETag: %d", path, rec.Code)
		}
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("HEAD", path, nil))
		if rec.Code != 200 {
			t.Errorf("HEAD %s: %d", path, rec.Code)
		}
	}
	for _, path := range []string{"/index.html", "/dashboard.html", "/dashboard/", "/fonts/", "/fonts", "/web.go", "/web_test.go", "/nope", "/app.js/", "/../web.go"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 404 {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/", nil))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST /: %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(files, name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestPageKeepsToCSP: the page runs under script-src 'self' and style-src 'self', so it has no
// inline script, style or handler; it loads nothing from another site; it writes API values as
// text and keeps secrets in memory (rulings T6-1, T6-2).
func TestPageKeepsToCSP(t *testing.T) {
	html, js, css := read(t, "index.html"), read(t, "app.js"), read(t, "style.css")
	for _, page := range []string{"index.html", "dashboard.html"} {
		for _, re := range []string{`<style`, `\sstyle\s*=`, `\son[a-z]+\s*=`, `javascript:`, `https?://`, `//[a-z0-9.-]+\.[a-z]{2,}/`} {
			if m := regexp.MustCompile(`(?i)` + re).FindString(read(t, page)); m != "" {
				t.Errorf("%s has %q", page, m)
			}
		}
		if regexp.MustCompile(`(?is)<script\b[^>]*>\s*[^<\s]`).MatchString(read(t, page)) {
			t.Errorf("%s has an inline script", page)
		}
	}
	scripts := regexp.MustCompile(`(?is)<script\b[^>]*>`).FindAllString(html, -1)
	if len(scripts) != 1 || !strings.Contains(scripts[0], `src="/app.js"`) {
		t.Errorf("scripts %q, want one, /app.js", scripts)
	}
	if regexp.MustCompile(`(?is)<script\b[^>]*>\s*[^<\s]`).MatchString(html) {
		t.Error("index.html has an inline script")
	}
	for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function",
		"setAttribute(\"style\"", "setAttribute('style'", ".style.", "cssText", "localStorage", "sessionStorage",
		"document.cookie", "http://", "https://"} {
		if strings.Contains(js, bad) {
			t.Errorf("app.js uses %q", bad)
		}
	}
	for _, m := range regexp.MustCompile(`url\(([^)]*)\)`).FindAllStringSubmatch(css, -1) {
		if u := strings.Trim(m[1], `"' `); !strings.HasPrefix(u, "/fonts/") {
			t.Errorf("style.css loads %q", u)
		}
	}
	for _, bad := range []string{"@import", "http://", "https://", "JetBrains"} {
		if strings.Contains(css, bad) {
			t.Errorf("style.css has %q", bad)
		}
	}
}

// TestCardIDsReserved: cards take the ids "box-<name>", so no page element may have an id that
// starts with "box-", or a producer could name a box after it and take it over. The owner key
// field is a password field, so a projector never shows a typed owner key.
func TestCardIDsReserved(t *testing.T) {
	html, js := read(t, "index.html"), read(t, "app.js")
	for _, m := range regexp.MustCompile(`\sid="([^"]*)"`).FindAllStringSubmatch(html, -1) {
		if strings.HasPrefix(m[1], "box-") {
			t.Errorf("page id %q starts with box-, which cards use", m[1])
		}
	}
	if !strings.Contains(js, `el.id = "box-" + name;`) {
		t.Error("cards do not take the box- prefix")
	}
	if !regexp.MustCompile(`<input id="owner-key" type="password"`).MatchString(html) {
		t.Error("the owner key field is not a password field")
	}
}

// TestEnrollCodeNotInURL: the status poll sends the enrollment code in the X-Enroll-Code header,
// which Caddy deletes from its logs; the gateway refuses ?code= with 400.
func TestEnrollCodeNotInURL(t *testing.T) {
	js := read(t, "app.js")
	if strings.Contains(js, "code=") {
		t.Error("app.js puts a code in a URL")
	}
	if !regexp.MustCompile(`call\("GET", "/api/enroll/status", \{\s*headers: \{ "X-Enroll-Code": code, "X-Browser-Secret": en.secret \}`).
		MatchString(js) {
		t.Error("the status poll does not send the code in X-Enroll-Code")
	}
}

// TestPageCopy: the brief's sections and wording, the exact notice and operator line, and the house
// rules on every file: no em dash and none of the filler words.
func TestPageCopy(t *testing.T) {
	html, js, css := read(t, "index.html"), read(t, "app.js"), read(t, "style.css")
	text := regexp.MustCompile(`\s+`).ReplaceAllString(html, " ")
	for _, want := range []string{
		"<title>Community Tokens</title>",
		">Community Tokens<",
		"Community Compute. Community Access. Community Empowerment.",
		"Community Tokens, an initiative under the Economy of Wisdom Foundation",
		">How it works<", ">Share your computer<", ">Compute you can use<", ">Get an API key<", ">Ledger<",
		"Your prompts are processed on the producer's own computer, which can read them. " +
			"Do not send personal or confidential information. Use is subject to fair-use limits and may be " +
			"logged as counts, never as text.",
		"Waiting for your computer", "Your box is live",
		"This name is taken. To re-enroll that box, run the command on the computer that serves it, or enter its owner key.",
		"Type the confirmation code your terminal shows",
		"Save it now: it lets your own calls go first and proves you own this box",
		"Try it on each card uses this key until you close the page.",
		`lang="en-CA"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("index.html lacks %q", want)
		}
	}
	if !regexp.MustCompile(`<footer\b[^>]*>\s*<p>An initiative under the Economy of Wisdom Foundation</p>\s*</footer>`).MatchString(html) {
		t.Error("footer is not the initiative line")
	}
	dash := regexp.MustCompile(`\s+`).ReplaceAllString(read(t, "dashboard.html"), " ")
	for _, want := range []string{"<title>Community Compute Dashboard</title>", `lang="en-CA"`, `href="/style.css"`,
		"Community Tokens, an initiative under the Economy of Wisdom Foundation"} {
		if !strings.Contains(dash, want) {
			t.Errorf("dashboard.html lacks %q", want)
		}
	}
	filler := regexp.MustCompile(`(?i)\b(just|really|basically|actually|simply)\b`)
	for name, s := range map[string]string{"index.html": html, "app.js": js, "style.css": css, "dashboard.html": dash} {
		if strings.ContainsRune(s, '—') {
			t.Errorf("%s has an em dash", name)
		}
		if m := filler.FindAllString(s, -1); m != nil {
			t.Errorf("%s has filler words %q", name, m)
		}
	}
}
