package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image/png"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// TestPartnerLogo: the landing page's footer shows the BC + AI Ecosystem Association's logo after
// the Foundation's, names the partnership with a link to bc-ai.ca, and serves the logo from the
// site as a WebP and a PNG (ADR 0027). The files are the press kit's colour logo scaled to 180 px,
// so its navy ground, mint letters and lime plus keep their colours.
func TestPartnerLogo(t *testing.T) {
	html := squash(read(t, "index.html"))
	start, end := strings.Index(html, "<footer"), strings.Index(html, "</footer>")
	if start < 0 || end < start {
		t.Fatal("index.html has no footer")
	}
	foot := html[start:end]
	for _, want := range []string{
		`<source type="image/webp" srcset="/img/partners/bcai-logo.webp">`,
		`<img class="partner-logo" src="/img/partners/bcai-logo.png" width="180" height="180" alt="BC + AI Ecosystem Association logo" loading="lazy">`,
		// The name keeps "BC + AI" on one line, so a narrow column breaks after it.
		`In partnership with the <a href="https://bc-ai.ca/" target="_blank" rel="noopener noreferrer"><span class="nowrap">BC + AI</span> Ecosystem Association</a>`,
		// The line after the licences says whose the logo is (BC + AI's terms ask for attribution).
		`Artwork under <a href="https://creativecommons.org/licenses/by-nc-nd/4.0/">CC BY-NC-ND 4.0</a></p> <p>Partner logos belong to their owners</p>`,
	} {
		if !strings.Contains(foot, want) {
			t.Errorf("index.html's footer lacks %q", want)
		}
	}
	if eow, partner := strings.Index(foot, "/img/economyofwisdom-logo.png"), strings.Index(foot, "/img/partners/bcai-logo.png"); eow < 0 || partner < eow {
		t.Errorf("the Foundation's logo should lead the partner's: at %d and %d", eow, partner)
	}

	h := Handler()
	body := map[string][]byte{}
	for p, ct := range map[string]string{"/img/partners/bcai-logo.png": "image/png", "/img/partners/bcai-logo.webp": "image/webp"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", p, nil))
		if rec.Code != 200 || rec.Header().Get("Content-Type") != ct {
			t.Errorf("%s: %d %q", p, rec.Code, rec.Header().Get("Content-Type"))
			continue
		}
		if n := rec.Body.Len(); n > 64*1024 {
			t.Errorf("%s is %d bytes, want under 64 KB", p, n)
		}
		body[p] = rec.Body.Bytes()
	}
	if w := body["/img/partners/bcai-logo.webp"]; w != nil && (len(w) < 12 || string(w[:4]) != "RIFF" || string(w[8:12]) != "WEBP") {
		t.Error("/img/partners/bcai-logo.webp is not a WebP")
	}
	// ADR 0027's commands make the two files byte for byte, so each is pinned: a browser shows the
	// WebP, which the colour checks below cannot decode.
	for p, want := range map[string]string{
		"/img/partners/bcai-logo.png":  "26f03ca8be42e7814d90924a4d1e71cf9a98b30c3ef5b9e23996e54a1181719c",
		"/img/partners/bcai-logo.webp": "113524dc4e6e156562ab7b5aa5a9cb69c58bce81b1363d5ff094401cdd10f672",
	} {
		if b := body[p]; b != nil {
			if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != want {
				t.Errorf("%s has SHA-256 %x, want %s (ADR 0027)", p, sum, want)
			}
		}
	}
	if b := body["/img/partners/bcai-logo.png"]; b != nil {
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("bcai-logo.png: %v", err)
		}
		if r := img.Bounds(); r.Dx() != 180 || r.Dy() != 180 {
			t.Errorf("bcai-logo.png is %dx%d, want 180x180", r.Dx(), r.Dy())
		}
		// The press kit's colours: the navy ground at a corner, the mint stem of the B and the
		// lime plus. Another file, the white-on-black one or a recoloured one, misses them.
		for _, p := range []struct {
			name string
			x, y int
			want [3]int
		}{
			{"navy ground", 2, 2, [3]int{19, 30, 48}},
			{"mint B", 16, 80, [3]int{195, 230, 206}},
			{"lime plus", 96, 78, [3]int{218, 241, 65}},
		} {
			r, g, b, _ := img.At(p.x, p.y).RGBA()
			got := [3]int{int(r >> 8), int(g >> 8), int(b >> 8)}
			for i := range got {
				if d := got[i] - p.want[i]; d < -6 || d > 6 {
					t.Errorf("bcai-logo.png %s at (%d,%d) is %v, want %v", p.name, p.x, p.y, got, p.want)
					break
				}
			}
		}
	}

	// The logo is no pixel art: the browser scales it smoothly, at the Foundation logo's width.
	home := read(t, "home.css")
	if !regexp.MustCompile(`(?m)^\.road \.partner-logo \{\s*image-rendering: auto;\s*\}`).MatchString(home) {
		t.Error("home.css does not scale the partner's logo smoothly")
	}
	if !regexp.MustCompile(`(?m)^\.road img \{\s*width: 64px;\s*height: 64px;`).MatchString(read(t, "showcase.css")) {
		t.Error("showcase.css does not give the logos in the foot one size")
	}
	if !regexp.MustCompile(`(?m)^\.nowrap \{\s*white-space: nowrap;\s*\}`).MatchString(home) {
		t.Error("home.css has no .nowrap rule")
	}
}
