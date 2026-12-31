package gateway

import (
	"image/color"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
	"github.com/past5/communitytokens.org/web"
)

// ofKind is what a maker of that category sends, with the links that it has a place for.
func ofKind(t *testing.T, k web.Kind) map[string]any {
	t.Helper()
	b := map[string]any{"kind": k.Word, "title": "Salt Road", "line": "Two sisters walk to the sea.", "by": "Ada Moss", "address": "https://ada.example.org/salt", "pool": true, "paid": false,
		"cover": calmCover(t, color.RGBA{R: 200, G: 40, B: 40, A: 255})}
	if k.Trailer.Label != "" {
		b["trailer"] = "https://video.example.org/salt"
	}
	if k.Shop.Label != "" {
		b["shop"] = "https://books.example.com/salt"
	}
	return b
}

// TestDeskSpeaksOfEachKind: the desk speaks of a book as a book and of a film as a film: on the first page, on
// the entry's page with its button, its checks and its reasons, and on the shelf. A cover that shows whole
// starts without our letters, and the box of a game or an app has its title.
func TestDeskSpeaksOfEachKind(t *testing.T) {
	t.Parallel()
	says := map[string][3]string{ // its name on the desk, the button that opens it, and the ready words about its picture
		"game": {"game", "Play the game", "The picture is"}, "app": {"app", "Open the app", "The picture is"},
		"book": {"book", "Read the book", "The cover is"}, "blog": {"publication", "Read the publication", "The picture is"},
		"music": {"music", "Listen to the music", "The cover is"}, "film": {"film", "Watch the film", "The poster is"},
		"art": {"artwork", "Look at the artwork", "The picture is"}, "interactive": {"experience", "Open the experience", "The picture is"},
		"other": {"project", "Open the project", "The picture is"},
	}
	for _, k := range web.Kinds() {
		t.Run(k.Word, func(t *testing.T) {
			t.Parallel()
			e := newDeskEnv(t)
			sent := e.send(e.maker("ada"), ofKind(t, k))
			path, want := "/e/"+sent.Revision, says[k.Word]
			name := want[0]
			wantStatus(t, "the first page", e.at("GET", "/", nil), http.StatusOK, web.DeskName(name)+", sent ")
			a := e.at("GET", path, nil)
			has := []string{"New " + name, want[1] + "<", "It is the " + name + " that the words and the picture describe.", want[2] + " hard to read when it is small.",
				"Please send the address of the " + name + " itself.", "We cannot tell that the " + name + " is yours to show.", "Dress the " + k.Object, ">New " + name + " by <bdi>Ada Moss</bdi></h2>",
				"“" + k.Strip + " community computers”", "/img/showcase/icon-" + k.Word + ".svg"}
			for _, l := range []struct {
				web.Offer
				address string
			}{{k.Trailer, "https://video.example.org/salt"}, {k.Shop, "https://books.example.com/salt"}} {
				if l.Verb != "" {
					has = append(has, `href="`+l.address+`" target="_blank" rel="noopener noreferrer nofollow">`+l.Verb+"<", `<dd class="addr">`+l.address+"</dd>", "The other links lead where their names say.")
				}
			}
			switch verbs := strings.Trim(k.Trailer.Verb+", "+k.Shop.Verb, ", "); { // Approve is in sight from the start, and these links are not
			case k.Trailer.Verb != "" && k.Shop.Verb != "":
				has = append(has, "Two more links: "+verbs+`. <a href="#links">Open them</a>`)
			case verbs != "":
				has = append(has, "One more link: "+verbs+`. <a href="#links">Open it</a>`)
			case strings.Contains(a.page, "more link"):
				t.Error("a note speaks of links that there are none of")
			}
			if k.Trailer.Verb == "" && k.Shop.Verb == "" && strings.Contains(a.page, "The other links") {
				t.Error("the checks speak of links that there are none of")
			}
			wantStatus(t, "its page", a, http.StatusOK, has...)
			if w := k.Word; w != "game" && w != "app" {
				for _, wrong := range []string{"the game", "the app", "New game", "New app"} {
					if strings.Contains(a.page, wrong+" ") || strings.Contains(a.page, wrong+"<") {
						t.Errorf("a %s has %q on its page", w, wrong)
					}
				}
			}

			none := formValues(t, a.page).Get("letters") == "none"
			if none != k.Whole() {
				t.Errorf("it starts without letters: %v, want %v", none, k.Whole())
			}
			wantStatus(t, "its own page in the frame", e.at("GET", path+"/view/page", nil), http.StatusOK, k.Called+" by", k.Verb+"<", k.Back)
			wantStatus(t, "the shelf in the frame", e.at("GET", path+"/view/phone", nil), http.StatusOK, `data-kind="`+k.Word+`"`, k.Verb+"<")
			wantStatus(t, "the sheet as a page", e.at("GET", path+"/ask", nil), http.StatusOK, want[2]+" hard to read")

			goes(t, "the approval", e.at("POST", path+"/approve", url.Values{"pool": {"1"}}), "/n/salt-road")
			wantStatus(t, "its page once live", e.at("GET", "/n/salt-road", nil), http.StatusOK, "As the big "+k.Object, want[1]+"<")
			if got := e.mustAdmin("showcase-dress", "salt-road"); strings.Contains(got, ": no letters,") != k.Whole() {
				t.Errorf("Approve alone dressed it as %q", got)
			}
		})
	}
}

// TestDeskWholeCoverLetters: the steward may set the title on a book all the same, and the next version keeps
// that. When a maker makes a game of a book, the box starts with the title that the letters set.
func TestDeskWholeCoverLetters(t *testing.T) {
	t.Parallel()
	e := newShelfEnv(t)
	ada, red := e.maker("ada"), calmCover(t, color.RGBA{R: 200, G: 40, B: 40, A: 255})
	first := e.send(ada, book(map[string]any{"cover": red}))
	if got := e.mustAdmin("showcase-dress", first.Revision); !strings.Contains(got, "): no letters, side 11, the whole picture; nobody has chosen yet") {
		t.Errorf("a book starts as %q", got)
	}
	e.mustAdmin("showcase-approve", first.Revision)
	again := e.change(ada, "the-salt-road", book(map[string]any{"cover": red, "line": "Three sisters."}))
	if got := e.mustAdmin("showcase-dress", again.Revision); !strings.Contains(got, "): no letters, side 11, ") {
		t.Errorf("the next version starts as %q", got)
	}
	e.mustAdmin("showcase-dress", "the-salt-road", "--letters", "gold", "--place", "foot", "--side", "40")
	if got := e.mustAdmin("showcase-dress", again.Revision); !strings.Contains(got, "): gold at the foot, side 40, ") {
		t.Errorf("after letters on the live one the next version starts as %q", got)
	}
	game := e.change(ada, "the-salt-road", map[string]any{"kind": "game", "title": "The Salt Road", "cover": red, "trailer": "", "shop": ""})
	e.mustAdmin("showcase-dress", "the-salt-road", "--letters", "none")
	if got := e.mustAdmin("showcase-dress", game.Revision); strings.Contains(got, "no letters") || !strings.Contains(got, "side 40") {
		t.Errorf("a game made of the book starts as %q", got)
	}
}

// TestDeskLinksOfAChange: a new link to a trailer or a shop asks for a second look, as a new address does, in
// the terminal, in the mail and on the desk. One that went asks for none and shows among the changes.
func TestDeskLinksOfAChange(t *testing.T) {
	t.Parallel()
	e := newDeskEnv(t)
	ada := e.maker("ada")
	first := e.send(ada, book(map[string]any{"shop": ""}))
	e.mustAdmin("showcase-approve", first.Revision)
	next := e.change(ada, "the-salt-road", book(map[string]any{"trailer": "https://other.example.net/film", "shop": "https://books.example.com/salt"}))
	trailer := "the link to a trailer is new: it was https://video.example.org/salt"
	shop := "the link to a shop is new: there was none"
	wantStatus(t, "the desk", e.at("GET", "/e/"+next.Revision, nil), http.StatusOK, trailer, shop, "https://other.example.net/film", "<bdi>https://video.example.org/salt</bdi>", `<th scope="row">Shop</th>`)
	queue := e.mustAdmin("showcase-queue")
	for _, want := range []string{trailer, shop} {
		if !strings.Contains(strings.Join(strings.Fields(queue), " "), want) {
			t.Errorf("the queue lacks %q:\n%s", want, queue)
		}
	}
	m, err := e.gw.alertMail(t.Context(), []store.ShowcaseEntry{must2entry(t, e, next.Revision)}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"A change to a live book waits for you", "Check: the link to a trailer is new: it was https[:]//video[.]example[.]org/salt.\n", "> Trailer: https[:]//other[.]example[.]net/film\n", "> Shop: https[:]//books[.]example[.]com/salt\n"} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("the mail lacks %q:\n%s", want, m.Text)
		}
	}
	if a := e.at("GET", "/e/"+next.Revision, nil); strings.Contains(a.page, "more links") {
		t.Error("a change has a note about its links beside the checks")
	}
	gone := e.change(ada, "the-salt-road", book(map[string]any{"trailer": "", "shop": ""}))
	a := e.at("GET", "/e/"+gone.Revision, nil)
	wantStatus(t, "without its links", a, http.StatusOK, `<th scope="row">Trailer</th>`)
	if strings.Contains(a.page, "link to a trailer is new") {
		t.Error("a link that went asks for a second look")
	}
}

func must2entry(t *testing.T, e deskEnv, revision string) store.ShowcaseEntry {
	t.Helper()
	x, err := e.st.ShowcaseEntryAt(t.Context(), revision)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

// TestUnknownKind: a category that a newer release wrote asks for a second look wherever the steward reads.
func TestUnknownKind(t *testing.T) {
	t.Parallel()
	checks := entryChecks(store.ShowcaseEntry{Kind: "hologram", Title: "Moss", By: "Ada"}, store.ShowcaseEntry{})
	if want := []entryCheck{{"kind", `this gateway does not know the category "hologram"`}}; !slices.Equal(checks, want) {
		t.Errorf("the checks are %q, want %q", checks, want)
	}
}

// TestUndoOfABook: a decision and back leaves the category and both links as they were.
func TestUndoOfABook(t *testing.T) {
	t.Parallel()
	e := newEntryEnv(t)
	sent := e.send(e.maker("ada"), book(nil))
	was, err := e.st.ShowcaseEntryAt(t.Context(), sent.Revision)
	if err != nil {
		t.Fatal(err)
	}
	e.mustAdmin("showcase-decline", sent.Revision, "no")
	e.clock.Advance(time.Minute)
	e.mustAdmin("showcase-undo", "the-salt-road")
	is, err := e.st.ShowcaseEntryAt(t.Context(), sent.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if is.Kind != "book" || is.Trailer != was.Trailer || is.Shop != was.Shop || is.State != store.EntryWaiting || string(is.Cover) != string(was.Cover) {
		t.Errorf("after Undo it is %s with %q and %q, %s", is.Kind, is.Trailer, is.Shop, is.State)
	}
}
