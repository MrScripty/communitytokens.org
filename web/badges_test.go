package web

import (
	"bytes"
	"image"
	"image/png"
	"net/http/httptest"
	"testing"

	"github.com/past5/communitytokens.org/internal/badges"
)

// badgeScales are the files of one badge, by suffix, and the size of each.
var badgeScales = []struct {
	suffix string
	size   image.Point
}{{"", image.Pt(88, 31)}, {"@2x", image.Pt(176, 62)}, {"@4x", image.Pt(352, 124)}}

// badgeFiles are the compiled-in names of every badge's images, as the badge manifest lists them.
func badgeFiles() []string {
	var names []string
	for _, b := range badges.All() {
		for _, s := range badgeScales {
			names = append(names, "img/badges/"+b.ID+s.suffix+".png")
		}
	}
	return names
}

// TestBadgeImages: every badge in the manifest has its 88x31 image and the 2x and 4x beside it,
// compiled in and served as PNGs with a week's caching, so a producer's own site can embed one.
func TestBadgeImages(t *testing.T) {
	h := Handler()
	all := badges.All()
	if len(all) == 0 {
		t.Fatal("the badge manifest is empty")
	}
	for _, b := range all {
		for _, s := range badgeScales {
			p := "/img/badges/" + b.ID + s.suffix + ".png"
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", p, nil))
			if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" {
				t.Errorf("%s: %d %q", p, rec.Code, rec.Header().Get("Content-Type"))
				continue
			}
			if got := rec.Header().Get("Cache-Control"); got != "public, max-age=604800" {
				t.Errorf("%s: Cache-Control %q, want public, max-age=604800", p, got)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(rec.Body.Bytes()))
			if err != nil {
				t.Errorf("%s: %v", p, err)
				continue
			}
			if got := image.Pt(cfg.Width, cfg.Height); got != s.size {
				t.Errorf("%s is %v, want %v", p, got, s.size)
			}
		}
	}
	// The pages, sheets and scripts revalidate on each load. A page has dozens of pictures, so a browser that comes
	// back within a day asks for none of them.
	for p, want := range map[string]string{"/": "no-cache", "/dashboard": "no-cache", "/badges": "no-cache", "/badges.js": "no-cache", "/frame.css": "no-cache",
		"/img/icons/globe-24.png": "public, max-age=86400", "/img/hall.png": "public, max-age=86400", "/img/showcase/cast-frog.webp": "public, max-age=86400"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", p, nil))
		if got := rec.Header().Get("Cache-Control"); got != want {
			t.Errorf("%s: Cache-Control %q, want %q", p, got, want)
		}
	}
}

// artFiles are the pictures of the Foundation badges' artwork: the emblem that heads their group
// at 120×130 (it belongs to no badge), and each badge's picture and shield as the manifest sizes
// them.
func artPictures() []badges.Picture {
	out := []badges.Picture{{Name: "eow-emblem", Width: 120, Height: 130}}
	for _, b := range badges.All() {
		for _, p := range []*badges.Picture{b.Picture, b.Shield} {
			if p != nil {
				out = append(out, *p)
			}
		}
	}
	return out
}

// TestBadgeArt: each picture is compiled in and served as a PNG and as a WebP at 1x and 2x, the PNGs
// at the size the manifest gives and twice it, each file under 300 KB, and kept for a day
// where the badge images keep for a week.
func TestBadgeArt(t *testing.T) {
	h := Handler()
	pics := artPictures()
	if len(pics) != 4 {
		t.Fatalf("%d pictures, want the emblem, the Member banner, the Founder shield and its small one", len(pics))
	}
	for _, p := range pics {
		for _, f := range []struct {
			suffix, ext, ctype string
			k                  int
		}{{"", "png", "image/png", 1}, {"@2x", "png", "image/png", 2}, {"", "webp", "image/webp", 1}, {"@2x", "webp", "image/webp", 2}} {
			name := "/img/badges/art/" + p.Name + f.suffix + "." + f.ext
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", name, nil))
			if rec.Code != 200 || rec.Header().Get("Content-Type") != f.ctype {
				t.Errorf("%s: %d %q", name, rec.Code, rec.Header().Get("Content-Type"))
				continue
			}
			if got := rec.Header().Get("Cache-Control"); got != "public, max-age=86400" {
				t.Errorf("%s: Cache-Control %q, want a day", name, got)
			}
			if rec.Body.Len() > 300_000 {
				t.Errorf("%s is %d bytes, over 300 KB", name, rec.Body.Len())
			}
			if f.ext == "png" {
				cfg, err := png.DecodeConfig(bytes.NewReader(rec.Body.Bytes()))
				if err != nil || cfg.Width != f.k*p.Width || cfg.Height != f.k*p.Height {
					t.Errorf("%s is %dx%d (%v), want %dx%d", name, cfg.Width, cfg.Height, err, f.k*p.Width, f.k*p.Height)
				}
			}
		}
	}
}
