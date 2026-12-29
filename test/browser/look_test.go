package browser

// Whole pages as pictures, and what became of them after a change. TestLook saves each page of
// CT_LOOK_PAGES from its head to its foot at 390, 1440 and 1920 px in CT_LOOK_SAVE, and with
// CT_LOOK_COMPARE it compares them with the pictures that an earlier build saved there, pixel for pixel.
// CT_LOOK_STYLES=1 compares the computed style of every element too, at more widths, still and in motion:
// that finds a rule that a move from one sheet to another has lost.
//
//	mkdir -p <dir>; CT_BROWSER=1 CT_LOOK_PAGES='/security /showcase' CT_LOOK_SAVE=<dir> go test -count=1 -run 'TestLook$' ./test/browser/

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// steady stops what differs from one load of a page to the next: the clock, and which lamps are lit.
const steady = `(() => {
	const Then = Date, at = new Then(2026, 11, 28, 9, 50, 0).getTime();
	window.Date = class extends Then { constructor(...a) { if (a.length) { super(...a); } else { super(at); } } static now() { return at; } };
	Math.random = () => 0.5;
})();`

// jsStyles is the style of every element and of what stands before and after it: a list of styles and,
// for each element, its name and the number of its style. A property that a page can name stands in one
// text, so a difference can be told by its name.
const jsStyles = `(() => {
	const styles = new Map(), out = [];
	const of = (el, pseudo) => {
		const s = getComputedStyle(el, pseudo);
		if (pseudo && (s.content === "none" || s.content === "normal")) return -1;
		const text = [...s].map((k) => k + ": " + s.getPropertyValue(k)).join("\n");
		if (!styles.has(text)) styles.set(text, styles.size);
		return styles.get(text);
	};
	for (const el of document.querySelectorAll("body, body *")) {
		if (el.closest("script, template, path")) continue;
		const name = el.tagName.toLowerCase() + (el.id ? "#" + el.id : "") + [...el.classList].map((c) => "." + c).join("");
		out.push({ name: (el.parentElement.id ? "#" + el.parentElement.id : el.parentElement.className || el.parentElement.tagName.toLowerCase()) + " > " + name,
			style: [of(el), of(el, "::before"), of(el, "::after")] });
	}
	return JSON.stringify({ styles: [...styles.keys()], elements: out });
})()`

type pageStyles struct {
	Styles   []string `json:"styles"`
	Elements []struct {
		Name  string `json:"name"`
		Style [3]int `json:"style"`
	} `json:"elements"`
}

// wholePage is a picture of the page from its head to its foot, with what loads as one scrolls to it.
func wholePage(p *tab, url string) []byte {
	p.t.Helper()
	openShowcase(p, url)
	// A large picture shown small comes out a little different from one load to the next, unless each pixel is taken as it is.
	eval[bool](p, "pixels as they are", `(() => { const s = new CSSStyleSheet(); s.replaceSync("* { image-rendering: pixelated !important; }"); document.adoptedStyleSheets = [s]; return true; })()`)
	eval[bool](p, "load all pictures", `(document.querySelectorAll("img[loading=lazy]").forEach((i) => { i.loading = "eager"; }), true)`)
	for eval[bool](p, "scroll on", `(() => { const y = scrollY; scrollBy({ top: innerHeight / 2, behavior: "instant" }); return scrollY > y; })()`) {
		pause(p.t.Context(), 60*time.Millisecond)
	}
	p.wait("the parts that load late", `!document.querySelector(".waits")`, 10*time.Second)
	eval[bool](p, "back to the head", `(scrollTo({ top: 0, behavior: "instant" }), true)`)
	p.wait("all pictures", `[...document.images].every((i) => i.complete)`, 20*time.Second)
	p.do("draw all pictures", chromedp.Evaluate[chromedp.Void](`Promise.allSettled([...document.images].map((i) => i.decode()))`, chromedp.EvalAwaitPromise))
	pause(p.t.Context(), 400*time.Millisecond) // what a script fills from the server
	return run(p, "the picture", chromedp.FullScreenshot(100))
}

// farApart counts the pixels that differ by more than an eighth of the scale in one of their colours. Chrome
// mixes half-clear light a little differently from one load to the next. It is -1 for pictures of two sizes.
func farApart(t *testing.T, a, b []byte) int {
	t.Helper()
	ia, err := png.Decode(bytes.NewReader(a))
	if err != nil {
		t.Fatal(err)
	}
	ib, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if ia.Bounds() != ib.Bounds() {
		return -1
	}
	n, far := 0, func(x, y uint32) bool { return max(x, y)-min(x, y) > 0x2000 }
	for y := ib.Bounds().Min.Y; y < ib.Bounds().Max.Y; y++ {
		for x := ib.Bounds().Min.X; x < ib.Bounds().Max.X; x++ {
			ar, ag, ab, _ := ia.At(x, y).RGBA()
			br, bg, bb, _ := ib.At(x, y).RGBA()
			if far(ar, br) || far(ag, bg) || far(ab, bb) {
				n++
			}
		}
	}
	return n
}

// TestLook: see the top of this file.
func TestLook(t *testing.T) {
	skipWithoutBrowser(t)
	save, compare := lookDir(t, "CT_LOOK_SAVE"), lookDir(t, "CT_LOOK_COMPARE")
	if save == nil && compare == nil {
		t.Skip("set CT_LOOK_SAVE or CT_LOOK_COMPARE to a folder for the pictures")
	}
	paths := strings.Fields(os.Getenv("CT_LOOK_PAGES"))
	if len(paths) == 0 {
		t.Fatal("CT_LOOK_PAGES names no page")
	}
	s := startShelves(t)
	stem := func(kind, path string, width int64) string {
		name := strings.Trim(strings.ReplaceAll(path, "/", "-"), "-")
		return fmt.Sprintf("%s%s-%d", kind, map[bool]string{true: "home", false: name}[name == ""], width)
	}
	open := func(t *testing.T, vp viewport) *tab {
		p := newTab(t, vp)
		p.do("a steady page", chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
			_, err := cdp.Call(ctx, tg, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: steady})
			return err
		}))
		return p
	}
	for _, vp := range []viewport{
		{name: "look-390", width: 390, height: 844, scale: 1, mobile: true},
		{name: "look-1440", width: 1440, height: 900, scale: 1},
		{name: "look-1920", width: 1920, height: 1080, scale: 1},
	} {
		t.Run(vp.name, func(t *testing.T) {
			p := open(t, vp)
			for _, path := range paths {
				got, name := wholePage(p, s.origin+path), stem("", path, vp.width)
				if save != nil {
					if err := save.WriteFile(name+".png", got, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if compare == nil {
					continue
				}
				want, err := compare.ReadFile(name + ".png")
				if err != nil {
					t.Fatal(err)
				}
				n := farApart(t, want, got)
				for try := 0; n != 0 && try < 3; try++ { // Chrome does not lay down every light twice alike
					if again := wholePage(p, s.origin+path); farApart(t, want, again) == 0 {
						n = 0
					}
				}
				if n == 0 {
					t.Logf("%s: the same", name)
					continue
				}
				_, why, pic := pngDiff(t, want, got)
				t.Errorf("%s: %d pixels are far apart; %s", name, n, why)
				if save != nil && pic != nil {
					_ = save.WriteFile(name+"-diff.png", pic, 0o600)
				}
			}
			p.finish(s)
		})
	}
	if os.Getenv("CT_LOOK_STYLES") == "" {
		return
	}
	for _, width := range []int64{320, 390, 768, 901, 1024, 1200, 1300, 1440, 1600, 1920, 2560} {
		for _, motion := range []string{"reduce", "no-preference"} {
			t.Run(fmt.Sprintf("styles-%d-%s", width, motion), func(t *testing.T) {
				p := open(t, viewport{name: "look-styles", width: width, height: 900, scale: 1, mobile: width < 700})
				p.do("motion", chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error { return setMotion(ctx, tg, motion) }))
				for _, path := range paths {
					openShowcase(p, s.origin+path)
					pause(t.Context(), 400*time.Millisecond)
					if motion == "no-preference" { // at one moment of every motion
						eval[bool](p, "stop", `(document.getAnimations().forEach((a) => { a.pause(); a.currentTime = 0; }), true)`)
					}
					got, name := eval[string](p, "the styles", jsStyles), stem("styles-"+motion+"-", path, width)+".json"
					if save != nil {
						if err := save.WriteFile(name, []byte(got), 0o600); err != nil {
							t.Fatal(err)
						}
					}
					if compare == nil {
						continue
					}
					want, err := compare.ReadFile(name)
					if err != nil {
						t.Fatal(err)
					}
					compareStyles(t, name, string(want), got)
				}
			})
		}
	}
}

// compareStyles tells which elements have another style than before, and in which properties.
func compareStyles(t *testing.T, name, before, after string) {
	t.Helper()
	var a, b pageStyles
	own := regexp.MustCompile(`http://[a-z.]+:[0-9]+/`) // each gateway of a test has a port of its own
	before, after = own.ReplaceAllString(before, "/"), own.ReplaceAllString(after, "/")
	if json.Unmarshal([]byte(before), &a) != nil || json.Unmarshal([]byte(after), &b) != nil {
		t.Fatalf("%s: the styles are not JSON", name)
	}
	of := func(p pageStyles, i int) []string {
		if i < 0 {
			return nil
		}
		// Values that follow from others, and variables, which count where a property takes one.
		return slices.DeleteFunc(strings.Split(p.Styles[i], "\n"), func(s string) bool {
			key, _, _ := strings.Cut(s, ": ")
			return strings.HasPrefix(key, "--") || slices.Contains([]string{"block-size", "inline-size", "perspective-origin", "transform-origin"}, key)
		})
	}
	told, next := map[string]int{}, 0
	for _, e := range b.Elements { // elements that one of the two pages lacks are passed over
		at := next
		for at < len(a.Elements) && a.Elements[at].Name != e.Name {
			at++
		}
		if at == len(a.Elements) {
			told["new: "+e.Name]++
			continue
		}
		next = at + 1
		for i, part := range []string{"", "::before", "::after"} {
			was, is := of(a, a.Elements[at].Style[i]), of(b, e.Style[i])
			for _, line := range is {
				if !slices.Contains(was, line) {
					key, _, _ := strings.Cut(line, ": ")
					old := slices.IndexFunc(was, func(s string) bool { return strings.HasPrefix(s, key+": ") })
					from := "none"
					if old >= 0 {
						from = was[old]
					}
					told[e.Name+part+": "+from+" -> "+line]++
				}
			}
			if len(was) > 0 && len(is) == 0 {
				told[e.Name+part+" is gone"]++
			}
		}
	}
	lines := make([]string, 0, len(told))
	for k, n := range told {
		lines = append(lines, fmt.Sprintf("%dx %s", n, k))
	}
	slices.Sort(lines)
	if len(lines) > 0 {
		t.Errorf("%s: %d differences:\n%s", name, len(lines), strings.Join(lines, "\n"))
	}
}
