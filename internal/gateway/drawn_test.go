package gateway

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
	"github.com/past5/communitytokens.org/web"
)

const testSite = "https://communitytokens.org"

// drawnEnv is a gateway that serves the site, with a press of its own.
func drawnEnv(t *testing.T) *gwEnv {
	t.Helper()
	return newGatewayEnv(t, newFakeClock(), func(g *Gateway) {
		g.Site, g.drawn.press = web.Handler(), newCoverPress()
	})
}

// shared is the address, on this gateway, of the picture that a page names.
func (e *gwEnv) shared(path string) string {
	e.t.Helper()
	image := metaOf(e.t, string(e.do("GET", path, nil).want(e.t, http.StatusOK).body), "og:image")
	at, ok := strings.CutPrefix(image, testSite)
	if !ok {
		e.t.Fatalf("%s: the picture is at %q", path, image)
	}
	return at
}

// wantDrawn holds an answer to what a site that shows links takes.
func wantDrawn(t *testing.T, r apiResp) {
	t.Helper()
	r.want(t, http.StatusOK)
	size, err := png.DecodeConfig(bytes.NewReader(r.body))
	if err != nil || size.Width != 1200 || size.Height != 630 || len(r.body) >= 300_000 || r.hdr.Get("Content-Type") != "image/png" {
		t.Errorf("the picture is %d by %d, %d bytes of %q: %v", size.Width, size.Height, len(r.body), r.hdr.Get("Content-Type"), err)
	}
}

// TestHeroPreview: a shared Hero Profile shows the box's own name, place and picture. The address of the
// picture changes with the name, the place and the badges, and stays when anything else happens.
func TestHeroPreview(t *testing.T) {
	t.Parallel()
	e := drawnEnv(t)
	loc := "Vancouver"
	e.enrollLoc("sevslaptop", testCard("sevs-mbp"), &loc, "")
	page := string(e.do("GET", "/hero/sevslaptop", nil).want(t, http.StatusOK).body)
	name := metaOf(t, page, "og:title")
	for tag, want := range map[string]string{
		"og:url": testSite + "/hero/sevslaptop", "twitter:card": "summary_large_image", "og:image:width": "1200", "og:image:height": "630",
		"description": metaOf(t, page, "og:description"),
	} {
		if got := metaOf(t, page, tag); got != want {
			t.Errorf("%s is %q, want %q", tag, got, want)
		}
	}
	if !strings.HasSuffix(name, " · Hero Profile") || !strings.HasSuffix(metaOf(t, page, "og:description"), " Somebody shares this computer in Vancouver.") || !strings.Contains(page, "HeroProfile.exe") {
		t.Errorf("the page says %q, %q", name, metaOf(t, page, "og:description"))
	}

	first := e.shared("/hero/sevslaptop")
	pic := e.do("GET", first, nil)
	wantDrawn(t, pic)
	if cc := pic.hdr.Get("Cache-Control"); cc != "public, max-age=86400" {
		t.Errorf("Cache-Control %q", cc)
	}
	if plain := e.do("GET", "/hero/sevslaptop/preview.png", nil); plain.hdr.Get("Cache-Control") != "no-cache" || !bytes.Equal(plain.body, pic.body) {
		t.Errorf("without its version: %q", plain.hdr.Get("Cache-Control"))
	}
	made := e.gw.drawn.made
	if again := e.do("GET", first, nil, "If-None-Match", pic.hdr.Get("ETag")); again.status != http.StatusNotModified || len(again.body) != 0 {
		t.Errorf("with its ETag: %d", again.status)
	}
	if e.shared("/hero/sevslaptop") != first || made != 1 || e.gw.drawn.made != 1 {
		t.Errorf("one picture is drawn %d times", e.gw.drawn.made)
	}

	seen := map[string]string{first: "the first"}
	change := func(what string, do func()) {
		do()
		e.clock.Advance(time.Minute)
		at := e.shared("/hero/sevslaptop")
		if was, dup := seen[at]; dup {
			t.Errorf("with %s the picture has the address of %s", what, was)
		}
		seen[at] = what
	}
	// Enrollment gave it a badge or two, so these are ones it lacks.
	for _, badge := range []string{"community-builder", "genesis-member"} {
		change(badge, func() {
			if ok, err := e.st.Award(t.Context(), store.Award{Box: "sevslaptop", Badge: badge, AwardedAt: e.clock.Now(), Source: "admin"}); err != nil || !ok {
				t.Fatal(ok, err)
			}
		})
	}
	change("another name", func() {
		odd, here := `<b>"Sev"</b> 月 & co`, "Burnaby"
		if _, err := e.st.UpdateBoxProfile(t.Context(), "sevslaptop", &odd, nil, nil); err != nil {
			t.Fatal(err)
		}
		change("another place", func() {
			if _, err := e.st.UpdateBoxProfile(t.Context(), "sevslaptop", nil, &here, nil); err != nil {
				t.Fatal(err)
			}
		})
		blank := ""
		if _, err := e.st.UpdateBoxProfile(t.Context(), "sevslaptop", nil, &blank, nil); err != nil {
			t.Fatal(err)
		}
	})
	if page := string(e.do("GET", "/hero/sevslaptop", nil).body); strings.Contains(page, "<b>\"Sev") || metaOf(t, page, "og:title") != `<b>"Sev"</b> 月 & co · Hero Profile` {
		t.Error("the name is not in the page as it was typed")
	}
	// An address that a site kept still shows the picture as it is now.
	if old := e.do("GET", first, nil); old.hdr.Get("Cache-Control") != "no-cache" {
		t.Errorf("an old address: %q", old.hdr.Get("Cache-Control"))
	} else {
		wantDrawn(t, old)
	}
}

// TestHeroPreviewOfNobody: an unknown box, a disabled one, a test box and a released one have no picture,
// and their page is the one of every profile, which says none of their words.
func TestHeroPreviewOfNobody(t *testing.T) {
	t.Parallel()
	e := drawnEnv(t)
	for _, box := range []string{"test-rig", "hiddenbox", "gonebox"} {
		e.enroll(box, testCard(box), "Secret Name")
	}
	if err := e.st.DisableBox(t.Context(), "hiddenbox"); err != nil {
		t.Fatal(err)
	}
	wantDrawn(t, e.do("GET", "/hero/gonebox/preview.png", nil))
	if err := e.st.ReleaseBox(t.Context(), "gonebox"); err != nil {
		t.Fatal(err)
	}
	general, _ := web.PreviewOf("/hero")
	for _, box := range []string{"test-rig", "hiddenbox", "gonebox", "nobody"} {
		e.do("GET", "/hero/"+box+"/preview.png", nil).want(t, http.StatusNotFound)
		page := string(e.do("GET", "/hero/"+box, nil).want(t, http.StatusOK).body)
		if strings.Contains(page, "Secret Name") || !strings.HasPrefix(metaOf(t, page, "og:image"), testSite+general.Picture+"?v=") {
			t.Errorf("the page of %s shows %q", box, metaOf(t, page, "og:image"))
		}
	}
	for _, bad := range []string{"/hero/NOBODY", "/hero/ab/preview.png", "/hero/", "/hero/a/b"} {
		e.do("GET", bad, nil).want(t, http.StatusNotFound)
	}
	e.gw.Site = nil
	e.do("GET", "/hero/nobody", nil).want(t, http.StatusNotFound)
}

// TestDrawnShelf: the gateway keeps a bounded number of pictures and draws one at a time, and requests
// for one picture draw it once. A request that waits too long is told to come back.
func TestDrawnShelf(t *testing.T) {
	t.Parallel()
	e := drawnEnv(t)
	d := &e.gw.drawn
	serve := func(key string, draw func() ([]byte, error)) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.gw.serveDrawn(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/x", nil), key, draw)
		return rec
	}
	var mu sync.Mutex
	drawing, most := 0, 0
	var all sync.WaitGroup
	for i := range 12 * maxWaiting { // twelve for each picture
		all.Go(func() {
			rec := serve(fmt.Sprint("key", i%maxWaiting), func() ([]byte, error) {
				mu.Lock()
				drawing++
				most = max(most, drawing)
				mu.Unlock()
				time.Sleep(time.Millisecond) //nolint:forbidigo // so that two drawings at once would meet
				mu.Lock()
				drawing--
				mu.Unlock()
				return []byte("picture"), nil
			})
			if rec.Code != http.StatusOK || rec.Body.String() != "picture" {
				t.Errorf("%d %s", rec.Code, rec.Body)
			}
		})
	}
	all.Wait()
	if most != 1 || d.made != maxWaiting {
		t.Errorf("%d pictures were drawn at once, and %d in all, want 1 and %d", most, d.made, maxWaiting)
	}
	big := make([]byte, 300_000)
	for i := range 2 * maxDrawn / len(big) {
		serve(fmt.Sprint("big", i), func() ([]byte, error) { return big, nil })
	}
	kept := 0
	for _, pic := range d.of {
		kept += len(pic)
	}
	if kept > maxDrawn || kept < maxDrawn-len(big) || kept != d.bytes || len(d.order) != len(d.of) {
		t.Errorf("the gateway keeps %d bytes and counts %d, in %d pictures of which it orders %d; want at most %d", kept, d.bytes, len(d.of), len(d.order), maxDrawn)
	}

	if rec := serve("bad", func() ([]byte, error) { return nil, http.ErrNoCookie }); rec.Code != http.StatusInternalServerError || rec.Header().Get("ETag") != "" {
		t.Errorf("a drawing that fails: %d %v", rec.Code, rec.Header())
	}
	d.press.wait = time.Millisecond
	d.press.slot <- struct{}{}
	rec := serve("late", func() ([]byte, error) { return []byte("picture"), nil })
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("a busy press: %d %v", rec.Code, rec.Header())
	}
}

// TestDrawnShelfCrowd: when many different pictures are asked for at once, only a few of them wait for the
// press and the rest are told at once to come back, so that a maker who sends a cover still gets a turn.
func TestDrawnShelfCrowd(t *testing.T) {
	t.Parallel()
	press := newCoverPress()
	press.wait = time.Minute
	d := &drawnShelf{press: press}
	press.slot <- struct{}{} // somebody has the press
	answers := make(chan error, 3*maxWaiting)
	for i := range 3 * maxWaiting {
		go func() {
			_, err := d.get(fmt.Sprint(i), func() ([]byte, error) { return []byte("picture"), nil })
			answers <- err
		}()
	}
	for range 2 * maxWaiting {
		if err := <-answers; !errors.Is(err, errDrawnBusy) {
			t.Fatalf("a request in the crowd got %v", err)
		}
	}
	press.leave()
	for range maxWaiting {
		if err := <-answers; err != nil {
			t.Errorf("a request that waited got %v", err)
		}
	}
}

// TestDrawnHeaders: a drawn picture and the page that names it answer HEAD as they answer GET, and carry
// the headers of the rest of the site.
func TestDrawnHeaders(t *testing.T) {
	t.Parallel()
	e := drawnEnv(t)
	e.enroll("sevslaptop", testCard("sevs-mbp"), "Sev")
	for _, path := range []string{"/hero/sevslaptop", e.shared("/hero/sevslaptop")} {
		get, head := e.do("GET", path, nil).want(t, http.StatusOK), e.do("HEAD", path, nil).want(t, http.StatusOK)
		if len(head.body) != 0 {
			t.Errorf("%s: HEAD has a body of %d bytes", path, len(head.body))
		}
		for _, name := range []string{"Content-Type", "ETag", "Cache-Control", "X-Content-Type-Options", "Content-Security-Policy"} {
			if v := get.hdr.Get(name); v == "" || v != head.hdr.Get(name) {
				t.Errorf("%s: %s is %q for GET and %q for HEAD", path, name, v, head.hdr.Get(name))
			}
		}
	}
}

// TestPartOfAPage: Slack and Facebook ask for the first bytes of a page, and take gzip. They get plain
// bytes, since a piece of a packed page may not open.
func TestPartOfAPage(t *testing.T) {
	t.Parallel()
	e := drawnEnv(t)
	e.enroll("sevslaptop", testCard("sevs-mbp"), "Sev")
	for _, path := range []string{"/hero/sevslaptop", "/showcase", "/showcase/" + web.Entries()[0].Name} {
		part := e.do("GET", path, nil, "Range", "bytes=0-4095", "Accept-Encoding", "gzip").want(t, http.StatusPartialContent)
		if enc := part.hdr.Get("Content-Encoding"); enc != "" || len(part.body) != 4096 || metaOf(t, string(part.body), "og:title") == "" {
			t.Errorf("%s: %d bytes packed as %q", path, len(part.body), enc)
		}
		if whole := e.do("GET", path, nil, "Accept-Encoding", "gzip"); whole.hdr.Get("Content-Encoding") != "gzip" {
			t.Errorf("%s: the whole page is not packed", path)
		}
	}
}

// TestMakerPreview: a maker's live entry shows its box in a wide picture, a waiting one has none, and a
// new version gives it a new address.
func TestMakerPreview(t *testing.T) {
	t.Parallel()
	e := newShelfEnv(t)
	key := e.maker("ada")
	words := map[string]any{"title": "月の庭 Moss", "name": "moss-garden"}
	sent := e.send(key, words)
	e.do("GET", "/showcase/moss-garden/preview.png", nil).want(t, http.StatusNotFound)
	e.decide(sent.Revision, "live", "", true)
	first := e.shared("/showcase/moss-garden")
	if first != "/showcase/moss-garden/preview.png?v="+strings.TrimPrefix(first, "/showcase/moss-garden/preview.png?v=") {
		t.Errorf("the picture is at %q", first)
	}
	wantDrawn(t, e.do("GET", first, nil))
	next := e.change(key, "moss-garden", map[string]any{"title": "Moss Two"})
	if e.shared("/showcase/moss-garden") != first {
		t.Error("a version that waits changes the picture")
	}
	e.decide(next.Revision, "live", "", false)
	second := e.shared("/showcase/moss-garden")
	if second == first {
		t.Error("a new version keeps the address of the picture")
	}
	wantDrawn(t, e.do("GET", second, nil))
	for _, name := range []string{"nothing", web.Entries()[0].Name} {
		e.do("GET", "/showcase/"+name+"/preview.png", nil).want(t, http.StatusNotFound)
	}
	e.gw.ShowcaseEntries = false
	e.do("GET", second, nil).want(t, http.StatusNotFound)
}
