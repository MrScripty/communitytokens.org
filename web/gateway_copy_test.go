package web

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestPagesNameTheirOwnGateway: every gateway serves these same pages (ADR 0062), so none of them
// says it is the Vancouver gateway or the hub, and none gives the hub's address as its own. The
// address stands in the markup only where a script puts the page's own host in its place. Our
// games and apps are the same ones for all of them, each at one address (ADR 0066). The human team is
// one for all of them too, so its mail addresses may stand there (ADR 0091), and so may our account on Bluesky,
// which is called after the hub.
func TestPagesNameTheirOwnGateway(t *testing.T) {
	comment := regexp.MustCompile(`(?m)^\s*//.*$|(?s)<!--.*?-->`)
	allowed := regexp.MustCompile(`https://[a-z-]+\.app\.communitytokens\.org/|>fighters\.app\.communitytokens\.org<|github\.com/economyofwisdom/communitytokens\.org|https://bsky\.app/profile/communitytokens\.org"|data-site-host>communitytokens\.org<|=== "communitytokens\.org"|\b(?:compute|donations|security|sysop)@communitytokens\.org\b`)
	read := func(fsys fs.FS, name string) string {
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	pages := map[string]string{"chat/messenger.html": read(chatFiles, "chat/messenger.html"), "chat/messenger.js": read(chatFiles, "chat/messenger.js")}
	names, err := fs.Glob(files, "*.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		pages[name] = read(files, name)
	}
	// A template as it is written, since a written page names in its preview the gateway that serves it, and an
	// entry its own site.
	for name, text := range allPages(t) {
		if framed(name) {
			text = read(os.DirFS("."), name)
		}
		pages[name] = text
	}
	pages["frame.html"] = frameSource
	if len(pages) < 10 {
		t.Fatalf("found %d pages and scripts", len(pages))
	}
	for name, text := range pages {
		text = allowed.ReplaceAllString(comment.ReplaceAllString(text, ""), "")
		for _, bad := range []string{"Vancouver Community", "For example Vancouver", "THIS HUB", "communitytokens.org"} {
			if i := strings.Index(text, bad); i >= 0 {
				t.Errorf("%s says %q: %s", name, bad, text[max(0, i-60):min(len(text), i+60)])
			}
		}
	}
	for _, c := range []struct{ script, text string }{
		{"app.js", `querySelectorAll("[data-site-host]")`},
		{"dashboard.js", `querySelectorAll("[data-site-host]")`},
		{"app.js", `"/install.sh | " + server + "sh -s -- --update"`},
	} {
		if !strings.Contains(pages[c.script], c.text) {
			t.Errorf("%s lacks %s", c.script, c.text)
		}
	}
}
