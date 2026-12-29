package gateway

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"html"
	"image"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
	"github.com/past5/communitytokens.org/web"
)

// newShelfEnv is a gateway that serves the site and takes entries, whose covers it makes itself, on a
// press of its own: tests that run side by side would wait for one another at the shared one.
func newShelfEnv(t *testing.T, tune ...func(*Gateway)) entryEnv {
	t.Helper()
	return entryEnv{newGatewayEnv(t, newFakeClock(), append([]func(*Gateway){func(g *Gateway) {
		press := newCoverPress()
		g.Site, g.ShowcaseEntries, g.cover, g.drawn.press = web.Handler(), true, pressedOnce(press.normal), press
	}}, tune...)...)}
}

// pressed holds each cover that a test of the shelf sent, by its bytes and by whether it stays whole.
var pressed sync.Map

// pressedOnce scales a picture the first time a test sends it. The tests of the shelf send the same few, and
// under the race detector on two processors the scaling took a large part of the package's time limit. The
// tests of the scaling itself, in entry_cover_test.go and entry_cover_whole_test.go, call it each time.
func pressedOnce(normal func(raw []byte, whole bool) ([]byte, string, error)) func([]byte, bool) ([]byte, string, error) {
	type cover struct {
		out   []byte
		ctype string
	}
	return func(raw []byte, whole bool) ([]byte, string, error) {
		key := fmt.Sprintf("%x %t", sha256.Sum256(raw), whole)
		held, _ := pressed.Load(key)
		if c, ok := held.(cover); ok {
			return slices.Clone(c.out), c.ctype, nil
		}
		out, ctype, err := normal(raw, whole)
		if err == nil {
			pressed.Store(key, cover{slices.Clone(out), ctype})
		}
		return out, ctype, err
	}
}

// shelfOf are the names of the makers' boxes on a page of the showcase, in their order.
func shelfOf(t *testing.T, page []byte) []string {
	t.Helper()
	var names []string
	for _, m := range regexp.MustCompile(`data-entry="([^"]+)"`).FindAllSubmatch(page, -1) {
		if name := string(m[1]); !slices.ContainsFunc(web.Entries(), func(own web.Entry) bool { return own.Name == name }) {
			names = append(names, name)
		}
	}
	return names
}

func (e entryEnv) shelf(path string) []string {
	e.t.Helper()
	return shelfOf(e.t, e.do("GET", path, nil).want(e.t, http.StatusOK).body)
}

// TestShowcaseMakersOnTheShelf: an approved entry stands on the shelf and has its page at the next
// request, and both are gone at the next one after it was taken down, by its maker or by the steward.
// What waits, what has to change and what was declined is nowhere. Entries on community computers come
// first, then the newest.
func TestShowcaseMakersOnTheShelf(t *testing.T) {
	t.Parallel()
	e := newShelfEnv(t)
	e.gw.cover = func(raw []byte, _ bool) ([]byte, string, error) { return raw, "image/png", nil }
	sent := map[string]entryJSON{}
	for i, title := range []string{"Old Box", "Lit Box", "New Box", "Sent Back", "Turned Down", "Still Waiting"} {
		key := e.maker(fmt.Sprint("maker", i))
		var out entryJSON
		e.as(key, fmt.Sprint("203.0.113.", i+1), "POST", entriesPath, entryBody(t, map[string]any{"title": title, "paid": title == "New Box"})).want(t, http.StatusCreated).decode(t, &out)
		sent[out.Name] = out
	}
	if got := e.shelf("/showcase"); len(got) != 0 {
		t.Errorf("before any decision the shelf holds %q", got)
	}
	for _, d := range []struct{ name, state string }{{"old-box", "live"}, {"lit-box", "live"}, {"new-box", "live"}, {"sent-back", "ask"}, {"turned-down", "declined"}} {
		e.clock.Advance(time.Minute)
		e.decide(sent[d.name].Revision, d.state, "a reason", d.name == "lit-box")
	}
	if got, want := e.shelf("/showcase"), []string{"lit-box", "new-box", "old-box"}; !slices.Equal(got, want) {
		t.Fatalf("the shelf holds %q, want %q", got, want)
	}
	page := string(e.do("GET", "/showcase", nil).want(t, http.StatusOK).body)
	for _, want := range []string{"/api/showcase/entries/new-box/cover?v=" + sent["new-box"].Revision, "moss.example.org", "Costs money"} {
		if !strings.Contains(html.UnescapeString(page), want) {
			t.Errorf("the shelf lacks %q", want)
		}
	}
	for name, d := range sent {
		want := http.StatusOK
		if !slices.Contains([]string{"lit-box", "new-box", "old-box"}, name) {
			want = http.StatusNotFound
			if strings.Contains(page, d.Title) {
				t.Errorf("the shelf tells of %q", d.Title)
			}
		}
		e.do("GET", "/showcase/"+name, nil).want(t, want)
	}

	e.as("ctk_maker0", entryTestAddr, "DELETE", entriesPath+"/old-box", nil).want(t, http.StatusNoContent)
	if err := e.st.RemoveShowcaseEntry(t.Context(), "lit-box", "", e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if got := e.shelf("/showcase"); !slices.Equal(got, []string{"new-box"}) {
		t.Errorf("after two removals the shelf holds %q", got)
	}
	for _, gone := range []string{"old-box", "lit-box"} {
		if body := e.do("GET", "/showcase/"+gone, nil).want(t, http.StatusNotFound).body; strings.Contains(string(body), "Box") {
			t.Errorf("%s: the answer still tells of it: %s", gone, body)
		}
	}
}

// TestShowcaseMakerPage: the page of a maker's entry has a head of its own: the title, the line, the
// address and a wide picture of the maker's box, all under this gateway's address and as the
// maker typed them. A new version shows once it is approved.
func TestShowcaseMakerPage(t *testing.T) {
	t.Parallel()
	e := newShelfEnv(t)
	key := e.maker("ada")
	const odd = `Moss </title><script>alert(1)</script> & "Stone"`
	sent := e.send(key, map[string]any{"title": odd, "name": "moss-garden"})
	e.decide(sent.Revision, "live", "", true)
	got := e.do("GET", "/showcase/moss-garden", nil).want(t, http.StatusOK)
	page := string(got.body)
	if ct := got.hdr.Get("Content-Type"); ct != "text/html; charset=utf-8" || got.hdr.Get("Cache-Control") != "no-cache" || got.hdr.Get("ETag") == "" {
		t.Errorf("headers %v", got.hdr)
	}
	if csp := got.hdr.Get("Content-Security-Policy"); csp != wantCSP("https://*.communitytokens.org")+wantLiveAppFrame {
		t.Errorf("policy %q", csp)
	}
	if strings.Contains(page, "<script>alert") || !strings.Contains(page, "<title>"+html.EscapeString(odd)+" · Community Tokens Showcase</title>") {
		t.Error("the title is not shown as it was typed")
	}
	for name, want := range map[string]string{
		"description": sent.Line, "og:title": odd, "og:description": sent.Line, "og:url": "https://communitytokens.org/showcase/moss-garden",
		"og:image:width": "1200", "og:image:height": "630", "twitter:card": "summary_large_image",
	} {
		if meta := metaOf(t, page, name); meta != want {
			t.Errorf("%s is %q, want %q", name, meta, want)
		}
	}
	path := strings.TrimPrefix(metaOf(t, page, "og:image"), "https://communitytokens.org")
	pic := e.do("GET", path, nil).want(t, http.StatusOK)
	if size, _, err := image.DecodeConfig(bytes.NewReader(pic.body)); err != nil || size.Width != 1200 || size.Height != 630 {
		t.Errorf("the shared picture is %v, %v", size, err)
	}
	for _, want := range []string{"<p>One evening.</p>", "<p>Two mornings.</p>", " by <bdi>Ada</bdi>", `href="https://moss.example.org/play" target="_blank" rel="noopener noreferrer nofollow"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	for _, private := range []string{"key_ada", "ctk_ada", entryTestAddr} {
		if strings.Contains(page, private) {
			t.Errorf("the page holds %q", private)
		}
	}

	next := e.change(key, "moss-garden", map[string]any{"title": "Moss Garden Two", "made": ""})
	if page := string(e.do("GET", "/showcase/moss-garden", nil).want(t, http.StatusOK).body); strings.Contains(page, "Garden Two") {
		t.Error("a version that waits is on the page")
	}
	e.decide(next.Revision, "live", "", false)
	page = string(e.do("GET", "/showcase/moss-garden", nil).want(t, http.StatusOK).body)
	if metaOf(t, page, "og:title") != "Moss Garden Two" || strings.Contains(page, "How it was made") {
		t.Error("the approved version is not on the page as it was sent")
	}
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/showcase/moss-garden", nil)
	r.Host = "communitytokens.org"
	r.Header.Set("If-None-Match", got.hdr.Get("ETag"))
	if again := e.serve(r); again.status != http.StatusOK {
		t.Errorf("a browser that kept the old version gets %d", again.status)
	}
}

// TestShowcasePagesOfMakers: the 49th maker's box stands on the second page, which a plain link names.
func TestShowcasePagesOfMakers(t *testing.T) {
	t.Parallel()
	e := newShelfEnv(t)
	e.gw.cover = func(raw []byte, _ bool) ([]byte, string, error) { return raw, "image/png", nil }
	for i := range 50 {
		var out entryJSON
		key := e.maker(fmt.Sprint("m", i))
		e.as(key, fmt.Sprint("203.0.113.", i+1), "POST", entriesPath, entryBody(t, map[string]any{"title": fmt.Sprint("Game number ", i)})).want(t, http.StatusCreated).decode(t, &out)
		e.clock.Advance(time.Minute)
		e.decide(out.Revision, "live", "", false)
	}
	first := e.do("GET", "/showcase", nil).want(t, http.StatusOK).body
	if got := shelfOf(t, first); len(got) != 48 || got[0] != "game-number-49" || !strings.Contains(string(first), `href="/showcase?page=2#collection"`) {
		t.Errorf("the first page holds %d boxes, %q first", len(got), got)
	}
	if got := e.shelf("/showcase?page=2"); !slices.Equal(got, []string{"game-number-1", "game-number-0"}) {
		t.Errorf("the second page holds %q", got)
	}
	if got := e.shelf("/showcase?page=99999999999999999999"); len(got) != 2 {
		t.Errorf("a page past the end holds %d boxes, want the 2 of the last one", len(got))
	}
	for _, odd := range []string{"/showcase?page=x", "/showcase?page=-1", "/showcase?page="} {
		if got := e.shelf(odd); len(got) != 48 {
			t.Errorf("%s holds %d boxes, want the first 48", odd, len(got))
		}
	}
}

// TestShowcaseWithoutMakers: a gateway that takes no entries shows none, though its database has one, and
// its page tells of the hub's showcase. The hub itself has no other to tell of.
func TestShowcaseWithoutMakers(t *testing.T) {
	t.Parallel()
	e := newShelfEnv(t)
	sent := e.send(e.maker("ada"), nil)
	e.decide(sent.Revision, "live", "", false)
	e.do("GET", "/showcase/moss-garden", nil).want(t, http.StatusOK)
	e.gw.ShowcaseEntries = false
	if got := e.shelf("/showcase"); len(got) != 0 {
		t.Errorf("the shelf holds %q", got)
	}
	e.do("GET", "/showcase/moss-garden", nil).want(t, http.StatusNotFound)
	if add := e.gw.showcaseAdd(); add != (web.Add{}) {
		t.Errorf("the hub without the flag gives the form %+v", add)
	}
	e.gw.proxy.Domain = "frankfurt.example"
	if add := e.gw.showcaseAdd(); add != (web.Add{Hub: "https://communitytokens.org/showcase"}) {
		t.Errorf("another gateway gives the form %+v", add)
	}
	e.gw.ShowcaseEntries = true
	if add := e.gw.showcaseAdd(); add != (web.Add{Takes: true}) {
		t.Errorf("a gateway that takes entries gives the form %+v", add)
	}
}

// TestShowcaseStoreDown: when the entries cannot be read, our own boxes stay on the shelf and our pages
// answer, a maker's page says that the fault is ours, and the log has it.
func TestShowcaseStoreDown(t *testing.T) {
	t.Parallel()
	var logged lockedLog
	e := newShelfEnv(t, func(g *Gateway) {
		g.hub.logf = func(format string, args ...any) { _, _ = fmt.Fprintf(&logged, format+"\n", args...) }
	})
	if err := e.st.Close(); err != nil {
		t.Fatal(err)
	}
	page := string(e.do("GET", "/showcase", nil).want(t, http.StatusOK).body)
	for _, own := range web.Entries() {
		if !strings.Contains(page, `data-entry="`+own.Name+`"`) {
			t.Errorf("the shelf lacks %s", own.Name)
		}
	}
	e.do("GET", "/showcase/box-fighters", nil).want(t, http.StatusOK)
	if body := string(e.do("GET", "/showcase/moss-garden", nil).want(t, http.StatusInternalServerError).body); strings.Contains(body, "sql") {
		t.Errorf("the answer shows the fault itself: %s", body)
	}
	if got := string(logged.bytes()); strings.Count(got, "showcase") != 2 {
		t.Errorf("the log says %q, want a line for the shelf and one for the page", got)
	}
}

// TestShowcaseMethods: the shelf answers GET and HEAD alone, with its size and its ETag, as the other
// pages do.
func TestShowcaseMethods(t *testing.T) {
	t.Parallel()
	e := newShelfEnv(t)
	got := e.do("GET", "/showcase", nil).want(t, http.StatusOK)
	head := e.do("HEAD", "/showcase", nil).want(t, http.StatusOK)
	if etag := got.hdr.Get("ETag"); etag == "" || etag != head.hdr.Get("ETag") || len(head.body) != 0 || head.hdr.Get("Content-Length") != fmt.Sprint(len(got.body)) {
		t.Errorf("GET %v, HEAD %v with %d bytes", got.hdr, head.hdr, len(head.body))
	}
	e.do("POST", "/showcase", nil).want(t, http.StatusMethodNotAllowed)
	newGatewayEnv(t, nil).do("GET", "/showcase", nil).want(t, http.StatusNotFound)
}

// TestShowcasePagesPacked: a browser that takes gzip gets the pages that the gateway writes packed, under
// the same weak ETag, and any other client gets them as they are.
func TestShowcasePagesPacked(t *testing.T) {
	t.Parallel()
	e := newShelfEnv(t)
	for _, path := range []string{"/showcase", "/showcase/box-fighters"} {
		get := func(hdr ...string) apiResp {
			t.Helper()
			r := httptest.NewRequestWithContext(t.Context(), "GET", path, nil)
			r.Host = "communitytokens.org"
			for i := 0; i < len(hdr); i += 2 {
				r.Header.Set(hdr[i], hdr[i+1])
			}
			return e.serve(r)
		}
		plain := get().want(t, http.StatusOK)
		packed := get("Accept-Encoding", "br, gzip;q=0.8").want(t, http.StatusOK)
		if plain.hdr.Get("Content-Encoding") != "" || packed.hdr.Get("Content-Encoding") != "gzip" || plain.hdr.Get("Vary") != "Accept-Encoding" || packed.hdr.Get("Vary") != "Accept-Encoding" {
			t.Errorf("%s: headers %v and %v", path, plain.hdr, packed.hdr)
		}
		z, err := gzip.NewReader(bytes.NewReader(packed.body))
		if err != nil {
			t.Fatal(err)
		}
		if body, err := io.ReadAll(z); err != nil || !bytes.Equal(body, plain.body) {
			t.Errorf("%s: the packed page is another one: %v", path, err)
		}
		if len(packed.body)*3 > len(plain.body) || packed.hdr.Get("ETag") != plain.hdr.Get("ETag") || !strings.HasPrefix(plain.hdr.Get("ETag"), `W/"`) {
			t.Errorf("%s: %d bytes packed to %d, ETag %s", path, len(plain.body), len(packed.body), packed.hdr.Get("ETag"))
		}
		get("Accept-Encoding", "gzip", "If-None-Match", packed.hdr.Get("ETag")).want(t, http.StatusNotModified)
		for _, no := range []string{"gzip;q=0", "br", "xgzip", "identity"} {
			if got := get("Accept-Encoding", no).want(t, http.StatusOK); got.hdr.Get("Content-Encoding") != "" || !bytes.Equal(got.body, plain.body) {
				t.Errorf("%s: with Accept-Encoding %q the page comes packed", path, no)
			}
		}
	}
}

// TestShowcaseSmallCover: a phone may ask for a cover at half the size, which the gateway makes once for
// each version. It is there exactly as long as the cover itself.
func TestShowcaseSmallCover(t *testing.T) {
	t.Parallel()
	e := newShelfEnv(t)
	key := e.maker("ada")
	busy := coverQuarters(720, 960) // a photograph's worth of grain
	for i := range busy.Pix {
		if i%4 != 3 {
			busy.Pix[i] ^= uint8(i * 2654435761 >> 16 & 0x7f)
		}
	}
	first := e.send(key, map[string]any{"cover": base64.StdEncoding.EncodeToString(coverPNG(t, busy))})
	path := entriesPath + "/moss-garden/cover?v=" + first.Revision
	e.do("GET", path+"&w=360", nil).want(t, http.StatusNotFound) // it waits
	e.decide(first.Revision, "live", "", false)
	page := string(e.do("GET", "/showcase", nil).want(t, http.StatusOK).body)
	if want := html.EscapeString(path + "&w=360 360w, " + path + " 720w"); !strings.Contains(html.EscapeString(html.UnescapeString(page)), want) {
		t.Errorf("the shelf lacks the two sizes %s", want)
	}
	large, small := e.do("GET", path, nil).want(t, http.StatusOK), e.do("GET", path+"&w=360", nil).want(t, http.StatusOK)
	if size, _, err := image.DecodeConfig(bytes.NewReader(small.body)); err != nil || size.Width != 360 || size.Height != 480 {
		t.Errorf("the small cover is %v, %v", size, err)
	}
	if len(small.body) > maxSmallCover || len(small.body) >= len(large.body) {
		t.Errorf("the small cover has %d bytes, the large one %d", len(small.body), len(large.body))
	}
	for name, want := range map[string]string{"Content-Type": "image/jpeg", "Cache-Control": "public, max-age=31536000, immutable", "X-Content-Type-Options": "nosniff"} {
		if got := small.hdr.Get(name); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	if again := e.do("GET", path+"&w=360", nil).want(t, http.StatusOK); !bytes.Equal(again.body, small.body) || e.gw.smallCovers.made != 1 {
		t.Errorf("the small cover was made %d times, want once", e.gw.smallCovers.made)
	}
	for _, w := range []string{"0", "720", "361", "x"} {
		e.do("GET", path+"&w="+w, nil).want(t, http.StatusNotFound)
	}

	// A small cover goes with its version: replaced, removed by an admin command in another process, or
	// taken down by its maker.
	kept := func(when string, want ...string) {
		t.Helper()
		e.gw.smallCovers.mu.Lock()
		defer e.gw.smallCovers.mu.Unlock()
		if got := slices.Sorted(maps.Keys(e.gw.smallCovers.of)); !slices.Equal(got, want) {
			t.Errorf("%s the gateway holds the small covers of %q, want %q", when, got, want)
		}
	}
	ask := func(name, revision string) {
		t.Helper()
		e.do("GET", entriesPath+"/"+name+"/cover?w=360&v="+revision, nil).want(t, http.StatusOK)
	}
	kept("while it is live", first.Revision)
	second := e.change(key, "moss-garden", nil)
	e.decide(second.Revision, "live", "", false)
	e.do("GET", "/showcase", nil).want(t, http.StatusOK)
	kept("after a new version")
	ask("moss-garden", second.Revision)
	fern := e.send(key, map[string]any{"title": "Fern"})
	e.decide(fern.Revision, "live", "", false)
	ask("fern", fern.Revision)
	kept("with two entries", slices.Sorted(slices.Values([]string{second.Revision, fern.Revision}))...)
	admin, err := store.Open(t.Context(), e.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close() }()
	if err := admin.RemoveShowcaseEntry(t.Context(), "fern", "", e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if got := e.shelf("/showcase"); !slices.Equal(got, []string{"moss-garden"}) {
		t.Errorf("after an admin command took one down the shelf holds %q", got)
	}
	kept("after it", second.Revision)
	e.as(key, entryTestAddr, "DELETE", entriesPath+"/moss-garden", nil).want(t, http.StatusNoContent)
	kept("after its maker took it down")
	e.do("GET", path+"&w=360", nil).want(t, http.StatusNotFound)
}
