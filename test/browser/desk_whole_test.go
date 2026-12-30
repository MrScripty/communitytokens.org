package browser

import (
	"bytes"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/past5/communitytokens.org/web"
)

// aheadClock is a clock that a test puts forward.
type aheadClock struct{ by atomic.Int64 }

func (c *aheadClock) now() time.Time          { return time.Now().Add(time.Duration(c.by.Load())) }
func (c *aheadClock) forward(d time.Duration) { c.by.Add(int64(d)) }

// nextMail waits for the gateway to write a mail, takes it out of the folder as the unit does, and returns it.
func nextMail(t *testing.T, s *site) (subject, text string) {
	t.Helper()
	out := filepath.Join(s.gw.AlertDir, "out")
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); pause(t.Context(), 200*time.Millisecond) {
		files, _ := filepath.Glob(filepath.Join(out, "*.mail"))
		if len(files) == 0 {
			continue
		}
		raw, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(files[0]); err != nil {
			t.Fatal(err)
		}
		subject, text, _ = strings.Cut(string(raw), "\n\n")
		return subject, text
	}
	t.Fatal("no mail came")
	return "", ""
}

// siteGet asks the site for a page or a picture, as a visitor without a browser.
func siteGet(t *testing.T, s *site, path string) (int, []byte) {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	r.Host, r.RemoteAddr = domain, "127.0.0.1:1"
	w := httptest.NewRecorder()
	s.gw.ServeHTTP(w, r)
	body, _ := io.ReadAll(w.Body)
	return w.Code, body
}

// TestDeskWholeWay: a game, a book with a trailer and a shop, a film, a record and an artwork go from the maker to
// the shelf on a phone that is signed in. The link in the mail and Approve are the only two presses. The box then
// stands on the shelf, on its page and in the preview of its link, stands in front, comes down and comes back.
func TestDeskWholeWay(t *testing.T) {
	skipWithoutBrowser(t)
	var clock aheadClock
	s := startSiteAt(t, clock.now)
	s.gw.ShowcaseEntries, s.gw.AlertDir = true, t.TempDir()
	if err := os.Mkdir(filepath.Join(s.gw.AlertDir, "out"), 0o700); err != nil {
		t.Fatal(err)
	}
	s.gw.StartSteward(t.Context())
	p := newTab(t, viewport{name: "whole-way", width: 390, height: 664, scale: 2, mobile: true})
	p.dir = stewardDir(t)
	phone(p, true)
	register(p, s, deskCode(t, s, "Sev's phone"))

	every := ofEveryKind(t, false)
	link := regexp.MustCompile(`(?m)^http://steward\.\S+$`)
	image1 := regexp.MustCompile(`<meta property="og:image" content="([^"]+)">`)
	for _, word := range []string{"game", "book", "film", "music", "art"} {
		t.Run(word, func(t *testing.T) {
			i := slices.IndexFunc(web.Kinds(), func(k web.Kind) bool { return k.Word == word })
			m, k := every[i], web.Kinds()[i]
			revision := sendMade(t, s, []made{m})[0]
			clock.forward(16 * time.Minute)
			subject, text := nextMail(t, s)
			if err := os.WriteFile(filepath.Join(p.dir, "whole-way-"+word+"-mail.txt"), []byte(subject+"\n\n"+text), 0o600); err != nil {
				t.Fatal(err)
			}
			if want := "Community Tokens Showcase: a new " + k.Noun + " waits"; subject != want {
				t.Errorf("the subject is %q, want %q", subject, want)
			}
			links := link.FindAllString(text, -1)
			if len(links) != 1 || links[0] != deskAt(s, "/e/"+revision) || strings.Count(text, "://") != 1 {
				t.Fatalf("the mail leads to %q:\n%s", links, text)
			}
			for _, extra := range []string{m.Trailer, m.Shop} {
				if d := strings.NewReplacer("://", "[:]//", ".", "[.]").Replace(extra); !strings.Contains(text, d) {
					t.Errorf("the mail lacks %q", d)
				}
			}

			// The first press is the link, the second Approve, which is in sight without a scroll.
			openDesk(p, links[0])
			frameReady(p)
			deskFaults(t, p, word)
			p.snap(word+"-desk", "")
			if !onScreen(p, ".yes .big") {
				t.Fatal("Approve is out of sight")
			}
			p.do("press Approve where it stands", chromedp.Click(chromedp.CSS(".yes .big")))
			p.wait("the approval", `location.pathname === "/n/`+m.Name+`"`, 20*time.Second)
			settleDesk(p)
			frameReady(p)
			p.snap(word+"-approved", "")
			e := must2(t)(s.st.LiveShowcaseEntry(t.Context(), m.Name))
			if (e.Look.Letters == "none") != k.Whole() || bytes.Equal(e.Look.Cover, e.Cover) != k.Whole() {
				t.Errorf("a %s went live in %q", word, e.Look.Letters)
			}

			shown := func(want bool) {
				t.Helper()
				for _, path := range []string{"/", "/showcase", "/showcase/" + m.Name} {
					code, body := siteGet(t, s, path)
					if got := code == http.StatusOK && bytes.Contains(body, []byte(m.Title)); got != want {
						t.Errorf("%s shows it: %v, want %v (%d)", path, got, want, code)
					}
				}
			}
			shown(true)
			_, body := siteGet(t, s, "/showcase/"+m.Name)
			tag := image1.FindSubmatch(body)
			if tag == nil {
				t.Fatal("its page has no picture for a shared link")
			}
			code, pic := siteGet(t, s, strings.TrimPrefix(strings.ReplaceAll(string(tag[1]), "&amp;", "&"), s.origin))
			if size, _, err := image.DecodeConfig(bytes.NewReader(pic)); code != http.StatusOK || err != nil || size.Width != 1200 {
				t.Errorf("the preview answers %d with %+v, %v", code, size, err)
			}
			if err := os.WriteFile(filepath.Join(p.dir, "whole-way-"+word+"-preview.png"), pic, 0o600); err != nil {
				t.Fatal(err)
			}

			p.click(`form[action$="/front"] button`)
			p.wait("in front", `document.querySelector("#front-title").textContent === "It stands in front"`, 10*time.Second)
			_, home := siteGet(t, s, "/")
			if at := regexp.MustCompile(`data-entry="([a-z]+-one)"`).FindSubmatch(home); at == nil || string(at[1]) != m.Name {
				t.Errorf("the first maker's box on the landing page is %q", at)
			}
			p.click(`form[action$="/unfront"] button`)
			p.wait("not in front", `document.querySelector("#front-title").textContent === "Put it in front"`, 10*time.Second)
			p.click(`form[action$="/remove"] button`)
			p.wait("taken down", `document.querySelector("#after-title")?.textContent === "Taken down"`, 10*time.Second)
			shown(false)
			settleDesk(p)
			p.click(`form[action$="/undo"] button`)
			p.wait("undone", `location.pathname === "/n/`+m.Name+`"`, 10*time.Second)
			settleDesk(p)
			shown(true)
		})
	}

	// A film is sent back with a word, and its maker sends it again.
	t.Run("ask", func(t *testing.T) {
		m := every[slices.IndexFunc(web.Kinds(), func(k web.Kind) bool { return k.Word == "film" })]
		m.Name, m.Title = "film-two", "The Second Lamp"
		revision := sendMade(t, s, []made{m})[0]
		openDesk(p, deskAt(s, "/e/"+revision))
		p.click(`[data-sheet="ask"]`)
		p.wait("the sheet", `document.querySelector("#sheet-ask").open`, 5*time.Second)
		p.snap("film-ask", "")
		p.click(`#sheet-ask [data-ready]`)
		p.click(`#sheet-ask button.go`)
		p.wait("sent back", `document.querySelector("#after-title")?.textContent === "Sent back"`, 10*time.Second)
		settleDesk(p)
		p.snap("film-asked", "")
		e := must2(t)(s.st.ShowcaseEntryAt(t.Context(), revision))
		if e.State != "ask" || !strings.HasPrefix(e.Reason, "The poster is hard to read") {
			t.Errorf("the maker reads %s, %q", e.State, e.Reason)
		}
	})

	// Somebody holds the phone with the entry open. desk-close ends that: the press on Approve changes nothing and
	// meets the closed door, and after the passkey the entry waits as before.
	t.Run("closed", func(t *testing.T) {
		m := every[0]
		m.Name, m.Title = "game-two", "More Tide Pools"
		revision := sendMade(t, s, []made{m})[0]
		openDesk(p, deskAt(s, "/e/"+revision))
		frameReady(p)
		adminCommand(t, s, "desk-close")
		p.expect("/e/"+revision, 401)
		p.click(".yes .big")
		p.wait("the closed door", `document.querySelector("#open") !== null`, 10*time.Second)
		if e := must2(t)(s.st.ShowcaseEntryAt(t.Context(), revision)); e.State != "waiting" {
			t.Errorf("a press after desk-close made it %s", e.State)
		}
		settleDesk(p)
		p.click("#open button")
		p.wait("the entry again", `document.querySelector(".decide") !== null && location.pathname === "/e/`+revision+`"`, 15*time.Second)
		if e := must2(t)(s.st.ShowcaseEntryAt(t.Context(), revision)); e.State != "waiting" {
			t.Errorf("the passkey alone made it %s", e.State)
		}
	})

	for _, vp := range []viewport{{name: "whole-way-390", width: 390, height: 844, scale: 2, mobile: true}, {name: "whole-way-1440", width: 1440, height: 900, scale: 1}} {
		q := newTab(t, vp)
		q.dir = p.dir
		for path, sel := range map[string]string{"/": "#community-showcase", "/showcase": "main", "/showcase/book-one": "main", "/showcase/art-one": "main"} {
			openDesk(q, s.origin+path) // which waits as a page of the site needs too
			loadAll(q)
			q.snap("shelf"+regexp.MustCompile(`[^a-z]+`).ReplaceAllString(path, "-"), sel)
		}
	}
	deskFinish(p, s)
}
