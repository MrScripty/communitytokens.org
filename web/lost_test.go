package web

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestLostPage: the page for a wrong address has a line that says where one is, and four ways on, or five
// once the site has the page of the Sysop. Each way leads to a page that is there, in the words of its preview.
func TestLostPage(t *testing.T) {
	page := parsePage(t, "lost.html", string(LostPage(firstSite, nil)))
	if got := page.find(byTag("h1"))[0].textContent(); got != "Wrong alley" {
		t.Errorf("the sign says %q", got)
	}
	var ways []string
	for _, a := range page.find(byClass("way")) {
		ways = append(ways, a.attr["href"])
		path, _, _ := strings.Cut(a.attr["href"], "#")
		p, ok := PreviewOf(path)
		if !ok {
			t.Errorf("a way leads to %s, which is no page", path)
		}
		if words := squash(a.textContent()); !strings.Contains(a.attr["href"], "#") && !strings.Contains(words, p.Title) {
			t.Errorf("the way to %s says %q, want the words of its preview", path, words)
		}
	}
	want := []string{"/", "/showcase", "/messenger"}
	if _, ok := PreviewOf("/sysop"); ok {
		want = append(want, "/sysop")
	}
	if !slices.Equal(ways, want) {
		t.Errorf("the ways are %q, want %q", ways, want)
	}
	if n := len(page.find(func(n *node) bool { return n.tag == "a" && n.is("free") && n.attr["href"] == "/#share-your-computer" })); n != 1 {
		t.Errorf("the notice at the shop leads %d times to the form for a computer", n)
	}
	if len(page.find(byID("near"))) != 0 {
		t.Error("the page has a hint and nobody gave one")
	}
	text := page.textContent()
	for _, fault := range readerFaults(text) {
		t.Errorf("the page has %s", fault)
	}
}

// TestLostNear: with a hint the page names the page, the game or the computer that may have been meant, as
// text, and leads there first of all.
func TestLostNear(t *testing.T) {
	for _, c := range []struct {
		near Near
		says string
	}{
		{Near{Kind: NearPage, Name: "Leaderboard", Address: "/leaderboard"}, "Leaderboard"},
		{Near{Kind: NearGame, Name: `月 <b>"Moss"</b>`, Address: "/showcase/moss"}, `月 <b>"Moss"</b>`},
		{Near{Kind: NearComputer, Name: "moss-rig", Address: "/hero/moss-rig"}, "moss-rig"},
	} {
		page := parsePage(t, "lost.html", string(LostPage(firstSite, &c.near)))
		hint := page.find(byID("near"))
		if len(hint) != 1 {
			t.Fatalf("%s: %d hints", c.near.Name, len(hint))
		}
		a := hint[0].find(byTag("a"))
		if len(a) == 1 && !a[0].is("btn") {
			t.Errorf("%s: the hint is no button of the frame", c.near.Name)
		}
		if len(a) != 1 || a[0].attr["href"] != c.near.Address || !strings.Contains(a[0].textContent(), c.says) {
			t.Errorf("%s: the hint is %q", c.near.Name, hint[0].textContent())
		}
		if first := page.find(byTag("main"))[0].find(byTag("a"))[0]; first.attr["href"] != c.near.Address {
			t.Errorf("%s: the page leads to %s first", c.near.Name, first.attr["href"])
		}
		for _, fault := range readerFaults(strings.ReplaceAll(hint[0].textContent(), c.near.Name, "")) {
			t.Errorf("the hint has %s", fault)
		}
	}
}

// TestNowhere: an address that Handler lacks goes to whoever the gateway named, and stays the plain 404
// without one.
func TestNowhere(t *testing.T) {
	h := Handler()
	for _, path := range []string{"/nowhere", "/404", "/lost.html", "/hero/a"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", path, nil))
		if rec.Code != 404 || rec.Body.String() != "404 page not found\n" {
			t.Errorf("%s: %d %.60q", path, rec.Code, rec.Body)
		}
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, Nowhere(httptest.NewRequestWithContext(t.Context(), "GET", path, nil), func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
		if rec.Code != http.StatusTeapot {
			t.Errorf("%s with somebody to ask: %d", path, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, Nowhere(httptest.NewRequestWithContext(t.Context(), "GET", "/badges", nil), func(http.ResponseWriter, *http.Request) { t.Error("a page that is there went to nobody") }))
	if rec.Code != http.StatusOK {
		t.Errorf("/badges: %d", rec.Code)
	}
}

// TestPlaces: the places of the Start menu are what a wrong address is held against, with every page that
// has a preview.
func TestPlaces(t *testing.T) {
	list := Places()
	for _, want := range []string{"/", "/#share-your-computer", "/dashboard", "/donate", "/security", "/messenger"} {
		if !slices.ContainsFunc(list, func(n Near) bool { return n.Address == want && n.Name != "" && n.Kind == NearPage }) {
			t.Errorf("the places lack %s", want)
		}
	}
	for _, p := range Previews() {
		if p.Path != "" && !slices.ContainsFunc(list, func(n Near) bool { return n.Address == p.Path }) {
			t.Errorf("the places lack %s", p.Path)
		}
	}
}

// TestLostWithTheSysop: once the site has the human team's page, the window leads there in the words of the
// menus, and a hint names it as people know it.
func TestLostWithTheSysop(t *testing.T) {
	if _, ok := PreviewOf("/sysop"); !ok {
		before := previews
		t.Cleanup(func() { previews = before })
		previews = append([]Preview{{Path: "/sysop", Title: "Message the Sysop", Line: "Ask our human team for help.", Picture: before[0].Picture}}, before...)
	}
	ways := parsePage(t, "lost.html", string(LostPage(firstSite, nil))).find(byClass("way"))
	last := ways[len(ways)-1]
	if got := squash(last.textContent()); last.attr["href"] != "/sysop" || got != "Message the Sysop Contact our human team" {
		t.Errorf("the last way leads to %s and says %q", last.attr["href"], got)
	}
	i := slices.IndexFunc(Places(), func(n Near) bool { return n.Address == "/sysop" })
	if i < 0 || Places()[i].Name != "Message the Sysop" {
		t.Errorf("the places name the Sysop's page otherwise: %v", Places())
	}
}
