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
	// The pages and the other images still revalidate on each load.
	for _, p := range []string{"/", "/dashboard", "/badges", "/badges.js", "/img/icons/globe-24.png", "/img/hero.png"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", p, nil))
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("%s: Cache-Control %q, want no-cache", p, got)
		}
	}
}
