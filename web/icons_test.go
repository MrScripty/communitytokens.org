package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// iconManifest is the icon library's list, compiled in and served beside the icons.
const iconManifest = "img/icons/icons.json"

// icon is one entry of the manifest. Its paths are the site's own, as a page names them.
type icon struct {
	ID           string `json:"id"`
	Group        string `json:"group"`
	Alt          string `json:"alt"`
	Source       string `json:"source"`
	Master       string `json:"master"`
	PromptSHA256 string `json:"prompt_sha256"`
}

var (
	// badgeIcons are the icons the seven badges draw (docs/design/2026-12-11-badges-design.md).
	badgeIcons = []string{"gpu-chip", "laurel", "gpu-card", "server-stack", "globe", "tools", "eow-logo"}
	// iconGroups are the design's groups for the library.
	iconGroups = map[string]bool{"mascots": true, "compute": true, "servers": true, "network": true, "contribution": true,
		"status": true, "people": true, "data": true, "tools": true, "marks": true}
	iconID = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

// loadIcons reads the manifest from the compiled-in files; ok is false when it is absent.
func loadIcons(t *testing.T) (icons []icon, ok bool) {
	t.Helper()
	body, err := fs.ReadFile(files, iconManifest)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false
	}
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&icons); err != nil {
		t.Fatalf("%s: %v", iconManifest, err)
	}
	return icons, true
}

// iconFiles are the compiled-in names the manifest lists: itself, and each icon's master, source
// and the source's WebP.
func iconFiles(t *testing.T) []string {
	t.Helper()
	icons, ok := loadIcons(t)
	if !ok {
		return nil
	}
	names := []string{iconManifest}
	for _, ic := range icons {
		src := strings.TrimPrefix(ic.Source, "/")
		names = append(names, strings.TrimPrefix(ic.Master, "/"), src, strings.TrimSuffix(src, ".png")+".webp")
	}
	return names
}

// sitePalette is the set of colours style.css names in :root.
func sitePalette(t *testing.T) map[[3]uint8]bool {
	t.Helper()
	root := regexp.MustCompile(`(?s):root\s*\{(.*?)\}`).FindStringSubmatch(read(t, "style.css"))
	if root == nil {
		t.Fatal("style.css has no :root block")
	}
	palette := map[[3]uint8]bool{}
	for _, m := range regexp.MustCompile(`--[a-z0-9-]+:\s*#([0-9a-fA-F]{6})\s*;`).FindAllStringSubmatch(root[1], -1) {
		b, err := hex.DecodeString(m[1])
		if err != nil {
			t.Fatal(err)
		}
		palette[[3]uint8{b[0], b[1], b[2]}] = true
	}
	if len(palette) < 8 {
		t.Fatalf("style.css :root names %d colours", len(palette))
	}
	return palette
}

// iconPrompts maps each icon tools/art/gen_icons.py drew to the SHA-256 of the prompt it sent:
// the icon's subject, a space, then the shared style.
func iconPrompts(t *testing.T) map[string]string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "tools", "art", "prompts.json"))
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Style string `json:"style"`
		Icons []struct {
			ID      string `json:"id"`
			Subject string `json:"subject"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatalf("tools/art/prompts.json: %v", err)
	}
	sums := map[string]string{}
	for _, ic := range p.Icons {
		if ic.Subject != "" {
			sum := sha256.Sum256([]byte(ic.Subject + " " + p.Style))
			sums[ic.ID] = hex.EncodeToString(sum[:])
		}
	}
	return sums
}

// altFaults lists what the house rules find in alt text beyond the rules for every page: an
// opening Nothing, No or Never, an "X, not Y" contrast, a name the site never carries, and words
// that repeat what the image role already says.
func altFaults(alt string) []string {
	var faults []string
	for _, re := range regexps(`^(Nothing|No|Never)\b`, `,\s*not\b`, `(?i)sigil`, `(?i)polar\s*grid`, `(?i)taito`,
		`(?i)microsoft`, `(?i)^(an? |the )?(image|picture|icon|graphic) of\b`) {
		if m := re.FindString(alt); m != "" {
			faults = append(faults, strconv.Quote(m))
		}
	}
	return faults
}

// TestIconManifest: every icon the badges draw is in img/icons/icons.json; each entry's files are
// compiled in; each master is a 24×24 8-bit RGBA PNG whose pixels are clear or opaque in a colour
// style.css names; each source is a square PNG with its WebP beside it; each alt text keeps the
// house rules; each drawn source carries the hash of the prompt that drew it; and every file in
// web/img/icons/ is in the manifest.
func TestIconManifest(t *testing.T) {
	icons, ok := loadIcons(t)
	if !ok {
		t.Fatalf("%s is not compiled in", iconManifest)
	}
	palette, prompts := sitePalette(t), iconPrompts(t)
	seen := map[string]bool{}
	for _, ic := range icons {
		if !iconID.MatchString(ic.ID) || seen[ic.ID] {
			t.Errorf("icon id %q is malformed or repeated", ic.ID)
		}
		seen[ic.ID] = true
		if !iconGroups[ic.Group] {
			t.Errorf("%s: group %q is outside the design's groups", ic.ID, ic.Group)
		}
		if strings.TrimSpace(ic.Alt) == "" {
			t.Errorf("%s: no alt text", ic.ID)
		}
		for _, fault := range slices.Concat(fileFaults(ic.Alt), readerFaults(ic.Alt), altFaults(ic.Alt)) {
			t.Errorf("%s: alt text has %s", ic.ID, fault)
		}
		if want := "/img/icons/" + ic.ID + "-24.png"; ic.Master != want {
			t.Errorf("%s: master %q, want %q", ic.ID, ic.Master, want)
		} else {
			checkMaster(t, ic.ID, strings.TrimPrefix(ic.Master, "/"), palette)
		}
		drawn := strings.HasPrefix(ic.Source, "/img/icons/")
		switch {
		case drawn && ic.Source != "/img/icons/"+ic.ID+".png":
			t.Errorf("%s: source %q, want /img/icons/%s.png", ic.ID, ic.Source, ic.ID)
		case !strings.HasPrefix(ic.Source, "/img/") || path.Ext(ic.Source) != ".png":
			t.Errorf("%s: source %q is not a PNG of the site", ic.ID, ic.Source)
		default:
			checkSource(t, ic.ID, strings.TrimPrefix(ic.Source, "/"))
		}
		switch want, ok := prompts[ic.ID]; {
		case drawn && !ok:
			t.Errorf("%s: drawn for the library, but tools/art/prompts.json has no prompt for it", ic.ID)
		case drawn && ic.PromptSHA256 != want:
			t.Errorf("%s: prompt_sha256 %q, want %q from tools/art/prompts.json", ic.ID, ic.PromptSHA256, want)
		case !drawn && ic.PromptSHA256 != "":
			t.Errorf("%s: prompt_sha256 is %q; the source is a site image no prompt drew, so it is empty", ic.ID, ic.PromptSHA256)
		}
	}
	for _, id := range badgeIcons {
		if !seen[id] {
			t.Errorf("the badges draw %s, which the manifest lacks", id)
		}
	}
	listed := map[string]bool{}
	for _, name := range iconFiles(t) {
		listed[name] = true
		if _, err := fs.Stat(files, name); err != nil {
			t.Errorf("the manifest lists %s, which is not compiled in", name)
		}
	}
	err := filepath.WalkDir(filepath.Join("img", "icons"), func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if name = filepath.ToSlash(name); !listed[name] {
			t.Errorf("%s is in web/img/icons but not in the manifest", name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// checkMaster: name is an 8-bit RGBA PNG of 24×24 whose pixels are clear or opaque, every opaque
// one in the palette, with at least one opaque.
func checkMaster(t *testing.T, id, name string, palette map[[3]uint8]bool) {
	t.Helper()
	body, err := fs.ReadFile(files, name)
	if err != nil {
		t.Errorf("%s: master %s is not compiled in", id, name)
		return
	}
	// IHDR follows the 8-byte signature and its own length and type: bit depth at 24, colour type at 25.
	if len(body) < 26 || !bytes.HasPrefix(body, []byte("\x89PNG\r\n\x1a\n")) || string(body[12:16]) != "IHDR" ||
		body[24] != 8 || body[25] != 6 {
		t.Errorf("%s: master %s is not an 8-bit RGBA PNG", id, name)
		return
	}
	img, err := png.Decode(bytes.NewReader(body))
	if err != nil {
		t.Errorf("%s: master %s: %v", id, name, err)
		return
	}
	m, ok := img.(*image.NRGBA)
	if !ok || m.Bounds() != image.Rect(0, 0, 24, 24) {
		t.Errorf("%s: master %s is %v, want 24×24", id, name, img.Bounds())
		return
	}
	opaque, strays, partial := 0, 0, 0
	for y := range 24 {
		for x := range 24 {
			c := m.NRGBAAt(x, y)
			switch {
			case c.A == 0:
			case c.A != 255:
				partial++
			case !palette[[3]uint8{c.R, c.G, c.B}]:
				strays++
				opaque++
			default:
				opaque++
			}
		}
	}
	if opaque == 0 {
		t.Errorf("%s: master %s is empty", id, name)
	}
	if partial > 0 {
		t.Errorf("%s: master %s has %d half-clear pixels; a master's pixels are clear or opaque", id, name, partial)
	}
	if strays > 0 {
		t.Errorf("%s: master %s has %d pixels in colours style.css does not name", id, name, strays)
	}
}

// checkSource: name is a square PNG of 128 to 512 pixels, and a WebP sits beside it.
func checkSource(t *testing.T, id, name string) {
	t.Helper()
	body, err := fs.ReadFile(files, name)
	if err != nil {
		t.Errorf("%s: source %s is not compiled in", id, name)
		return
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(body))
	if err != nil || cfg.Width != cfg.Height || cfg.Width < 128 || cfg.Width > 512 {
		t.Errorf("%s: source %s is %d×%d (%v), want a square of 128 to 512", id, name, cfg.Width, cfg.Height, err)
	}
	webp := strings.TrimSuffix(name, ".png") + ".webp"
	w, err := fs.ReadFile(files, webp)
	if err != nil || len(w) < 12 || string(w[:4]) != "RIFF" || string(w[8:12]) != "WEBP" {
		t.Errorf("%s: %s is missing or not a WebP", id, webp)
	}
}

// TestAltFaults: the alt text rules fire on each fault they name, and pass plain alt text.
func TestAltFaults(t *testing.T) {
	for alt, want := range map[string]int{
		"Pixel globe with a grid of lines":   0,
		"Economy of Wisdom Foundation logo":  0,
		"Pixel globe — blue":                 1,
		"A really big chip":                  1,
		"Never a coin":                       2,
		"A chip, not a card":                 1,
		"The Sigil.bot mark":                 1,
		"Image of a globe":                   1,
		"A globe in the center, in color":    2,
		"Pixel PolarGrid server in Windows":  2,
		"Pixel invader in the Taito style":   1,
		"Microsoft logo":                     1,
		"No wires on the graphics card here": 1,
	} {
		faults := slices.Concat(fileFaults(alt), readerFaults(alt), altFaults(alt))
		if len(faults) != want {
			t.Errorf("%q: faults %q, want %d", alt, faults, want)
		}
	}
}
