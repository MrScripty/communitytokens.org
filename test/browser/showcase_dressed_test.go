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
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/gateway"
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
