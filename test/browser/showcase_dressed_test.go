package browser

// Boxes of other makers that the gateway dressed (ADR 0090), beside ours: with their titles set on the
// pictures, with sides in the pictures' colours, and with one of them in front.
//
//	CT_BROWSER=1 go test -v -count=1 -run TestDressedBoxes ./test/browser/

import (
	"image/color"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/web"
)

// stewardDir is where the pictures of the desk and of the dressed boxes go.
func stewardDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join("..", "..", "dist", "screenshots", "steward")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	return dir
}

func adminCommand(t *testing.T, s *site, args ...string) {
	t.Helper()
	if err := gateway.Admin(t.Context(), s.st, args, io.Discard); err != nil {
		t.Fatalf("admin %q: %v", args, err)
	}
}

func dressedMakers(t *testing.T) []made {
	t.Helper()
	night, sand := color.RGBA{14, 18, 40, 255}, color.RGBA{236, 190, 120, 255}
	leaf, paper := color.RGBA{40, 120, 70, 255}, color.RGBA{250, 249, 244, 255}
	return []made{
		{Name: "older-one", Kind: "game", Title: "Older", Line: "The first of all.", Address: "https://older.example.org/", By: "Cy", Cover: dusk(t, 720, 960, sand, leaf, false)},
		{Name: "quiet-water", Kind: "game", Title: "Quiet Water", Line: "Row across a lake before the sun is up.", Address: "https://water.example.org/", By: "Ada", Cover: dusk(t, 720, 960, night, sand, true)},
		{Name: "paper-moons", Kind: "app", Title: "Paper Moons", Line: "Fold one for every evening.", Address: "https://moons.example.org/", By: "Bo", Cover: dusk(t, 720, 960, paper, paper, false)},
		{Name: "snow-yard", Kind: "game", Title: "Снежный двор", Line: "Лепите снеговика с соседями.", Address: "https://yard.example.org/", By: "Мария", Strip: true, Cover: dusk(t, 1400, 500, leaf, paper, false)},
		{Name: "long-one", Kind: "game", Title: "The Extraordinary Adventures of a Raccoon in a City of Rain", Line: "It rains.", Address: "https://rain.example.org/", By: "Ada", Cover: dusk(t, 720, 960, sand, night, false)},
	}
}

// TestDressedBoxes: at every width the dressed boxes stand whole on both shelves, those in front first, and
// the big one has the landing page's first place.
func TestDressedBoxes(t *testing.T) {
	skipWithoutBrowser(t)
	s := startShelves(t)
	list := dressedMakers(t)
	for i, revision := range sendMade(t, s, list) {
		args := []string{"showcase-approve", revision}
		if list[i].Strip {
			args = append(args, "--pool")
		}
		adminCommand(t, s, args...)
	}
	adminCommand(t, s, "showcase-feature", "paper-moons")
	shelves := []struct{ path, sel, name string }{{"/", "#community-showcase", "home"}, {"/showcase", "#games", "showcase"}}
	for _, big := range []bool{false, true} {
		want := map[string]string{"home": "paper-moons long-one snow-yard quiet-water", "showcase": "paper-moons snow-yard long-one quiet-water older-one"}
		if big {
			adminCommand(t, s, "showcase-feature", "quiet-water", "--big")
			want = map[string]string{"home": "quiet-water paper-moons long-one snow-yard", "showcase": "quiet-water paper-moons snow-yard long-one older-one"}
		}
		for _, vp := range []viewport{
			{name: "dressed-1440", width: 1440, height: 900, scale: 1},
			{name: "dressed-1920", width: 1920, height: 1080, scale: 1},
			{name: "dressed-390", width: 390, height: 844, scale: 2, mobile: true},
			{name: "dressed-320", width: 320, height: 568, scale: 2, mobile: true},
		} {
			if big {
				vp.name += "-big"
			}
			t.Run(vp.name, func(t *testing.T) {
				p := newTab(t, vp)
				p.dir = stewardDir(t)
				for _, shelf := range shelves {
					openShowcase(p, s.origin+shelf.path)
					loadAll(p)
					for _, f := range append(eval[[]string](p, "faults", pageFaults), eval[[]string](p, "the makers' boxes", guestFaults)...) {
						t.Errorf("%s: %s", shelf.path, f)
					}
					names := eval[[]string](p, "the order", `[...document.querySelectorAll("`+shelf.sel+` .slot[data-entry]")].map((s) => s.dataset.entry)`)
					guests := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return slices.Contains(entryNames(), n) })
					if got := strings.Join(guests, " "); got != want[shelf.name] {
						t.Errorf("%s has %q, want %q", shelf.path, got, want[shelf.name])
					}
					if shelf.name == "home" && (names[0] == "quiet-water") != big {
						t.Errorf("the landing page begins with %s", names[0])
					}
					p.snap("shelf-"+shelf.name, shelf.sel)
				}
				p.finish(s)
			})
		}
	}
}

// TestFormFrontFills: in the form the picture stands on the front as it will on the shelf: it fills a box, a book,
// a record and a tape, with the strip and without it, and shows whole in a frame. Whoever sends the box of a game
// reads that we may set the title on it, and an author reads no such line.
func TestFormFrontFills(t *testing.T) {
	skipWithoutBrowser(t)
	s := startAdd(t)
	for _, vp := range []viewport{{name: "front-1440", width: 1440, height: 900, scale: 1}, {name: "front-390", width: 390, height: 844, scale: 2, mobile: true}} {
		p := newTab(t, vp)
		openAdd(p, s)
		typeEntry(p, "Moss Garden", pictureFile(t, "moss.png", 720, 960))
		for _, k := range web.Kinds() {
			// The buttons of the first step answer from the second too.
			eval[bool](p, "choose "+k.Word, `(document.getElementById("add-`+k.Word+`").click(), true)`)
			for _, strip := range []bool{false, true} {
				eval[bool](p, "the strip", `(() => { const c = document.getElementById("add-pool"); if (c.checked !== `+strconv.FormatBool(strip)+`) c.click(); return true; })()`)
				got := eval[string](p, "the front", `(() => {
					const cover = document.querySelector("#add-box .cover"), pic = cover.querySelector("canvas"), strip = cover.querySelector(".lime"), at = pic.getBoundingClientRect();
					const low = strip && strip.checkVisibility() ? strip.offsetTop : cover.clientHeight;
					return getComputedStyle(pic).objectFit + " " + (Math.abs(pic.offsetWidth - cover.clientWidth) <= 1 && Math.abs(pic.offsetHeight - low) <= 1 ? "all" : pic.offsetWidth + "x" + pic.offsetHeight + " of " + cover.clientWidth + "x" + low);
				})()`)
				want := map[bool]string{true: "contain all", false: "cover all"}[k.Object == "frame"]
				if got != want {
					t.Errorf("%s, %s, strip %v: the front is %q, want %q", vp.name, k.Word, strip, got, want)
				}
			}
			says := eval[string](p, "of the title", `document.getElementById("add-titled").textContent`)
			if want := map[bool]string{false: "We may set your title on it."}[k.Whole()]; says != want {
				t.Errorf("%s: the form says %q of the title, want %q", k.Word, says, want)
			}
		}
		p.finish(s)
	}
}
