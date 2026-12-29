package browser

// The /leaderboard page in headless Chrome: at 1920x1080 and 390x844 against a fake API that holds three founding
// boxes, several contributors and their computers, served beside the site's own files with the gateway's
// Content-Security-Policy, and in its other states against the stand-in API of dashboard_test.go. Only with
// CT_BROWSER=1:
//
//	CT_BROWSER=1 go test -v -count=1 -run TestLeaderboard ./test/browser/
//
// Screenshots go to dist/screenshots/, or to the directory CT_LEADERBOARD_SHOTS names. CT_LEADERBOARD_LOOK=<dir>
// saves the whole page with fifteen computers at the widths of TestLeaderboardLook.

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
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
// title the admin set, and five contributors. One of them comes without a status, as from an older gateway.
const leaderboardFixture = `{
 "founding": [
  {"rank": 1, "box": "harbour", "display_name": "Harbour Node", "class": "Infra Architect", "enrolled_at": "2026-12-11T20:00:00Z",
   "status": "online", "hardware": {"os": "macOS", "gpu": "Apple M4 Pro"},
   "badges": [{"id": "genesis-member", "label": "Genesis Member", "icon": "/img/icons/laurel-24.png"},
              {"id": "gpu-contributor", "label": "GPU Contributor", "icon": "/img/icons/gpu-card-24.png"},
              {"id": "network-node", "label": "Network Node", "icon": "/img/icons/server-stack-24.png"},
              {"id": "eow-founder", "label": "EoW Founder", "icon": "/img/icons/eow-logo-24.png",
               "shield": {"png": "/img/badges/art/eow-founder-40.png", "png_2x": "/img/badges/art/eow-founder-40@2x.png",
                          "webp": "/img/badges/art/eow-founder-40.webp", "webp_2x": "/img/badges/art/eow-founder-40@2x.webp",
                          "width": 46, "height": 40, "alt": "EoW Founder"}}]},
  {"rank": 2, "box": "granville", "display_name": "Granville Rig", "class": "Compute Provider", "enrolled_at": "2026-12-11T20:05:00Z",
   "status": "online", "hardware": {"os": "Linux", "gpu": "2× Tesla V100"},
   "badges": [{"id": "genesis-member", "label": "Genesis Member", "icon": "/img/icons/laurel-24.png"},
              {"id": "compute-provider", "label": "Compute Provider", "icon": "/img/icons/gpu-chip-24.png"}]},
  {"rank": 3, "box": "kits", "display_name": "", "class": "Genesis Member", "enrolled_at": "2026-12-11T20:09:00Z",
   "status": "offline", "hardware": {"os": "Windows", "gpu": "NVIDIA GeForce RTX 3090"},
   "badges": [{"id": "genesis-member", "label": "Genesis Member", "icon": "/img/icons/laurel-24.png"}]}
 ],
 "contributors": [
  {"rank": 1, "box": "harbour", "display_name": "Harbour Node", "calls": 1234, "tokens": 987654, "hours_online": 55.5, "status": "online", "hardware": {"os": "macOS", "gpu": "Apple M4 Pro"}},
  {"rank": 2, "box": "granville", "display_name": "Granville Rig", "calls": 400, "tokens": 120000, "hours_online": 30.2, "status": "online", "hardware": {"os": "Linux", "gpu": "2× Tesla V100"}},
  {"rank": 3, "box": "kits", "display_name": "", "calls": 400, "tokens": 90000, "hours_online": 2.0, "status": "offline", "hardware": {"os": "Windows", "gpu": "NVIDIA GeForce RTX 3090"}},
  {"rank": 4, "box": "mount-pleasant", "display_name": "Mount Pleasant Studio With A Long Name", "calls": 12, "tokens": 3400, "hours_online": 0.5, "status": "offline", "hardware": {"os": "", "gpu": ""}},
  {"rank": 5, "box": "strathcona", "display_name": "Strathcona", "calls": 1, "tokens": 20, "hours_online": 0.0}
 ],
 "founding_count": 3, "slots": 7, "recruitment_open": true, "founding_until": "2026-12-31"
}`

// fakeSite serves the site's files with the gateway's CSP, /api/leaderboard from the fixture, and what the frame and
// the machines read.
func fakeSite(t *testing.T) string {
	t.Helper()
	files := web.Handler()
	mux := http.NewServeMux()
	for path, body := range map[string]string{
		"/api/leaderboard": leaderboardFixture,
		"/api/site":        `{"donate_url":"","max_tokens":4096}`,
		"/api/stats":       `{"boxes_online":2}`,
		"/api/heroes": `{"day":"2026-12-28","hero":null,"boxes":[{"name":"harbour","kind":"mac","line":"Painted 12 pictures.","about":"media"},
			{"name":"granville","kind":"station","line":"Answered 400 calls.","about":"calls"},{"name":"kits","kind":"pc","line":"Here since 11 December.","about":"joined"}]}`,
		"/api/boxes": `[{"name":"harbour","display_name":"Harbour Node","status":"online"},{"name":"granville","display_name":"Granville Rig","status":"online"},
			{"name":"kits","display_name":"","status":"offline"}]`,
	} {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, body)
		})
	}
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
			p.wait("the boards", `document.fonts.status === "loaded" && document.querySelectorAll("#hall-rows tr").length === 7 &&
				document.querySelectorAll("#contrib-rows tr").length === 5 && document.querySelectorAll("#machines > li").length === 4 &&
				[...document.images].every((i) => i.complete || i.loading === "lazy")`, 10*time.Second)

			// The Hall of Fame: seven rows, the founders in order, the rest awaiting a player.
			var hall []struct {
				Rank, Name, Status, Class string
				Mark                      string
				Badges                    []string
				Loaded                    bool
				BadgeSize                 []float64
			}
			got := eval[string](p, "the hall", `JSON.stringify([...document.querySelectorAll("#hall-rows tr")].map((li) => ({
				rank: li.querySelector(".lb-rank").textContent, name: li.querySelector(".lb-name").textContent,
				status: (li.querySelector(".mark") || { textContent: "" }).textContent,
				class: li.querySelector(".lb-class").textContent, mark: (li.querySelector(".lb-mark") || {}).className || "",
				badges: [...li.querySelectorAll(".lb-badges img")].map((i) => i.alt),
				loaded: [...li.querySelectorAll(".lb-badges img")].every((i) => i.complete && i.naturalWidth === 24),
				badgeSize: [...li.querySelectorAll(".lb-badges img")].map((i) => i.getBoundingClientRect().width)
			})))`)
			if err := json.Unmarshal([]byte(got), &hall); err != nil {
				t.Fatal(err)
			}
			wantRows := []struct{ rank, name, status, class, mark string }{
				{"01", "Harbour Node", "Awake", "Infra Architect", "lb-mark gold"}, {"02", "Granville Rig", "Awake", "Compute Provider", "lb-mark silver"},
				{"03", "kits", "Asleep", "Genesis Member", "lb-mark bronze"}, {"04", "---", "", "Awaiting player", ""}, {"05", "---", "", "Awaiting player", ""},
				{"06", "---", "", "Awaiting player", ""}, {"07", "---", "", "Awaiting player", ""},
			}
			for i, w := range wantRows {
				g := hall[i]
				if g.Rank != w.rank || g.Name != w.name || g.Status != w.status || g.Class != w.class || g.Mark != w.mark || !g.Loaded {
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
			// Each player has its computer, the kind of its hardware, lit while it is online and dark while it is not. A
			// free place has none.
			figures := eval[[]string](p, "the figures", `[...document.querySelectorAll("#hall-rows tr, #contrib-rows tr")].map((r) => [...r.querySelectorAll(".seat .pet")].map((i) => i.getAttribute("src").split("/").pop()).join("+"))`)
			wantFigures := []string{"computer-mac.webp", "computer-station.webp", "computer-pc-asleep.webp", "", "", "", "",
				"computer-mac.webp", "computer-station.webp", "computer-pc-asleep.webp", "computer-pc-asleep.webp", "computer-pc-asleep.webp"}
			if !slices.Equal(figures, wantFigures) {
				t.Errorf("the figures are %q, want %q", figures, wantFigures)
			}
			// A founding player whose box holds EoW Founder shows the small gold shield beside its
			// name, from the WebP at the screen's density, with its words as alt text; the other players show none.
			shields := eval[string](p, "the shields", `JSON.stringify([...document.querySelectorAll("#hall-rows tr")].map((li) => [...li.querySelectorAll("img.lb-shield")].map((i) => {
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
			overlaps := eval[[]string](p, "the overlaps", `[...document.querySelectorAll("#hall-rows tr")].flatMap((li) => {
				const row = li.getBoundingClientRect(), out = [];
				const hit = (a, b) => a.left < b.right - 0.5 && b.left < a.right - 0.5 && a.top < b.bottom - 0.5 && b.top < a.bottom - 0.5;
				for (const s of li.querySelectorAll("img.lb-shield, .seat")) {
					const r = s.getBoundingClientRect();
					for (const c of li.querySelectorAll(".lb-name, .lb-class, .mark")) {
						const t = c.firstChild;
						if (!t || t.nodeType !== 3) continue;
						const g = document.createRange();
						g.selectNodeContents(t);
						for (const q of g.getClientRects()) if (hit(r, q)) out.push(s.className + " over " + c.textContent);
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

			// The marks are cups of gold, silver and bronze, each with its words and a size.
			marks := eval[[]string](p, "the marks", `[...document.querySelectorAll("#hall-rows .lb-mark")].map((m) => {
				const r = m.getBoundingClientRect();
				return m.getAttribute("src").split("/").pop() + " " + m.alt + " " + (m.complete && m.naturalWidth > 0 && r.width >= 24 && r.height >= 24);
			})`)
			if want := []string{"cup-gold.webp First place, gold true", "cup-silver.webp Second place, silver true", "cup-bronze.webp Third place, bronze true"}; !slices.Equal(marks, want) {
				t.Errorf("the marks are %q, want %q", marks, want)
			}
			if n := eval[int](p, "marks past the third", `document.querySelectorAll("#hall-rows tr:nth-child(n+4) .lb-mark").length`); n != 0 {
				t.Errorf("%d marks past the third row", n)
			}

			// Top Contributors: rank, name, calls, tokens, hours online, each with its unit as text.
			top := eval[[][]string](p, "the top", `[...document.querySelectorAll("#contrib-rows tr")].map((r) => [".lb-rank", ".hero-link"].map((s) => r.querySelector(s).textContent)
				.concat([...r.querySelectorAll(".lb-figure")].map((c) => c.textContent)))`)
			wantTop := [][]string{
				{"01", "Harbour Node", "1,234 calls", "987,654 tokens", "55.5 h online"}, {"02", "Granville Rig", "400 calls", "120,000 tokens", "30.2 h online"},
				{"03", "kits", "400 calls", "90,000 tokens", "2.0 h online"}, {"04", "Mount Pleasant Studio With A Long Name", "12 calls", "3,400 tokens", "0.5 h online"},
				{"05", "Strathcona", "1 call", "20 tokens", "0.0 h online"},
			}
			if fmt.Sprint(top) != fmt.Sprint(wantTop) {
				t.Errorf("the top board reads %v, want %v", top, wantTop)
			}
			units := eval[bool](p, "the units", `[...document.querySelectorAll("#contrib-rows .lb-unit")].every((u) => (u.getBoundingClientRect().width > 8) === `+strconv.FormatBool(vp.mobile)+`)`)
			if !units {
				t.Error("the units show beside the names of the columns, or are missing where those are hidden")
			}
			if eval[bool](p, "the empty line", `!document.getElementById("contrib-empty").hidden`) {
				t.Errorf("the empty line shows over a board with rows")
			}
			// Both boards stay tables for a screen reader where the rows are laid out as slips.
			if roles := eval[string](p, "the roles", `[...document.querySelectorAll(".lb")].map((t) => [t.getAttribute("role"), !!t.getAttribute("aria-labelledby"),
				[...t.rows].every((r) => r.getAttribute("role") === "row" && [...r.cells].every((c) => ["columnheader", "rowheader", "cell"].includes(c.getAttribute("role"))))].join()).join(" ")`); roles != "table,true,true table,true,true" {
				t.Errorf("the tables' roles are %q", roles)
			}

			// The invitations and the menu.
			links := eval[[]string](p, "the buttons", `["#join-window a", "#new-player a"]
				.flatMap((s) => [...document.querySelectorAll(s)].map((a) => a.textContent + "=" + a.getAttribute("href") + "=" + (a.getClientRects().length > 0)))
				.concat([...document.querySelectorAll('#menu a[aria-current="page"]')].map((a) => a.textContent + "=" + a.getAttribute("href")))`)
			wantLinks := []string{"Share your computer=/#share-your-computer=true", "Get an API key=/#get-an-api-key=true",
				"Yes!=/#share-your-computer=true", "Tell me more=/#how-it-works=true", "Leaderboard=/leaderboard"}
			if fmt.Sprint(links) != fmt.Sprint(wantLinks) {
				t.Errorf("links %v, want %v", links, wantLinks)
			}
			if h := eval[string](p, "the invitation", `document.querySelector("#join-window h2").textContent + "|" + document.querySelector("#join-window .window-body p").textContent`); h != "Insert compute to join|Your community needs you." {
				t.Errorf("invitation %q", h)
			}
			if next := eval[string](p, "the next place", `[document.querySelector("#next-player").checkVisibility(), document.querySelector("#next-player p").textContent, document.querySelector("#next-player a").textContent, document.querySelector("#next-player a").getAttribute("href")].join("|")`); next != "true|Place 4 is free. Is it yours?|Take place 4|/#share-your-computer" {
				t.Errorf("the next place says %q", next)
			}

			// Nothing runs over the edge of the screen, and the page lays out in the width it has.
			for _, f := range eval[[]string](p, "faults", pageFaults) {
				t.Error(f)
			}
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
			p.snap("page", "#main")

			// The window buttons work on the board's windows. A phone has no Maximize.
			w := wbOf(p)
			w.click("minimize Top Contributors", `WB.btn("Top Contributors", "min")`)
			w.wait("Top Contributors rolled up", `WB.state("Top Contributors") === "min"`, 5*time.Second)
			w.click("restore Top Contributors", `WB.btn("Top Contributors", "min")`)
			w.wait("Top Contributors back", `WB.state("Top Contributors") === "normal"`, 5*time.Second)
			w.dblclick("maximize Top Contributors", `WB.title(WB.win("Top Contributors"))`)
			w.wait("Top Contributors maximized", `WB.state("Top Contributors") === "max"`, 5*time.Second)
			p.snap("maximized", "")
			w.dblclick("restore Top Contributors", `WB.title(WB.win("Top Contributors"))`)
			w.wait("Top Contributors restored", `WB.state("Top Contributors") === "normal"`, 5*time.Second)

			// The New Player Detected box is dismissed with its Close button, and comes back from the taskbar.
			w.wait("the notice shows", `WB.state("New Player Detected") === "normal"`, 5*time.Second)
			w.click("close New Player Detected", `WB.btn("New Player Detected", "close")`)
			w.wait("the notice gone", `WB.state("New Player Detected") === "closed"`, 5*time.Second)
			p.snap("dismissed", "#main")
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

// board makes the stand-in API answer /api/leaderboard with v from now on.
func (f *fakeAPI) board(v map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.leaderboard = v
}

// founderRow is a founding player as the gateway serves it, without a status, as an older one does.
func founderRow(rank int, box, name string) map[string]any {
	return map[string]any{"rank": rank, "box": box, "display_name": name, "class": "Genesis Member",
		"badges": []any{map[string]any{"id": "genesis-member", "label": "Genesis Member", "icon": "/img/icons/laurel-24.png"}}}
}

// computer gives row the status and the hardware of its box.
func computer(row map[string]any, status, os, gpu string) map[string]any {
	row["status"], row["hardware"] = status, map[string]any{"os": os, "gpu": gpu}
	return row
}

// founders is /api/leaderboard with these founding players until the deadline, and no contributors.
func founders(rows ...map[string]any) map[string]any {
	list := []any{}
	for _, r := range rows {
		list = append(list, r)
	}
	return map[string]any{"founding": list, "contributors": []any{}, "founding_count": len(rows), "slots": max(7, len(rows)),
		"recruitment_open": true, "founding_until": "2026-12-31"}
}

// TestLeaderboardAfterDeadline: until the deadline the status line names the last day to join as a
// founding player, the free places await one, and a line offers the next place. After it, on a page that stayed
// open too, both lines welcome new computers and the Hall of Fame holds the founding players alone: a place that
// can no longer be won is not drawn. The invitation to share a computer stays. An answer without a day
// promises none.
func TestLeaderboardAfterDeadline(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	f := startFakeAPI(t)
	set := func(open bool, until any, slots int, boxes ...string) {
		var rows []map[string]any
		for i, box := range boxes {
			rows = append(rows, founderRow(i+1, box, ""))
		}
		v := founders(rows...)
		v["slots"], v["recruitment_open"], v["founding_until"] = slots, open, until
		f.board(v)
	}
	set(true, "2026-12-31", 7, "harbour", "kits")
	p := newTab(t, viewport{name: "leaderboard-deadline", width: 1440, height: 900, scale: 1})
	p.do("open /leaderboard", chromedp.Navigate(f.origin()+"/leaderboard"))
	reads := func(status, names string, header bool, next, line string) {
		t.Helper()
		want := fmt.Sprintf("%s / %s / %v / %s / %s / Insert compute to join", status, names, header, next, line)
		p.wait("the hall reads "+want, `[document.getElementById("lb-status").textContent,
			[...document.querySelectorAll("#hall-rows .lb-name")].map((e) => e.textContent).join(" "),
			document.querySelector("#hall-window thead").getClientRects().length > 0,
			document.querySelector("#next-player").checkVisibility() ? document.querySelector("#next-player a").textContent : "",
			document.querySelector("#hall-empty").checkVisibility() ? document.querySelector("#hall-empty").textContent : "",
			document.querySelector("#join-title").textContent].join(" / ") === `+jsString(want), 15*time.Second)
	}
	reads("Founding players: 2 | Join by 31 December 2026 to be one of them", "harbour kits --- --- --- --- ---", true, "Take place 3", "")

	set(false, "2026-12-31", 2, "harbour", "kits")
	reads("Founding players: 2 | New computers welcome", "harbour kits", true, "Share yours", "")
	if text := p.text("#hall-window"); strings.Contains(text, "Awaiting") || strings.Contains(text, "CLOSED") {
		t.Errorf("after the deadline the window says %q", text)
	}
	p.snap("closed", "#main")

	set(false, "2026-12-31", 0) // a gateway that started after the deadline has no founding players
	reads("Founding players: 0 | New computers welcome", "", false, "Share yours", "Founding players joined by 31 December 2026.")
	p.snap("nobody", "")

	set(true, nil, 7, "harbour")
	reads("Founding players: 1 | New computers welcome", "harbour --- --- --- --- --- ---", true, "Take place 2", "")
	p.finish(&site{port: f.port})
}

// TestLeaderboardKeepsRows: a refresh changes what changed and leaves the rest of the boards alone, so
// the focus and a selection hold, through a new order too. The focus of a row that leaves goes to its
// window's title.
func TestLeaderboardKeepsRows(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	player := func(rank int, box, name string, calls int) map[string]any {
		return map[string]any{"rank": rank, "box": box, "display_name": name, "calls": calls, "tokens": 10 * calls, "hours_online": 1.5}
	}
	f := startFakeAPI(t)
	set := func(founding []map[string]any, contributors ...any) {
		v := founders(founding...)
		v["contributors"] = contributors
		if contributors == nil {
			v["contributors"] = []any{}
		}
		f.board(v)
	}
	const boards = `["hall-rows", "contrib-rows"].map((id) => [...document.getElementById(id).children].map((li) =>
		(li.querySelector(".lb-mark") || { className: "" }).className.replace("lb-mark ", "") + "/" + [...li.children].map((c) => c.textContent).join("/")).join(" | ")).join(" || ")`
	const open = "/04/---/Awaiting player/ | /05/---/Awaiting player/ | /06/---/Awaiting player/ | /07/---/Awaiting player/ || "

	set([]map[string]any{founderRow(1, "harbour", "Harbour"), founderRow(2, "granville", "Granville"), founderRow(3, "kits", "Kits")},
		player(1, "harbour", "Harbour", 9), player(2, "granville", "Granville", 5))
	p := newTab(t, viewport{name: "leaderboard-keeps", width: 1440, height: 900, scale: 1})
	p.do("open /leaderboard", chromedp.Navigate(f.origin()+"/leaderboard"))
	reads := func(want string) {
		t.Helper()
		p.wait("the boards read "+want, boards+` === `+jsString(want), 15*time.Second)
	}
	reads("gold/01/Harbour/Genesis Member/ | silver/02/Granville/Genesis Member/ | bronze/03/Kits/Genesis Member/ | " + open +
		"/01/Harbour/9 calls/90 tokens/1.5 h online | /02/Granville/5 calls/50 tokens/1.5 h online")
	p.do("focus a player and select a name", chromedp.Evaluate[chromedp.Void](`(() => {
		window.rows = Object.fromEntries([...document.querySelectorAll(".lb-rows a.hero-link")].map((a) => [a.closest("tbody").id + " " + a.textContent, a.closest("tr")]));
		window.badge = rows["hall-rows Kits"].querySelector(".lb-badges img");
		window.kept = rows["hall-rows Kits"].querySelector(".seat .pet");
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
		if !eval[bool](p, "the rows", `rows["hall-rows Kits"].isConnected && rows["hall-rows Granville"].isConnected && rows["contrib-rows Harbour"].isConnected && badge.isConnected && kept.isConnected`) {
			t.Errorf("%s a row, a badge or a figure that stays was made anew", when)
		}
	}

	set([]map[string]any{founderRow(1, "harbour", "Harbour Node"), founderRow(2, "granville", "Granville"), founderRow(3, "kits", "Kits")},
		player(1, "granville", "Granville", 12), player(2, "harbour", "Harbour", 9))
	reads("gold/01/Harbour Node/Genesis Member/ | silver/02/Granville/Genesis Member/ | bronze/03/Kits/Genesis Member/ | " + open +
		"/01/Granville/12 calls/120 tokens/1.5 h online | /02/Harbour/9 calls/90 tokens/1.5 h online")
	held("after a new order", "the player's link")

	set([]map[string]any{founderRow(1, "granville", "Granville"), founderRow(2, "kits", "Kits")}, player(1, "harbour", "Harbour", 9))
	reads("gold/01/Granville/Genesis Member/ | silver/02/Kits/Genesis Member/ | bronze/03/---/Awaiting player/ | " + open +
		"/01/Harbour/9 calls/90 tokens/1.5 h online")
	held("after a box left", "contrib-title")

	badges := func(n int) {
		many := founderRow(1, "granville", "Granville")
		one, _ := many["badges"].([]any)
		many["badges"] = slices.Repeat(one, n)
		set([]map[string]any{many})
		p.wait("the link to more badges", `document.querySelector("#hall-rows .badge-more")?.textContent === "+`+strconv.Itoa(n-6)+`"`, 15*time.Second)
	}
	badges(7)
	p.do("focus the link to more badges", chromedp.Focus(chromedp.CSS("#hall-rows .badge-more")))
	badges(8)
	if got := eval[string](p, "the focus", `document.activeElement.textContent`); got != "+2" {
		t.Errorf("after one more badge the focus is on %q, want the link to more badges", got)
	}
	p.finish(&site{port: f.port})
}

const podium = `[...document.querySelectorAll("#podium .step")].map((s) => s.dataset.place + " " + [...s.querySelectorAll(".pet")].map((i) => i.getAttribute("src").split("/").pop()).join("+") + " " + s.querySelector(".step-name").textContent).join(" | ")`

// TestLeaderboardPodium: the first three founding players stand on the podium as their own computers. One that goes
// offline falls asleep where it stands. A step that nobody holds stays empty, with one, two or no founding player
// too. For a screen reader the podium is a picture of the first rows, so it has nothing to say and nothing to focus.
func TestLeaderboardPodium(t *testing.T) {
	skipWithoutBrowser(t)
	f := startFakeAPI(t)
	first := func(status string) map[string]any {
		return computer(founderRow(1, "harbour", "Harbour"), status, "macOS", "Apple M4 Pro")
	}
	warden := computer(founderRow(2, "warden", ""), "online", "Linux", "2× Tesla V100-SXM2-16GB")
	third := founderRow(3, "kits", "Kits") // a gateway that sends no status
	f.board(founders(first("online"), warden, third))
	p := newTab(t, viewport{name: "leaderboard-podium", width: 1440, height: 900, scale: 1})
	openShowcase(p, f.origin()+"/leaderboard")
	stands := func(what, want string) {
		t.Helper()
		p.wait(what, podium+` === `+jsString(want), 15*time.Second)
	}
	const rest = "2 computer-station.webp+character-warden.webp warden | "
	stands("three computers", rest+"1 computer-mac.webp Harbour | 3 computer-pc-asleep.webp Kits")
	if got := eval[string](p, "the words of a status", `[...document.querySelectorAll("#hall-rows tr")].slice(0, 3).map((r) => (r.querySelector(".mark") || { textContent: "-" }).textContent).join()`); got != "Awake,Awake,-" {
		t.Errorf("the rows say %q; a status that did not come has no word", got)
	}
	if got := eval[int](p, "what a screen reader meets", `document.querySelector("#podium").getAttribute("aria-hidden") === "true" ? [...document.querySelectorAll("#podium a")].filter((a) => a.tabIndex >= 0).length : -1`); got != 0 {
		t.Errorf("the podium is in the way of a screen reader or of Tab (%d)", got)
	}
	// The pixel font's 2 reads as an 8 at this size, so the places have the figures of the score boards.
	if got := eval[string](p, "the font of the places", `[...new Set([...document.querySelectorAll("#podium .block b")].map((b) => getComputedStyle(b).fontFamily.split(",")[0]))].join()`); got != "VT323" {
		t.Errorf("the places on the podium are written in %s, want VT323", got)
	}
	if got := eval[string](p, "where a figure leads", `document.querySelector('#podium [data-place="1"] a').getAttribute("href")`); got != "/hero/harbour" {
		t.Errorf("the first step leads to %q", got)
	}
	if cut := eval[[]string](p, "figures off their steps", `[...document.querySelectorAll("#podium .step")].filter((s) => {
		const i = s.querySelector(".pet").getBoundingClientRect(), b = s.querySelector(".block").getBoundingClientRect();
		return Math.abs(i.bottom - b.top) > 10 || Math.abs((i.left + i.right) / 2 - (b.left + b.right) / 2) > 40;
	}).map((s) => s.dataset.place)`); len(cut) > 0 {
		t.Errorf("a figure does not stand on its step: %q", cut)
	}
	p.snap("three", "")
	eval[bool](p, "remember the figure", `(window.kept = document.querySelector('#podium [data-place="1"] .pet'), true)`)
	f.board(founders(first("offline"), warden, third))
	stands("the first asleep", rest+"1 computer-mac-asleep.webp Harbour | 3 computer-pc-asleep.webp Kits")
	if !eval[bool](p, "the same figure", `kept.isConnected`) {
		t.Error("a computer that falls asleep was made anew")
	}
	f.board(founders(first("online"), warden))
	stands("two", rest+"1 computer-mac.webp Harbour | 3  ")
	f.board(founders(first("online")))
	stands("one", "2   | 1 computer-mac.webp Harbour | 3  ")
	p.snap("one", "")
	f.board(founders())
	stands("nobody", "2   | 1   | 3  ")
	for _, fault := range eval[[]string](p, "faults", pageFaults) {
		t.Errorf("with nobody: %s", fault)
	}
	p.finish(&site{port: f.port})
}

// TestLeaderboardAnswers: until the scores come both boards say that they wait. A failure stands in the status bar and
// leaves the figures that came before. The page says it once, and the next good answer takes it away.
func TestLeaderboardAnswers(t *testing.T) {
	skipWithoutBrowser(t)
	f := startFakeAPI(t)
	const path = "/api/leaderboard"
	f.board(founders(founderRow(1, "harbour", "Harbour")))
	f.setDown(path)
	p := newTab(t, viewport{name: "leaderboard-answers", width: 1440, height: 900, scale: 1})
	p.expect(path, 500)
	openShowcase(p, f.origin()+"/leaderboard")
	const state = `[document.querySelector("#board-error").textContent, ...["#hall-empty", "#contrib-empty"].map((s) => document.querySelector(s).checkVisibility() ? document.querySelector(s).textContent : ""),
		document.querySelectorAll("#hall-rows tr").length, document.querySelectorAll("#hall-window thead, #contrib-window thead").length && [...document.querySelectorAll(".lb thead")].filter((h) => h.checkVisibility()).length].join("|")`
	reads := func(what, want string) {
		t.Helper()
		p.wait(what, state+` === `+jsString(want), 15*time.Second)
	}
	const failed = "The server answered 500."
	reads("the wait", failed+"|Waiting for the scores.|Waiting for the scores.|0|0")
	p.snap("waiting", "")
	f.setDown()
	reads("the scores", "||A box appears here once it answers a call.|7|1")
	f.setDown(path)
	eval[bool](p, "count the messages", `(window.said = 0, new MutationObserver((l) => { window.said += l.length; }).observe(document.querySelector("#board-error"), { childList: true, characterData: true, subtree: true }), true)`)
	reads("a failure over the figures", failed+"||A box appears here once it answers a call.|7|1")
	at := f.hit(path)
	for f.hit(path) < at+2 {
		pause(t.Context(), 200*time.Millisecond)
	}
	if n := eval[int](p, "the messages", `window.said`); n != 1 {
		t.Errorf("the same failure was written %d times", n)
	}
	p.snap("failed", "")
	f.setDown()
	reads("the scores again", "||A box appears here once it answers a call.|7|1")
	p.finish(&site{port: f.port})
}

// arcade is the network of theFifteen, all of them founding players, with ten contributors.
type arcade struct {
	*fakeAPI
	rows, top []map[string]any
}

// deal makes the stand-in API answer with the arcade's rows as they are now.
func (f *arcade) deal() {
	list := []any{}
	for i, r := range f.top {
		r["rank"] = i + 1
		list = append(list, r)
	}
	v := founders(f.rows...)
	v["contributors"] = list
	f.board(v)
}

func startArcadeAPI(t *testing.T) *arcade {
	t.Helper()
	f := &arcade{fakeAPI: startHeroesAPI(t)}
	hw := map[string][2]string{"mac": {"macOS", "Apple M4 Pro"}, "pc": {"Linux", "NVIDIA GeForce RTX 3090"}, "station": {"Linux", "2× Tesla V100-SXM2-16GB"}}
	icon := func(id, label, file string, order int) map[string]any {
		return map[string]any{"id": id, "label": label, "icon": "/img/icons/" + file + "-24.png", "show_order": order}
	}
	all := []any{icon("genesis-member", "Genesis Member", "laurel", 4), icon("gpu-contributor", "GPU Contributor", "gpu-card", 22), icon("compute-provider", "Compute Provider", "gpu-chip", 23),
		icon("network-node", "Network Node", "server-stack", 20), icon("public-ai-supporter", "Public AI Supporter", "globe", 19), icon("ai-worker", "AI Worker", "robot", 8),
		icon("speed-tuner", "Speed Tuner", "speed-gauge", 10), icon("clean-streak", "Clean Streak", "shield-check", 11), icon("cuda-runner", "CUDA Runner", "lightning-bolt", 18)}
	callsOf := map[string]int{}
	for i, b := range theFifteen {
		status := map[bool]string{true: "offline", false: "online"}[b.off]
		r := computer(founderRow(i+1, b.name, b.display), status, hw[b.kind][0], hw[b.kind][1])
		r["class"], r["badges"] = "Public AI Supporter", all[:4+i*5%6]
		f.rows = append(f.rows, r)
		calls, _ := b.usage["requests_served"].(int)
		callsOf[b.name] = calls
		f.top = append(f.top, computer(map[string]any{"box": b.name, "display_name": b.display, "calls": calls, "tokens": calls * 2617, "hours_online": float64(20*(15-i)) + 0.4}, status, hw[b.kind][0], hw[b.kind][1]))
	}
	shield := icon("eow-founder", "EoW Founder", "eow-logo", 1)
	shield["shield"] = map[string]any{"png": "/img/badges/art/eow-founder-40.png", "png_2x": "/img/badges/art/eow-founder-40@2x.png",
		"webp": "/img/badges/art/eow-founder-40.webp", "webp_2x": "/img/badges/art/eow-founder-40@2x.webp", "width": 46, "height": 40, "alt": "EoW Founder"}
	f.rows[0]["badges"] = append(slices.Clone(all), shield)
	slices.SortStableFunc(f.top, func(a, b map[string]any) int { return callsOf[fmt.Sprint(b["box"])] - callsOf[fmt.Sprint(a["box"])] })
	f.top = f.top[:10]
	f.deal()
	return f
}

const machines = `[...document.querySelectorAll("#machines > li[data-box]")].map((li) => [li.dataset.box, li.querySelector(".cab-name").textContent, li.classList.contains("on") ? "on" : "off", li.querySelector(".cab-line").textContent, li.querySelector("a").getAttribute("href")].join("|"))`

// TestLeaderboardMachines: every computer that the front page may show has a machine in the arcade, in the order they
// joined, with its name, the gateway's line that praises it and the way to its Hero Profile. The machine is lit while the
// computer is online. The last one is free and leads to the form. A computer that the steward took off the front page has
// none here either.
func TestLeaderboardMachines(t *testing.T) {
	skipWithoutBrowser(t)
	f := startArcadeAPI(t)
	for _, vp := range []viewport{
		{name: "leaderboard-machines-1440", width: 1440, height: 900, scale: 1},
		{name: "leaderboard-machines-390", width: 390, height: 844, scale: 1, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := newTab(t, vp)
			openShowcase(p, f.origin()+"/leaderboard")
			p.wait("the machines", `document.querySelectorAll("#machines > li[data-box]").length === 15`, 10*time.Second)
			got := eval[[]string](p, "the machines", machines)
			for i, b := range theFifteen {
				want := strings.Join([]string{b.name, b.display, map[bool]string{true: "off", false: "on"}[b.off], b.line, "/hero/" + b.name}, "|")
				if got[i] != want {
					t.Errorf("machine %d is %q, want %q", i+1, got[i], want)
				}
			}
			if got := p.text("#players-now"); got != "10 awake, 5 asleep, 1 machine free" {
				t.Errorf("the count says %q", got)
			}
			if got := eval[string](p, "the free machine", `[...document.querySelectorAll("#machines > li")].pop().querySelector("a").getAttribute("href") + " " + document.querySelector("#machines .cab-free .cab-name").textContent`); got != "/#share-your-computer Machine 16" {
				t.Errorf("the last machine is %q", got)
			}
			if got := eval[string](p, "what is said of a sleeper", `document.querySelector('#machines [data-box="rocky"] a').textContent.replace(/\s+/g, " ").trim()`); got != "Mac Mini M6, asleep. Wrote for “Echo and the Thousand Lights”." {
				t.Errorf("a screen reader hears %q", got)
			}
			for _, fault := range eval[[]string](p, "faults", pageFaults) {
				t.Error(fault)
			}
			rows := eval[int](p, "the rows", `new Set([...document.querySelectorAll("#machines > li")].map((l) => Math.round(l.getBoundingClientRect().top))).size`)
			if want := map[bool]int{true: 1, false: 2}[vp.mobile]; rows != want {
				t.Errorf("the machines stand in %d rows, want %d", rows, want)
			}
			if vp.mobile {
				if x := eval[float64](p, "where the aisle stands", `document.querySelector(".aisle").scrollLeft`); x != 0 {
					t.Errorf("the aisle begins %.0f px along", x)
				}
				// They slide, and the focus brings a machine into sight.
				p.do("the last machine", chromedp.Evaluate[chromedp.Void](`document.querySelector("#machines .cab-free a").focus()`))
				p.wait("it in sight", `(() => { const r = document.querySelector("#machines .cab-free a").getBoundingClientRect(); return r.left >= 0 && r.right <= innerWidth; })()`, 3*time.Second)
			}
			p.do("the machines in sight", chromedp.Evaluate[chromedp.Void](`document.querySelector("#players").scrollIntoView({ block: "start", behavior: "instant" })`))
			p.snap("machines", "")
			p.finish(&site{port: f.port})
		})
	}

	// The boards' reads come first with the news that a computer went offline, and a computer taken off goes.
	p := newTab(t, viewport{name: "leaderboard-machines-change", width: 1440, height: 900, scale: 1})
	openShowcase(p, f.origin()+"/leaderboard")
	p.wait("apr awake", `!!document.querySelector('#machines [data-box="apr"].on')`, 10*time.Second)
	f.rows[1], f.top = computer(maps.Clone(f.rows[1]), "offline", "Linux", ""), nil
	f.deal()
	p.wait("apr asleep", `!!document.querySelector('#machines [data-box="apr"].off') && document.querySelector("#players-now").textContent === "9 awake, 6 asleep, 1 machine free"`, 8*time.Second)
	var others []map[string]any
	for _, b := range theFifteen {
		if b.name != "apr" {
			others = append(others, map[string]any{"name": b.name, "kind": b.kind, "line": b.line, "about": b.about})
		}
	}
	f.change("boxes", others)
	p.readNow()
	p.wait("apr off the machines and on the board", `!document.querySelector('#machines [data-box="apr"]') && document.querySelector("#players-now").textContent === "9 awake, 5 asleep, 1 machine free" &&
		document.querySelector("#machines .cab-free .cab-name").textContent === "Machine 15" && [...document.querySelectorAll("#hall-rows .lb-name")].some((a) => a.textContent === "APR")`, 8*time.Second)
	p.finish(&site{port: f.port})
}

// TestLeaderboardMachinesFail: without the list of computers, or their cards, the arcade has the free machine alone and
// says why, and the boards stand as they are.
func TestLeaderboardMachinesFail(t *testing.T) {
	skipWithoutBrowser(t)
	for _, path := range []string{"/api/heroes", "/api/boxes"} {
		f := startArcadeAPI(t)
		f.setDown(path)
		p := newTab(t, viewport{name: "leaderboard-fail" + strings.ReplaceAll(path, "/", "-"), width: 1440, height: 900, scale: 1})
		p.expect(path, 500)
		openShowcase(p, f.origin()+"/leaderboard")
		p.wait("the message", `document.querySelector("#players-now").textContent === "The computers did not load. Trying again." && !document.querySelector(".waits")`, 10*time.Second)
		if got := eval[string](p, "the machines", `[document.querySelectorAll("#machines > li").length, document.querySelector("#machines .cab-free a").checkVisibility(), document.querySelectorAll("#hall-rows tr").length].join()`); got != "1,true,15" {
			t.Errorf("without %s: machines, the free one, rows: %s", path, got)
		}
		p.finish(&site{port: f.port})
	}
}

// TestLeaderboardCrowd: forty founding players with the longest names, one that runs from right to left, and figures of
// many digits fit every screen.
func TestLeaderboardCrowd(t *testing.T) {
	skipWithoutBrowser(t)
	f := startArcadeAPI(t)
	for i := len(f.rows); i < 40; i++ {
		r := computer(founderRow(i+1, fmt.Sprintf("player-%d-of-the-long-names-here", i+1), "Mount Pleasant Studio With A Long Name"), "online", "Linux", "4x RTX 3090")
		r["class"] = "Infrastructure Architect"
		f.rows = append(f.rows, r)
	}
	f.cardOf["apr"]["display_name"] = "The Quietest Computer In The Basement Of The Old Library On Main" // 64 letters
	f.cardOf["warden"]["display_name"] = strings.Repeat("Donaudampfschiff", 4)
	f.rows[1]["display_name"] = "حاسوب (حي) 7"
	f.rows[2]["display_name"] = "Donaudampfschifffahrtsgesellschaftskapitaen"
	f.top[0]["calls"], f.top[0]["tokens"], f.top[0]["hours_online"] = 1234567, 98765432109, 12345.6
	f.deal()
	for _, vp := range []viewport{
		{name: "leaderboard-crowd-320", width: 320, height: 568, scale: 1, mobile: true},
		{name: "leaderboard-crowd-390", width: 390, height: 844, scale: 1, mobile: true},
		{name: "leaderboard-crowd-768", width: 768, height: 1024, scale: 1},
		{name: "leaderboard-crowd-1024", width: 1024, height: 768, scale: 1},
		{name: "leaderboard-crowd-1440", width: 1440, height: 900, scale: 1},
		{name: "leaderboard-crowd-1920", width: 1920, height: 1080, scale: 1},
	} {
		p := newTab(t, vp)
		openShowcase(p, f.origin()+"/leaderboard")
		p.wait("the crowd", `document.querySelectorAll("#hall-rows tr").length === 40 && document.querySelectorAll("#machines > li").length === 16`, 10*time.Second)
		for _, fault := range eval[[]string](p, "faults", pageFaults) {
			t.Errorf("%s: %s", vp.name, fault)
		}
		if got := eval[int64](p, "layout width", `innerWidth`); got != vp.width {
			t.Errorf("%s: the page lays out %d px wide", vp.name, got)
		}
		if got := eval[[]string](p, "what runs over", `[...document.querySelectorAll(".lb-screen")].filter((s) => s.scrollWidth > s.clientWidth + 1).map((s) => s.closest(".window").id + " " + s.scrollWidth + " in " + s.clientWidth)`); len(got) > 0 {
			t.Errorf("%s: %q", vp.name, got)
		}
		if got := eval[[]string](p, "names over their machines", `[...document.querySelectorAll("#machines .cab-name")].filter((h) => {
			const text = (h.querySelector("bdi") || h).getBoundingClientRect(), box = h.getBoundingClientRect();
			return text.top < box.top || text.bottom > box.bottom || h.scrollHeight > h.clientHeight + 1;
		}).map((h) => h.textContent)`); len(got) > 0 {
			t.Errorf("%s: names run out of the head of their machine: %q", vp.name, got)
		}
		p.snap("crowd", "")
		p.finish(&site{port: f.port})
	}
}

// TestLeaderboardOffer: whoever opens the page can join from its first screen, before the scores came, while a founding
// place is free and after the deadline. On a small phone too, the button stands above the taskbar.
func TestLeaderboardOffer(t *testing.T) {
	skipWithoutBrowser(t)
	f := startArcadeAPI(t)
	const offer = `(() => {
		const a = document.querySelector("#next-player a"), r = a.getBoundingClientRect(), foot = document.querySelector("nav.task").getBoundingClientRect().top;
		const over = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
		return [document.querySelector("#next-player p").textContent, a.textContent, a.getAttribute("href"),
			scrollY === 0 && r.top > 0 && r.bottom <= foot && a.contains(over) ? "in sight" : "it ends at " + Math.round(r.bottom) + " and the taskbar begins at " + Math.round(foot)].join(" / ");
	})()`
	const later = "There is room for your computer. / Share yours / /#share-your-computer / in sight"
	for _, vp := range []viewport{
		{name: "leaderboard-offer-375", width: 375, height: 667, scale: 1, mobile: true},
		{name: "leaderboard-offer-390", width: 390, height: 844, scale: 1, mobile: true},
		{name: "leaderboard-offer-768", width: 768, height: 1024, scale: 1},
		{name: "leaderboard-offer-1024", width: 1024, height: 768, scale: 1},
		{name: "leaderboard-offer-1440", width: 1440, height: 900, scale: 1},
		{name: "leaderboard-offer-1920", width: 1920, height: 1080, scale: 1},
	} {
		t.Run(vp.name, func(t *testing.T) {
			f.deal()
			f.setDown("/api/leaderboard")
			p := newTab(t, vp)
			p.expect("/api/leaderboard", 500)
			openShowcase(p, f.origin()+"/leaderboard")
			p.wait("the offer before the scores", offer+` === `+jsString(later), 5*time.Second)
			f.setDown()
			p.wait("the offer of a place", offer+` === "Place 16 is free. Is it yours? / Take place 16 / /#share-your-computer / in sight"`, 15*time.Second)
			p.snap("open", "")
			v := founders(f.rows...)
			v["recruitment_open"], v["slots"] = false, len(f.rows)
			f.board(v)
			p.wait("the offer after the deadline", offer+` === `+jsString(later), 15*time.Second)
			for _, fault := range eval[[]string](p, "faults", pageFaults) {
				t.Error(fault)
			}
			p.snap("later", "")
			p.finish(&site{port: f.port})
		})
	}
}

// TestLeaderboardWithoutScripts: the page says what it needs, the ways to join work, and it waits for nothing.
func TestLeaderboardWithoutScripts(t *testing.T) {
	skipWithoutBrowser(t)
	s := startSite(t)
	p := newTab(t, viewport{name: "leaderboard-no-scripts", width: 1440, height: 900, scale: 1})
	scriptsOff(p)
	p.do("open", chromedp.Navigate(s.origin+"/leaderboard"))
	settles(p, "the page", `!!document.querySelector("#join-window")`)
	settles(p, "what it says", `[...document.querySelectorAll("main noscript")].some((n) => n.checkVisibility() && n.textContent.includes("This page needs JavaScript"))`)
	if got := eval[[]string](p, "waits", `[...document.querySelectorAll("main p")].filter((e) => e.checkVisibility() && e.textContent.startsWith("Waiting")).map((e) => e.id)`); len(got) > 0 {
		t.Errorf("without scripts %q wait for nothing", got)
	}
	if got := p.text("#next-player"); !strings.Contains(got, "There is room for your computer.") || !strings.Contains(got, "Share yours") {
		t.Errorf("without scripts the first window offers %q", got)
	}
	p.snap("page", "#main")
}

// TestLeaderboardLook saves the whole page with fifteen computers, still and in motion, to look at.
func TestLeaderboardLook(t *testing.T) {
	skipWithoutBrowser(t)
	dir := lookDir(t, "CT_LEADERBOARD_LOOK")
	if dir == nil {
		t.Skip("set CT_LEADERBOARD_LOOK to a folder for the pictures")
	}
	f := startArcadeAPI(t)
	for _, width := range []int64{320, 390, 768, 1024, 1280, 1440, 1920} {
		for _, motion := range []string{"reduce", "no-preference"} {
			vp := viewport{name: fmt.Sprintf("leaderboard-%d-%s", width, motion), width: width, height: 900, scale: 1, mobile: width < 700}
			p := newTab(t, vp)
			p.do("motion", chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error { return setMotion(ctx, tg, motion) }))
			openShowcase(p, f.origin()+"/leaderboard")
			p.wait("the machines", `document.querySelectorAll("#machines > li").length === 16`, 10*time.Second)
			eval[bool](p, "load all pictures", `(document.querySelectorAll("img[loading=lazy]").forEach((i) => { i.loading = "eager"; }), true)`)
			p.wait("all pictures", `[...document.images].every((i) => i.complete)`, 20*time.Second)
			pause(t.Context(), 1500*time.Millisecond)
			for name, b := range map[string][]byte{"first": run(p, "the first screen", chromedp.CaptureScreenshot()), "full": run(p, "the page", chromedp.FullScreenshot(100))} {
				if err := dir.WriteFile(vp.name+"-"+name+".png", b, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			p.finish(&site{port: f.port})
		}
	}
}
