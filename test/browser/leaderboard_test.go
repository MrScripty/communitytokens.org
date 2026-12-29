package browser

// The /leaderboard page in headless Chrome at 1920x1080 and 390x844, against a fake API that holds
// three founding boxes and several contributors, served beside the site's own files with the
// gateway's Content-Security-Policy. Only with CT_BROWSER=1:
//
//	CT_BROWSER=1 go test -v -count=1 -run TestLeaderboard ./test/browser/
//
// Screenshots go to dist/screenshots/, or to the directory CT_LEADERBOARD_SHOTS names.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/past5/communitytokens.org/web"
)

// leaderboardFixture is /api/leaderboard as the gateway serves it: three founding boxes, one with a
// title the admin set, and five contributors.
const leaderboardFixture = `{
 "founding": [
  {"rank": 1, "box": "harbour", "display_name": "Harbour Node", "class": "Infra Architect", "enrolled_at": "2026-12-11T20:00:00Z",
   "badges": [{"id": "genesis-member", "label": "Genesis Member", "icon": "/img/icons/laurel-24.png"},
              {"id": "gpu-contributor", "label": "GPU Contributor", "icon": "/img/icons/gpu-card-24.png"},
              {"id": "network-node", "label": "Network Node", "icon": "/img/icons/server-stack-24.png"},
              {"id": "eow-founder", "label": "EoW Founder", "icon": "/img/icons/eow-logo-24.png",
               "shield": {"png": "/img/badges/art/eow-founder-40.png", "png_2x": "/img/badges/art/eow-founder-40@2x.png",
                          "webp": "/img/badges/art/eow-founder-40.webp", "webp_2x": "/img/badges/art/eow-founder-40@2x.webp",
                          "width": 46, "height": 40, "alt": "EoW Founder"}}]},
  {"rank": 2, "box": "granville", "display_name": "Granville Rig", "class": "Compute Provider", "enrolled_at": "2026-12-11T20:05:00Z",
   "badges": [{"id": "genesis-member", "label": "Genesis Member", "icon": "/img/icons/laurel-24.png"},
              {"id": "compute-provider", "label": "Compute Provider", "icon": "/img/icons/gpu-chip-24.png"}]},
  {"rank": 3, "box": "kits", "display_name": "", "class": "Genesis Member", "enrolled_at": "2026-12-11T20:09:00Z",
   "badges": [{"id": "genesis-member", "label": "Genesis Member", "icon": "/img/icons/laurel-24.png"}]}
 ],
 "contributors": [
  {"rank": 1, "box": "harbour", "display_name": "Harbour Node", "calls": 1234, "tokens": 987654, "hours_online": 55.5},
  {"rank": 2, "box": "granville", "display_name": "Granville Rig", "calls": 400, "tokens": 120000, "hours_online": 30.2},
  {"rank": 3, "box": "kits", "display_name": "", "calls": 400, "tokens": 90000, "hours_online": 2.0},
  {"rank": 4, "box": "mount-pleasant", "display_name": "Mount Pleasant Studio With A Long Name", "calls": 12, "tokens": 3400, "hours_online": 0.5},
  {"rank": 5, "box": "strathcona", "display_name": "Strathcona", "calls": 1, "tokens": 20, "hours_online": 0.0}
 ],
 "founding_count": 3, "slots": 7, "recruitment_open": true, "founding_until": "2026-12-31"
}`

// fakeSite serves the site's files with the gateway's CSP, and /api/leaderboard from the fixture.
func fakeSite(t *testing.T) string {
	t.Helper()
	files := web.Handler()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/leaderboard", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, leaderboardFixture)
	})
	mux.HandleFunc("/api/site", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"donate_url":"","max_tokens":4096}`)
	})
	mux.Handle("/", files)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; "+
			"connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestLeaderboardPage(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	origin := fakeSite(t)
	for _, vp := range badgeViewports {
		vp.name = "leaderboard-" + vp.name
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			p.name = "page"
			if dir := os.Getenv("CT_LEADERBOARD_SHOTS"); dir != "" {
				if err := os.MkdirAll(dir, 0o750); err != nil { //nolint:gosec // G703: dir is the operator's own CT_LEADERBOARD_SHOTS, a test setting
					t.Fatal(err)
				}
				p.dir = dir
			}
			p.do("open /leaderboard", chromedp.Navigate(origin+"/leaderboard"))
			p.wait("the boards", `document.fonts.status === "loaded" && document.querySelectorAll("#hall-rows li").length === 7 &&
				document.querySelectorAll("#contrib-rows li").length === 5 && [...document.images].every((i) => i.complete)`, 10*time.Second)

			// The Hall of Fame: seven rows, the founders in order, the rest awaiting a player.
			var hall []struct {
				Rank, Name, Class string
				Mark              string
				Badges            []string
				Loaded            bool
				BadgeSize         []float64
			}
			got := eval[string](p, "the hall", `JSON.stringify([...document.querySelectorAll("#hall-rows li")].map((li) => ({
				rank: li.querySelector(".lb-rank").textContent, name: li.querySelector(".lb-name").textContent,
				class: li.querySelector(".lb-class").textContent, mark: (li.querySelector(".lb-mark") || {}).className || "",
				badges: [...li.querySelectorAll(".lb-badges img")].map((i) => i.alt),
				loaded: [...li.querySelectorAll(".lb-badges img")].every((i) => i.complete && i.naturalWidth === 24),
				badgeSize: [...li.querySelectorAll(".lb-badges img")].map((i) => i.getBoundingClientRect().width)
			})))`)
			if err := json.Unmarshal([]byte(got), &hall); err != nil {
				t.Fatal(err)
			}
			wantRows := []struct{ rank, name, class, mark string }{
				{"01", "Harbour Node", "Infra Architect", "lb-mark gold"}, {"02", "Granville Rig", "Compute Provider", "lb-mark silver"},
				{"03", "kits", "Genesis Member", "lb-mark bronze"}, {"04", "---", "Awaiting player", ""}, {"05", "---", "Awaiting player", ""},
				{"06", "---", "Awaiting player", ""}, {"07", "---", "Awaiting player", ""},
			}
			for i, w := range wantRows {
				g := hall[i]
				if g.Rank != w.rank || g.Name != w.name || g.Class != w.class || g.Mark != w.mark || !g.Loaded {
					t.Errorf("hall row %d is %+v, want %+v", i+1, g, w)
				}
				for _, sz := range g.BadgeSize {
					if sz != 24 {
						t.Errorf("hall row %d draws a badge icon %v px wide, want 24", i+1, sz)
					}
				}
			}
			if got := strings.Join(hall[0].Badges, ","); got != "Genesis Member,GPU Contributor,Network Node,EoW Founder" {
				t.Errorf("the first row's badge icons %q", got)
			}
			if len(hall[3].Badges) != 0 {
				t.Errorf("an awaiting row shows badges %q", hall[3].Badges)
			}
			// A founding player whose box holds EoW Founder shows the small gold shield beside its
			// name, 40 px tall, from the WebP at the screen's density, with its words as alt text;
			// the other players show none.
			shields := eval[string](p, "the shields", `JSON.stringify([...document.querySelectorAll("#hall-rows li")].map((li) => [...li.querySelectorAll("img.lb-shield")].map((i) => {
				const r = i.getBoundingClientRect(), n = li.querySelector(".lb-name").getBoundingClientRect();
				return { alt: i.alt, src: i.currentSrc.split("/").pop(), ok: i.complete && i.naturalWidth > 0, w: r.width, h: r.height,
					inWho: !!i.closest(".lb-who"), beside: r.left >= n.right - 1 && r.top < n.bottom && r.bottom > n.top };
			})))`)
			// No name and no class breaks inside a word, the shield's row included.
			split := eval[[]string](p, "the split words", `[...document.querySelectorAll("#hall-rows .lb-name, #hall-rows .lb-class")].flatMap((e) => {
				const t = e.firstChild, out = [];
				if (!t || t.nodeType !== 3) return out;
				for (const m of t.data.matchAll(/\S+/g)) {
					const g = document.createRange();
					g.setStart(t, m.index);
					g.setEnd(t, m.index + m[0].length);
					if (g.getClientRects().length > 1) out.push(m[0]);
				}
				return out;
			})`)
			if len(split) != 0 {
				t.Errorf("words broken across lines: %q", split)
			}
			// The shield overlaps neither the name nor the class, and both stay inside their row.
			overlaps := eval[[]string](p, "the overlaps", `[...document.querySelectorAll("#hall-rows li")].flatMap((li) => {
				const row = li.getBoundingClientRect(), out = [];
				const hit = (a, b) => a.left < b.right - 0.5 && b.left < a.right - 0.5 && a.top < b.bottom - 0.5 && b.top < a.bottom - 0.5;
				for (const s of li.querySelectorAll("img.lb-shield")) {
					const r = s.getBoundingClientRect();
					for (const c of li.querySelectorAll(".lb-name, .lb-class")) {
						const t = c.firstChild;
						if (!t || t.nodeType !== 3) continue;
						const g = document.createRange();
						g.selectNodeContents(t);
						for (const q of g.getClientRects()) if (hit(r, q)) out.push("shield over " + c.textContent);
					}
				}
				for (const c of li.querySelectorAll(".lb-name, .lb-class")) {
					const r = c.getBoundingClientRect();
					if (r.left < row.left - 0.5 || r.right > row.right + 0.5) out.push(c.textContent + " leaves its row");
				}
				return out;
			})`)
			if len(overlaps) != 0 {
				t.Errorf("hall row overlaps: %q", overlaps)
			}
			file := "eow-founder-40.webp"
			if vp.scale == 2 {
				file = "eow-founder-40@2x.webp"
			}
			wantShields := `[[{"alt":"EoW Founder","src":"` + file + `","ok":true,"w":46,"h":40,"inWho":true,"beside":true}],[],[],[],[],[],[]]`
			if shields != wantShields {
				t.Errorf("the shields read %s, want %s", shields, wantShields)
			}
			if st := p.text("#lb-status"); st != "Founding players: 3 | Join by 31 December 2026 to be one of them" {
				t.Errorf("status line %q", st)
			}

			// The marks are drawn by the stylesheet: gold, silver and bronze fills with a size.
			marks := eval[[]string](p, "the marks", `[...document.querySelectorAll("#hall-rows .lb-mark")].map((m) => {
				const b = getComputedStyle(m, "::before"), r = m.getBoundingClientRect();
				return b.backgroundColor + " " + r.width + "x" + r.height + " " + m.getAttribute("role") + " " + m.getAttribute("aria-label");
			})`)
			wantMarks := [][]string{{"rgb(240, 192, 0)", "img First place, gold"}, {"rgb(200, 208, 216)", "img Second place, silver"},
				{"rgb(205, 127, 50)", "img Third place, bronze"}}
			if len(marks) != 3 {
				t.Fatalf("%d marks, want 3", len(marks))
			}
			for i, w := range wantMarks {
				for _, part := range w {
					if !strings.Contains(marks[i], part) || strings.Contains(marks[i], " 0x0 ") {
						t.Errorf("mark %d is %q, want it to hold %q", i+1, marks[i], part)
					}
				}
			}
			if n := eval[int](p, "marks past the third", `document.querySelectorAll("#hall-rows li:nth-child(n+4) .lb-mark").length`); n != 0 {
				t.Errorf("%d marks past the third row", n)
			}

			// Top Contributors: rank, name, calls, tokens, hours online.
			top := eval[[][]string](p, "the top", `[...document.querySelectorAll("#contrib-rows li")].map((li) => [...li.children].map((c) => c.textContent))`)
			wantTop := [][]string{
				{"01", "Harbour Node", "1,234 calls", "987,654 tokens", "55.5 h online"}, {"02", "Granville Rig", "400 calls", "120,000 tokens", "30.2 h online"},
				{"03", "kits", "400 calls", "90,000 tokens", "2.0 h online"}, {"04", "Mount Pleasant Studio With A Long Name", "12 calls", "3,400 tokens", "0.5 h online"},
				{"05", "Strathcona", "1 call", "20 tokens", "0.0 h online"},
			}
			if fmt.Sprint(top) != fmt.Sprint(wantTop) {
				t.Errorf("the top board reads %v, want %v", top, wantTop)
			}
			if eval[bool](p, "the empty line", `!document.getElementById("contrib-empty").hidden`) {
				t.Errorf("the empty line shows over a board with rows")
			}

			// The invitation and the nav.
			links := eval[[]string](p, "the buttons", `["#hall-window .lb-invite a", "#new-player a", ".menubar a[href='/leaderboard']"]
				.flatMap((s) => [...document.querySelectorAll(s)].map((a) => a.textContent + "=" + a.getAttribute("href") + "=" + (a.getClientRects().length > 0)))`)
			wantLinks := []string{"Share your computer=/#share-your-computer=true", "Get an API key=/#get-an-api-key=true",
				"Yes!=/#share-your-computer=true", "Tell me more=/#how-it-works=true", "Leaderboard=/leaderboard=true"}
			if fmt.Sprint(links) != fmt.Sprint(wantLinks) {
				t.Errorf("links %v, want %v", links, wantLinks)
			}
			if h := eval[string](p, "the invitation", `document.querySelector(".lb-invite h3").textContent + "|" + document.querySelector(".lb-invite p").textContent`); h != "Insert compute to join|Your community needs you." {
				t.Errorf("invitation %q", h)
			}

			// Nothing runs over the edge of the screen, and the page lays out in the width it has.
			fits(t, p, "the leaderboard")
			over := eval[[]string](p, "the windows", `[...document.querySelectorAll(".window, .lb-screen, .lb-row")]
				.filter((e) => e.getClientRects().length > 0)
				.filter((e) => e.getBoundingClientRect().right > innerWidth + 0.5 || e.scrollWidth > e.clientWidth + 1)
				.map((e) => e.className)`)
			if len(over) > 0 {
				t.Errorf("elements wider than the screen or their own box: %q", over)
			}
			checkPage(t, p)
			checkTextSizes(t, p)
			if !vp.mobile {
				p.snap("screen", "")
			}
			p.snap("page", ".page")

			// The window buttons work on the board's windows.
			w := wbOf(p)
			w.click("minimize Top Contributors", `WB.btn("Top Contributors", "min")`)
			w.wait("Top Contributors rolled up", `WB.state("Top Contributors") === "min"`, 5*time.Second)
			w.click("restore Top Contributors", `WB.btn("Top Contributors", "min")`)
			w.wait("Top Contributors back", `WB.state("Top Contributors") === "normal"`, 5*time.Second)
			w.click("maximize Top Contributors", `WB.btn("Top Contributors", "max")`)
			w.wait("Top Contributors maximized", `WB.state("Top Contributors") === "max"`, 5*time.Second)
			p.snap("maximized", "")
			w.click("restore Top Contributors", `WB.btn("Top Contributors", "max")`)
			w.wait("Top Contributors restored", `WB.state("Top Contributors") === "normal"`, 5*time.Second)

			// The New Player Detected box is dismissed with its Close button, and comes back from the taskbar.
			w.wait("the notice shows", `WB.state("New Player Detected") === "normal"`, 5*time.Second)
			w.click("close New Player Detected", `WB.btn("New Player Detected", "close")`)
			w.wait("the notice gone", `WB.state("New Player Detected") === "closed"`, 5*time.Second)
			p.snap("dismissed", ".page")
			w.click("reopen from the taskbar", `WB.task("New Player Detected")`)
			w.wait("the notice back", `WB.state("New Player Detected") === "normal"`, 5*time.Second)

			for _, v := range eval[[]string](p, "CSP violations", `window.__csp || []`) {
				t.Errorf("CSP violation: %s", v)
			}
			p.mu.Lock()
			defer p.mu.Unlock()
			for _, u := range p.urls {
				if !strings.HasPrefix(u, origin) && !strings.HasPrefix(u, "data:") {
					t.Errorf("request to another site: %s", u)
				}
			}
			for _, pr := range p.problems {
				t.Error(pr)
			}
		})
	}
}

// TestLeaderboardAfterDeadline: until the deadline the status line names the last day to join as a
// founding player, and the free places await one. After it, on a page that stayed open too, the line
// welcomes new computers and the Hall of Fame holds the founding players alone: a place that can no
// longer be won is not drawn. The invitation to share a computer stays. An answer without a day
// promises none.
func TestLeaderboardAfterDeadline(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	f := startFakeAPI(t)
	set := func(open bool, until any, slots int, boxes ...string) {
		founding := []any{}
		for i, box := range boxes {
			founding = append(founding, map[string]any{"rank": i + 1, "box": box, "display_name": "", "class": "Genesis Member", "badges": []any{}})
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.leaderboard = map[string]any{"founding": founding, "contributors": []any{}, "founding_count": len(boxes), "slots": slots,
			"recruitment_open": open, "founding_until": until}
	}
	set(true, "2026-12-31", 7, "harbour", "kits")
	p := newTab(t, viewport{name: "leaderboard-deadline", width: 1440, height: 900, scale: 1})
	p.do("open /leaderboard", chromedp.Navigate(f.origin()+"/leaderboard"))
	reads := func(status, names string, header bool) {
		t.Helper()
		want := fmt.Sprintf("%s / %s / %v / Insert compute to join", status, names, header)
		p.wait("the hall reads "+want, `[document.getElementById("lb-status").textContent,
			[...document.querySelectorAll("#hall-rows .lb-name")].map((e) => e.textContent).join(" "),
			document.querySelector("#hall-window .lb-cols").getClientRects().length > 0,
			document.querySelector(".lb-invite h3").textContent].join(" / ") === `+jsString(want), 15*time.Second)
	}
	reads("Founding players: 2 | Join by 31 December 2026 to be one of them", "harbour kits --- --- --- --- ---", true)

	set(false, "2026-12-31", 2, "harbour", "kits")
	reads("Founding players: 2 | New computers welcome", "harbour kits", true)
	if text := p.text("#hall-window"); strings.Contains(text, "Awaiting") || strings.Contains(text, "CLOSED") {
		t.Errorf("after the deadline the window says %q", text)
	}

	set(false, "2026-12-31", 0) // a gateway that started after the deadline has no founding players
	reads("Founding players: 0 | New computers welcome", "", false)

	set(true, nil, 7, "harbour")
	reads("Founding players: 1 | New computers welcome", "harbour --- --- --- --- --- ---", true)
}

// TestLeaderboardKeepsRows: a refresh changes what changed and leaves the rest of the boards alone, so
// the focus and a selection hold, through a new order too. The focus of a row that leaves goes to its
// window's title.
func TestLeaderboardKeepsRows(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	badge := []any{map[string]any{"id": "genesis-member", "label": "Genesis Member", "icon": "/img/icons/laurel-24.png"}}
	founder := func(rank int, box, name string) map[string]any {
		return map[string]any{"rank": rank, "box": box, "display_name": name, "class": "Genesis Member", "badges": badge}
	}
	player := func(rank int, box, name string, calls int) map[string]any {
		return map[string]any{"rank": rank, "box": box, "display_name": name, "calls": calls, "tokens": 10 * calls, "hours_online": 1.5}
	}
	f := startFakeAPI(t)
	set := func(founding, contributors []any) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.leaderboard = map[string]any{"founding": founding, "contributors": contributors, "founding_count": len(founding), "slots": 7, "recruitment_open": true}
	}
	const boards = `["hall-rows", "contrib-rows"].map((id) => [...document.getElementById(id).children].map((li) =>
		(li.querySelector(".lb-mark") || { className: "" }).className.replace("lb-mark ", "") + "/" + [...li.children].map((c) => c.textContent).join("/")).join(" | ")).join(" || ")`
	const open = "/04/---/Awaiting player/ | /05/---/Awaiting player/ | /06/---/Awaiting player/ | /07/---/Awaiting player/ || "

	set([]any{founder(1, "harbour", "Harbour"), founder(2, "granville", "Granville"), founder(3, "kits", "Kits")},
		[]any{player(1, "harbour", "Harbour", 9), player(2, "granville", "Granville", 5)})
	p := newTab(t, viewport{name: "leaderboard-keeps", width: 1440, height: 900, scale: 1})
	p.do("open /leaderboard", chromedp.Navigate(f.origin()+"/leaderboard"))
	reads := func(want string) {
		t.Helper()
		p.wait("the boards read "+want, boards+` === `+jsString(want), 15*time.Second)
	}
	reads("gold/01/Harbour/Genesis Member/ | silver/02/Granville/Genesis Member/ | bronze/03/Kits/Genesis Member/ | " + open +
		"/01/Harbour/9 calls/90 tokens/1.5 h online | /02/Granville/5 calls/50 tokens/1.5 h online")
	p.do("focus a player and select a name", chromedp.Evaluate[chromedp.Void](`(() => {
		window.rows = Object.fromEntries([...document.querySelectorAll(".lb-rows a.hero-link")].map((a) => [a.closest("ol").id + " " + a.textContent, a.closest("li")]));
		window.badge = rows["hall-rows Kits"].querySelector("img");
		getSelection().selectAllChildren(rows["hall-rows Kits"].querySelector("a"));
		window.focused = rows["contrib-rows Granville"].querySelector("a");
		focused.focus();
	})()`))
	held := func(when string, focus string) {
		t.Helper()
		if got := eval[string](p, "the selection", `getSelection().toString()`); got != "Kits" {
			t.Errorf("%s the selection is %q, want Kits", when, got)
		}
		if got := eval[string](p, "the focus", `document.activeElement === focused ? "the player's link" : document.activeElement.id || document.activeElement.tagName`); got != focus {
			t.Errorf("%s the focus is on %s, want %s", when, got, focus)
		}
		if !eval[bool](p, "the rows", `rows["hall-rows Kits"].isConnected && rows["hall-rows Granville"].isConnected && rows["contrib-rows Harbour"].isConnected && badge.isConnected`) {
			t.Errorf("%s a row or a badge that stays was made anew", when)
		}
	}

	set([]any{founder(1, "harbour", "Harbour Node"), founder(2, "granville", "Granville"), founder(3, "kits", "Kits")},
		[]any{player(1, "granville", "Granville", 12), player(2, "harbour", "Harbour", 9)})
	reads("gold/01/Harbour Node/Genesis Member/ | silver/02/Granville/Genesis Member/ | bronze/03/Kits/Genesis Member/ | " + open +
		"/01/Granville/12 calls/120 tokens/1.5 h online | /02/Harbour/9 calls/90 tokens/1.5 h online")
	held("after a new order", "the player's link")

	set([]any{founder(1, "granville", "Granville"), founder(2, "kits", "Kits")}, []any{player(1, "harbour", "Harbour", 9)})
	reads("gold/01/Granville/Genesis Member/ | silver/02/Kits/Genesis Member/ | bronze/03/---/Awaiting player/ | " + open +
		"/01/Harbour/9 calls/90 tokens/1.5 h online")
	held("after a box left", "contrib-title")

	badges := func(n int) {
		many := founder(1, "granville", "Granville")
		many["badges"] = slices.Repeat(badge, n)
		set([]any{many}, []any{})
		p.wait("the link to more badges", `document.querySelector("#hall-rows .badge-more")?.textContent === "+`+strconv.Itoa(n-6)+`"`, 15*time.Second)
	}
	badges(7)
	p.do("focus the link to more badges", chromedp.Focus(chromedp.CSS("#hall-rows .badge-more")))
	badges(8)
	if got := eval[string](p, "the focus", `document.activeElement.textContent`); got != "+2" {
		t.Errorf("after one more badge the focus is on %q, want the link to more badges", got)
	}
}
