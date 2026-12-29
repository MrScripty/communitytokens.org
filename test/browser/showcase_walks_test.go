package browser

// Whole walks on the showcase in headless Chrome, as the people who send something make them: a novelist on a
// phone, who has a website, a cover and a trailer and does not know what a key is, and four makers on a laptop.
// The steward decides with the admin commands. Each walk ends when the entry is taken down.
//
//	CT_BROWSER=1 go test -v -count=1 -run TestWalks ./test/browser/

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/web"
)

// grainy is a photo as a phone or a designer saves one: far over 2 MB, with a green edge that shows whether it
// was cut.
func grainy(t *testing.T, name string, w, h int) string {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(m, m.Rect, image.NewUniform(color.RGBA{R: 30, G: 220, B: 40, A: 255}), image.Point{}, draw.Src)
	s := uint32(2463534242)
	for y := w / 20; y < h-w/20; y++ {
		for x := w / 20; x < w-w/20; x++ {
			s ^= s << 13
			s ^= s >> 17
			s ^= s << 5
			m.SetRGBA(x, y, color.RGBA{R: 150 + uint8(s>>8&63), G: 40 + uint8(s>>16&63), B: 90 + uint8(s>>24&63), A: 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 98}); err != nil {
		t.Fatal(err)
	}
	if b.Len() < 5<<19 {
		t.Fatalf("the test's photo weighs %d bytes, too little to say anything", b.Len())
	}
	return textFile(t, name, b.Bytes())
}

// admin runs one of the steward's commands and returns what it prints.
func (s *site) admin(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := gateway.Admin(t.Context(), s.st, args, &out); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return out.String()
}

// fetched is an address of the site as an app asks for it that shows a shared link.
func fetched(t *testing.T, s *site, path string) (int, []byte) {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.server+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Host = strings.TrimPrefix(s.origin, "http://")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, body
}

// spilled are the parts of the window for makers whose words run out of their frame, over what stands below.
const spilled = `[...document.querySelectorAll("#add .add-text :is(p, li, legend, h2, h3, code, .btn, .tick)")]
	.filter((el) => el.checkVisibility() && !el.closest(".visually-hidden") && ["visible", "clip"].includes(getComputedStyle(el).overflowY) && el.scrollHeight > el.clientHeight + 4 && el.clientHeight > 0)
	.map((el) => (el.id || el.textContent.trim().slice(0, 40)) + " runs out of its frame by " + (el.scrollHeight - el.clientHeight) + " px")`

// share reads the page of an entry as an app that shows links does, and returns the page and its picture.
func share(t *testing.T, s *site, name string) (string, image.Image) {
	t.Helper()
	status, body := fetched(t, s, "/showcase/"+name)
	page := string(body)
	_, at, ok := strings.Cut(page, `<meta property="og:image" content="`)
	at, _, _ = strings.Cut(at, `"`)
	_, at, own := strings.Cut(strings.ReplaceAll(at, "&amp;", "&"), "/showcase/")
	if status != http.StatusOK || !ok || !own {
		t.Fatalf("the page of %s: %d, with a picture at %q", name, status, at)
	}
	status, raw := fetched(t, s, "/showcase/"+at)
	m, _, err := image.Decode(bytes.NewReader(raw))
	if status != http.StatusOK || err != nil {
		t.Fatalf("the picture of %s at %s: %d, %v", name, at, status, err)
	}
	return page, m
}

// keepPicture keeps a picture beside those of the pages, for a person to look at.
func (p *tab) keepPicture(name string, m image.Image) {
	p.t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.dir, p.vp.name+"-"+name+".png"), b.Bytes(), 0o600); err != nil {
		p.t.Fatal(err)
	}
}

// frontOf says what stands on the front of the box beside the form, at the middle of its top, its foot and its
// sides, in its middle and at its left end: the green edge of a grainy picture, its print, or the ground.
const frontOf = `(() => { const d = document.querySelector("#add-box canvas").getContext("2d").getImageData(0, 0, 720, 960).data;
	return [[360, 6], [360, 953], [66, 480], [653, 480], [360, 480], [20, 480]].map(([x, y]) => { const i = 4 * (720 * y + x); return d[i + 1] > 180 && d[i] < 90 ? "edge" : d[i] > 130 ? "print" : "ground"; }); })()`

// TestWalksAuthorOnAPhone goes from the link to a book on the shelf, with all that a novelist brings along: a
// website typed the way they say it, a cover for print, long and heavy, and no key.
func TestWalksAuthorOnAPhone(t *testing.T) {
	skipWithoutBrowser(t)
	s := startAdd(t)
	p := newTab(t, viewport{name: "walk-author", width: 390, height: 844, scale: 2, mobile: true})
	fits := func(state string) {
		t.Helper()
		for _, f := range append(eval[[]string](p, "faults", pageFaults), eval[[]string](p, "words over words", spilled)...) {
			t.Errorf("%s: %s", state, f)
		}
		p.snap(state, "")
	}
	openAdd(p, s)
	fits("opens")
	p.click(`label[for="add-book"]`)
	p.fill("#add-link", "http://www.ada-moss.example.org")
	if got := eval[string](p, "the link", `document.getElementById("add-link").value`); got != "https://www.ada-moss.example.org" {
		t.Errorf("a website that somebody typed with http is %q", got)
		p.fill("#add-link", "https://www.ada-moss.example.org")
	}
	p.click("#add-next")
	p.onStep(2)
	p.fill("#add-name", "The Salt Road")
	p.fill("#add-line", "Two sisters walk to the sea, and the sea walks back.")
	p.fill("#add-by", "Ada Moss")
	p.choosePicture(grainy(t, "cover-for-print.jpg", 1600, 2560))
	p.wait("an answer to the cover", `document.querySelector("#add-box canvas").checkVisibility() || document.getElementById("add-picture-bad").checkVisibility()`, 20*time.Second)
	if bad := p.text("#add-picture-bad"); bad != "" {
		t.Fatalf("a cover for print gets %q", bad)
	}
	if got, want := eval[[]string](p, "the front", frontOf), []string{"edge", "edge", "edge", "edge", "print", "ground"}; !slices.Equal(got, want) {
		t.Errorf("the front shows %q, want %q: all of the cover", got, want)
	}
	fits("cover")
	p.fill("#add-trailer", "http://youtu.be/salt")
	p.fill("#add-shop", "https://books.example.com/"+strings.Repeat("a", 290)+"?ref=x")
	p.click("#add-next")
	p.untilFault("add-shop|true|This link must be 300 characters or fewer. This has 322. A link often works without the ? and what follows it.|")
	p.fill("#add-shop", "books.example.com/salt")
	p.click("#add-next")
	p.onStep(3)
	fits("no-key")

	// They have no key, and press Send it as the button says. The fault tells them where to get one.
	p.click("#add-accept")
	p.click("#add-next")
	p.wait("the fault", `document.getElementById("add-key-bad").textContent === "Press Make me a key. Or type the key that you have: it starts with ctk_"`, 5*time.Second)
	fits("sent-without-a-key")
	p.click("#add-first-open")
	fits("the-notice")
	p.click("#add-notice")
	p.click("#add-first-make")
	p.wait("the key", `/^ctk_.{10,}/.test(document.getElementById("add-key").value)`, 10*time.Second)
	key := eval[string](p, "their key", `document.getElementById("add-key").value`)
	fits("key")
	p.click("#add-next")
	p.wait("the thanks", `document.getElementById("yours-title").textContent === "Thank you, it is here"`, 30*time.Second)
	fits("thanks")

	queue := s.admin(t, "showcase-queue")
	for _, want := range []string{"a new book", "https://www.ada-moss.example.org", "https://youtu.be/salt", "https://books.example.com/salt"} {
		if !strings.Contains(queue, want) {
			t.Errorf("the steward's queue lacks %q:\n%s", want, queue)
		}
	}
	_, revision, _ := strings.Cut(queue, "rev_")
	revision, _, _ = strings.Cut(revision, " ")
	s.admin(t, "showcase-approve", "rev_"+revision)

	// They come back with the key and find it on the shelf, under its tab.
	back := func() {
		t.Helper()
		openAdd(p, s)
		p.click("#add-sent")
		p.wait("the field for the key", `document.getElementById("yours-key").checkVisibility()`, 5*time.Second)
		p.typeInto("#yours-key", key+"\r")
		p.wait("the answer", `document.querySelectorAll("#yours-list > li").length === 1`, 10*time.Second)
	}
	back()
	if want := []string{"The Salt Road | On the shelf: We looked at it, and it is up. | Change it, Take it down, See its page"}; !slices.Equal(yoursList(p), want) {
		t.Errorf("the answer is %q, want %q", yoursList(p), want)
	}
	fits("answer")
	openShowcase(p, s.origin+"/showcase?show=books")
	loadAll(p)
	if !eval[bool](p, "the book", `!!document.querySelector('#authors [data-entry="the-salt-road"] .as-book')?.checkVisibility()`) {
		t.Error("the book does not stand under Books")
	}
	eval[bool](p, "to the book", `(document.getElementById("stories").scrollIntoView(), true)`)
	p.snap("shelf", "")
	openShowcase(p, s.origin+"/showcase/the-salt-road")
	loadAll(p)
	for _, f := range append(eval[[]string](p, "faults", pageFaults), eval[[]string](p, "the book", guestFaults)...) {
		t.Errorf("its page: %s", f)
	}
	p.snap("page", "")
	page, picture := share(t, s, "the-salt-road")
	if !strings.Contains(page, `<meta property="og:title" content="The Salt Road">`) || !strings.Contains(page, `content="Two sisters walk to the sea, and the sea walks back."`) {
		t.Error("the preview of its link lacks the title or the line")
	}
	p.keepPicture("preview", picture)

	back()
	p.click(`[data-do="remove"]`)
	p.click(`[data-do="yes"]`)
	p.wait("gone", `document.getElementById("yours-title").textContent === "Taken down"`, 10*time.Second)
	if status, _ := fetched(t, s, "/showcase/the-salt-road"); status != http.StatusNotFound {
		t.Errorf("after it was taken down its page answers %d", status)
	}
	p.finish(s)
}

// TestWalksMakersOnALaptop: a film, a record, an app and a game go from the form to the shelf, each to its tab,
// its page and the preview of its link, and away again. The steward gives the strip to each.
func TestWalksMakersOnALaptop(t *testing.T) {
	skipWithoutBrowser(t)
	s := startAdd(t)
	p := newTab(t, viewport{name: "walk-makers", width: 1440, height: 900, scale: 1})
	for _, c := range []struct{ kind, title, tab, object, cover string }{
		{"film", "The Lamp Keeper", "media", "as-tape", pictureFile(t, "poster.jpg", 1000, 1500)},
		{"music", "Songs for Slow Trains", "media", "as-record", pictureFile(t, "sleeve.png", 1500, 1500)},
		{"app", "Rain Clock", "apps", "", pictureFile(t, "screen.png", 1280, 800)},
		{"game", "Tide Pools", "games", "", pictureFile(t, "box.png", 900, 1200)},
	} {
		k, _ := web.KindNamed(c.kind)
		key, name := "ctk_walk_"+c.kind, strings.ToLower(strings.ReplaceAll(c.title, " ", "-"))
		addKey(t, s, key)
		openAdd(p, s)
		p.click(`label[for="add-` + c.kind + `"]`)
		p.fill("#add-link", c.kind+".example.org/"+c.kind)
		p.click("#add-next")
		p.onStep(2)
		p.fill("#add-name", c.title)
		p.fill("#add-line", "It is here, and it is good.")
		p.fill("#add-by", "Mei Lin")
		p.choosePicture(c.cover)
		p.wait("the picture", `document.querySelector("#add-box canvas").checkVisibility()`, 10*time.Second)
		if k.Trailer.Label != "" {
			p.fill("#add-trailer", "https://video.example.com/"+c.kind)
		}
		if k.Shop.Label != "" {
			p.fill("#add-shop", "https://shop.example.com/"+c.kind)
		}
		p.click(`label[for="add-pool"]`)
		if ink := eval[string](p, "the letters on the side", `getComputedStyle(document.querySelector("#add-box .spine b")).color`); c.kind == "film" && ink != "rgb(20, 20, 60)" {
			t.Errorf("on the paper label of the tape the title is %s, which is too light to read", ink)
		}
		p.snap(c.kind+"-form", "")
		p.click("#add-next")
		p.onStep(3)
		p.fill("#add-key", key)
		p.click("#add-accept")
		p.click("#add-next")
		p.wait("the thanks", `document.getElementById("yours-title").textContent === "Thank you, it is here"`, 30*time.Second)
		s.admin(t, "showcase-approve", s.entriesOf(t, key)[0].Revision, "--pool")

		openShowcase(p, s.origin+"/showcase?show="+c.tab)
		loadAll(p)
		slot := `document.querySelector('.slot[data-entry="` + name + `"]')`
		got := eval[[]string](p, "the shelf", `[String(`+slot+`.checkVisibility()), [...`+slot+`.querySelector(".box").classList].slice(1).join(), `+slot+`.querySelector(".btn").childNodes[1].data.trim(), `+slot+`.querySelector(".cover .lime").textContent.replace(/\s+/g, " ").trim(),
			[...document.querySelectorAll(".shop .slot.guest")].filter((b) => b.checkVisibility()).map((b) => b.dataset.shelf).join()]`)
		if want := []string{"true", c.object, k.Verb, k.Strip + " community computers", c.tab}; !slices.Equal(got, want) {
			t.Errorf("%s: the shelf shows %q, want %q", c.kind, got, want)
		}
		eval[bool](p, "to it", `(`+slot+`.scrollIntoView({ block: "center" }), true)`)
		p.snap(c.kind+"-shelf", "")
		openShowcase(p, s.origin+"/showcase/"+name)
		loadAll(p)
		for _, f := range append(eval[[]string](p, "faults", pageFaults), eval[[]string](p, "the box", guestFaults)...) {
			t.Errorf("the page of the %s: %s", c.kind, f)
		}
		p.snap(c.kind+"-page", "")
		_, picture := share(t, s, name)
		p.keepPicture(c.kind+"-preview", picture)
		s.admin(t, "showcase-remove", name)
		if status, _ := fetched(t, s, "/showcase/"+name); status != http.StatusNotFound {
			t.Errorf("%s: after it was removed its page answers %d", c.kind, status)
		}
		openShowcase(p, s.origin+"/showcase?show="+c.tab)
		if eval[bool](p, "the shelf", `!!`+slot) {
			t.Errorf("%s: after it was removed it stands on the shelf", c.kind)
		}
	}
	p.finish(s)
}
