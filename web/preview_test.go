package web

import (
	"bytes"
	"html"
	"image/png"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	previewW, previewH = 1200, 630
	previewBytes       = 300 << 10 // WhatsApp drops a picture above it
	previewHead        = 4 << 10   // where the sites that show a link look for the tags
)

// tagsOf are the tags of a page's preview, each with every value that the page gives it.
func tagsOf(page string) map[string][]string {
	found := map[string][]string{}
	for _, m := range regexp.MustCompile(`<meta (?:property|name)="((?:og|twitter):[^"]+)" content="([^"]*)">`).FindAllStringSubmatch(page, -1) {
		found[m[1]] = append(found[m[1]], html.UnescapeString(m[2]))
	}
	return found
}

// checkTags fails unless the page has every tag of p once, near its top, with addresses under site.
func checkTags(t *testing.T, name, page string, p Preview, site, address string) {
	t.Helper()
	want := map[string]string{
		"og:type": "website", "og:site_name": "Community Tokens", "og:title": p.Title, "og:description": p.Line,
		"og:url": address, "og:image": site + pictureAddress(p.Picture), "og:image:type": "image/png",
		"og:image:width": strconv.Itoa(previewW), "og:image:height": strconv.Itoa(previewH), "og:image:alt": p.Alt,
		"og:locale": "en_CA", "twitter:card": "summary_large_image",
	}
	found := tagsOf(page)
	if len(found) != len(want) {
		t.Errorf("%s has %d kinds of tags, want %d", name, len(found), len(want))
	}
	for tag, text := range want {
		if got := found[tag]; len(got) != 1 || got[0] != text {
			t.Errorf("%s: %s is %q, want %q once", name, tag, got, text)
		}
		if at := strings.Index(page, `"`+tag+`"`); at > previewHead {
			t.Errorf("%s: %s stands at byte %d", name, tag, at)
		}
	}
	if end := strings.Index(page, "</head>"); end < strings.LastIndex(page, `"og:`) {
		t.Errorf("%s has tags below its head", name)
	}
}

// pageAt is the page that h serves at path for a gateway at site.
func pageAt(t *testing.T, h http.Handler, path, site string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, At(httptest.NewRequestWithContext(t.Context(), "GET", path, nil), site))
	if rec.Code != 200 {
		t.Fatalf("%s: %d", path, rec.Code)
	}
	return rec.Body.String()
}

// TestEveryPageHasAPreview: each page of the site, the messenger and the showcase is in the table of
// previews and carries its tags under the address of the gateway that serves it. A page added without
// an entry in the table fails here.
func TestEveryPageHasAPreview(t *testing.T) {
	var paths []string
	err := fs.WalkDir(files, ".", func(name string, _ fs.DirEntry, err error) error {
		if strings.HasSuffix(name, ".html") {
			paths = append(paths, pagePath(name))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) < 7 {
		t.Fatalf("the site has %d pages: %v", len(paths), paths)
	}
	paths = append(paths, "/", "/showcase", "/sysop", "/messenger") // templates, and the messenger's own handler
	for _, path := range paths {
		h := Handler()
		if path == "/messenger" {
			h = Chat()
		}
		p, ok := PreviewOf(path)
		if !ok {
			t.Errorf("%s has no entry in the table of previews (preview.go)", path)
			continue
		}
		for _, site := range []string{"https://communitytokens.org", "https://frankfurt.communitytokens.org"} {
			checkTags(t, path, pageAt(t, h, path, site), p, site, site+path)
		}
	}
	for _, p := range Previews() {
		if p.Path != "" && !slices.Contains(paths, p.Path) {
			t.Errorf("the table has %s, which is no page", p.Path)
		}
	}
	// A handler on its own, as in a test, gives the address of the first gateway.
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/badges", nil))
	if got := tagsOf(rec.Body.String())["og:url"]; len(got) != 1 || got[0] != "https://communitytokens.org/badges" {
		t.Errorf("without a gateway the badges page is at %q", got)
	}
}

// TestPreviewWords: titles, lines and pictures are each page's own, and the lines keep to the house
// rules for the site's words.
func TestPreviewWords(t *testing.T) {
	seen := map[string]string{}
	for _, p := range Previews() {
		for what, s := range map[string]string{"title": p.Title, "line": p.Line, "picture": p.Picture, "alt": p.Alt} {
			if s == "" {
				t.Errorf("%q has no %s", p.Path, what)
			} else if other, dup := seen[what+s]; dup {
				t.Errorf("%q and %q share the %s %q", p.Path, other, what, s)
			}
			seen[what+s] = p.Path
		}
		if n := len(p.Title); n > 65 {
			t.Errorf("%q: the title has %d letters, and WhatsApp cuts it after about 65", p.Path, n)
		}
		if n := len(p.Line); n > 110 {
			t.Errorf("%q: the line has %d letters, and WhatsApp cuts it after about 110", p.Path, n)
		}
		for _, fault := range readerFaults(p.Title + "\n" + p.Line + "\n" + p.Alt) {
			t.Errorf("%q has %s", p.Path, fault)
		}
	}
}

// TestPreviewPictures: every picture is served as a PNG of 1200 by 630 that weighs under 300 KB, and
// every picture in the folder belongs to a page.
func TestPreviewPictures(t *testing.T) {
	h, used := Handler(), map[string]bool{}
	for _, p := range Previews() {
		used[strings.TrimPrefix(p.Picture, "/")] = true
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", p.Picture, nil))
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" {
			t.Errorf("%s: %d %q", p.Picture, rec.Code, rec.Header().Get("Content-Type"))
			continue
		}
		if n := rec.Body.Len(); n >= previewBytes {
			t.Errorf("%s weighs %d bytes, want under %d", p.Picture, n, previewBytes)
		}
		size, err := png.DecodeConfig(bytes.NewReader(rec.Body.Bytes()))
		if err != nil || size.Width != previewW || size.Height != previewH {
			t.Errorf("%s is %d by %d (%v), want %d by %d", p.Picture, size.Width, size.Height, err, previewW, previewH)
		}
	}
	in, err := fs.Glob(files, "img/preview/*")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range in {
		if !used[name] {
			t.Errorf("%s belongs to no page", name)
		}
	}
}

// TestPictureAddress: the sites that show a link keep a picture by its address, so the address of each
// picture in the repository holds a hash of it. Every other address stays as it is.
func TestPictureAddress(t *testing.T) {
	seen := map[string]bool{}
	pictures := []string{}
	for _, p := range Previews() {
		pictures = append(pictures, p.Picture)
	}
	for _, e := range Entries() {
		pictures = append(pictures, e.Wide)
	}
	for _, name := range pictures {
		at, version, _ := strings.Cut(pictureAddress(name), "?v=")
		if at != name || len(version) != 16 || seen[version] {
			t.Errorf("%s has the address %s", name, pictureAddress(name))
		}
		seen[version] = true
	}
	if at := pictureAddress("/hero/sev/preview.png?v=1"); at != "/hero/sev/preview.png?v=1" {
		t.Errorf("a drawn picture has the address %s", at)
	}
}

// TestPreviewOwn: a gateway can give a page a preview of its own, as for one box's messenger. The page
// then says so in place of the table, its ETag differs, and a name cannot break out of the tag.
func TestPreviewOwn(t *testing.T) {
	h := Chat()
	p, _ := PreviewOf("/messenger")
	p.Title, p.Address = `Ask "sev" <b>`, "https://sev.communitytokens.org/"
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, As(r, "https://communitytokens.org", p))
	checkTags(t, "/", rec.Body.String(), p, "https://communitytokens.org", p.Address)
	if strings.Contains(rec.Body.String(), "<b>") {
		t.Error("the title stands in the page unescaped")
	}
	other := httptest.NewRecorder()
	h.ServeHTTP(other, At(r, "https://communitytokens.org"))
	if a, b := rec.Header().Get("ETag"), other.Header().Get("ETag"); a == "" || a == b {
		t.Errorf("two previews of one page have the ETags %s and %s", a, b)
	}
	again := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	again.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, As(again, "https://communitytokens.org", p))
	if rec.Code != http.StatusNotModified {
		t.Errorf("with its ETag: %d", rec.Code)
	}
}

// TestEntryPreviews: the page of each of our games and apps has the same tags as every other page, with
// the entry's own words and picture.
func TestEntryPreviews(t *testing.T) {
	const site = "https://communitytokens.org"
	for _, e := range Entries() {
		p := Preview{Title: e.Title, Line: e.Line, Picture: e.Wide, Alt: "The box of " + e.Title + " on a lit shelf"}
		checkTags(t, e.Name, string(EntryPage(e.Head(site))), p, site, site+"/showcase/"+e.Name)
	}
}

// TestPreviewWithout: a page that the table lacks says what the site is, under its own address.
func TestPreviewWithout(t *testing.T) {
	general, _ := PreviewOf("/a-new-page")
	page := "<title>x</title>" + string(PreviewTags("/a-new-page", "https://communitytokens.org")) + "</head>"
	checkTags(t, "/a-new-page", page, general, "https://communitytokens.org", "https://communitytokens.org/a-new-page")
	if !strings.HasSuffix(general.Picture, "/any-page.png") {
		t.Errorf("a page without a picture shows %s", general.Picture)
	}
}
