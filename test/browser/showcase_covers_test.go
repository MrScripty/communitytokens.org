package browser

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/past5/communitytokens.org/internal/store"
)

// TestShowcaseCovers: every story that has a cover of ours stands on the shelf with it, drawn in full at
// the width that the screen takes, and any other story stands in cloth with its title.
func TestShowcaseCovers(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startSite(t)
	files := []string{"echo", "fieldguide", "resilience", "civicbrief", "chronicles", "warden", "painted", "photos", "icons", ""}
	for i, id := range []string{"echo-thousand-lights", "pnw-field-guide", "resilience-kit", "civic-brief", "community-portfolio",
		"warden", "warden-qwen-image-demo", "photo-archive-200", "icon-library", "a-story-without-a-cover"} {
		if err := s.st.UpsertShowcase(t.Context(), store.Showcase{ID: id, Title: id, Summary: "A summary.", OwnerID: "box:cedar-rig", OwnerBox: "cedar-rig",
			CodeBox: "cedar-rig", CodeModel: "qwen3:8b", HTML: "<!doctype html><title>story</title>", UpdatedAt: time.Now().Add(-time.Duration(i) * time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		vp    viewport
		drawn int // the width of the file that the screen takes
	}{
		{viewport{name: "covers-1440", width: 1440, height: 1250, scale: 1}, 180},
		{viewport{name: "covers-1440-2x", width: 1440, height: 1250, scale: 2}, 360},
		{viewport{name: "covers-390-2x", width: 390, height: 844, scale: 2, mobile: true}, 240},
	} {
		t.Run(c.vp.name, func(t *testing.T) {
			p := newTab(t, c.vp)
			p.do("open /showcase", chromedp.Navigate(s.origin+"/showcase"))
			p.wait("the books", fmt.Sprintf(`document.querySelectorAll("#books [data-book]").length === %d`, len(files)), 10*time.Second)
			// Pictures below the screen load when they are asked to.
			eval[bool](p, "ask for the covers", `([...document.querySelectorAll("#books img")].forEach((i) => { i.loading = "eager"; }), true)`)
			p.wait("the covers", `[...document.querySelectorAll("#books img:not([hidden])")].every((i) => i.complete && i.naturalWidth > 0)`, 10*time.Second)
			got := eval[[]string](p, "the covers", `[...document.querySelectorAll("#books [data-book]")].map((s) => { const i = s.querySelector("img"), c = s.querySelector(".cloth");
				return i.hidden ? "cloth " + (c.checkVisibility() && c.textContent) : c.hidden && new URL(i.currentSrc).pathname; })`)
			for i, f := range files {
				want := fmt.Sprintf("/img/showcase/book-%s-%d.webp", f, c.drawn)
				if f == "" {
					want = "cloth a-story-without-a-cover"
				}
				if got[i] != want {
					t.Errorf("book %d shows %q, want %q", i+1, got[i], want)
				}
			}
			assertNoBrowserIssues(t, p, s.origin)
		})
	}
}
