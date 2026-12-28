// Package web is the communitytokens.org landing page, dashboard, badges page, leaderboard and donation page,
// embedded in the gateway: index.html, dashboard.html, badges.html, leaderboard.html, donate.html, their scripts and
// stylesheet, the pixel art, the icon library in img/icons with its manifest icons.json, the 88×31
// badges in img/badges that tools/cmd/badges composes, the partner logos in img/partners (ADR 0027),
// the pictures that a shared link shows in img/preview (preview.go, ADR 0080),
// the pictures of our own games and apps in img/showcase, which entries.json lists (entries.go), with
// the shop that they stand in,
// and the self-hosted fonts with their licences. window-buttons.js, which wires every window's
// title-bar buttons, presence.js, which says that a box's owner is here, and visits.js, which counts a
// visit (visits.go), are served here and by the messenger (Chat).
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
)

//go:embed index.html dashboard.html badges.html donate.html leaderboard.html hero.html browser-node.html security.html common.js app.js dashboard.js badges.js donate.js leaderboard.js showcase-shared.js showcase.js showcase-lights.js showcase-city.js showcase-add.js entry.js hero.js network-map.js own-box.js presence.js visits.js browser-node.js browser-node-worker.js security.js vendor/web-llm.js vendor/LICENSE-web-llm.txt vendor/LICENSE-loglevel.txt vendor/NOTICE-tvm.txt window-buttons.js style.css showcase.css showcase-add.css entry.css fonts/*.ttf fonts/*.txt img/*.png img/*.webp img/*.svg img/donate/*.png img/donate/*.webp img/partners/*.png img/partners/*.webp img/preview/*.png img/icons/* img/badges/*.png img/badges/art/*.png img/badges/art/*.webp img/showcase/*.webp img/showcase/*.png img/showcase/*.svg
var files embed.FS

var heroBoxPathRE = regexp.MustCompile(`^/hero/([a-z0-9]([a-z0-9-]*[a-z0-9])?)$`)

func isHeroBoxPath(p string) bool {
	m := heroBoxPathRE.FindStringSubmatch(p)
	return len(m) >= 2 && len(m[1]) >= 3 && len(m[1]) <= 32
}

// badgeCache lets a browser keep a badge image for a week. Producers embed the badges on their
// own sites, so each view need not reach the gateway; the URLs carry no version, so a corrected
// badge reaches every page within the week.
const badgeCache = "public, max-age=604800"

var types = map[string]string{
	".html": "text/html; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".svg":  "image/svg+xml",
	".ttf":  "font/ttf",
	".png":  "image/png",
	".webp": "image/webp",
	".txt":  "text/plain; charset=utf-8",
	".json": "application/json",
}

type file struct {
	body  []byte
	ctype string
	etag  string
	cache string
}

// newFile is a file to serve, with its ETag and revalidated on every load.
func newFile(body []byte, ctype string) file {
	sum := sha256.Sum256(body)
	return file{body: body, ctype: ctype, etag: `"` + hex.EncodeToString(sum[:16]) + `"`, cache: "no-cache"}
}

// pagePath is where the site serves the page in an embedded file: index.html at / and badges.html at
// /badges.
func pagePath(file string) string {
	if file == "index.html" {
		return "/"
	}
	return "/" + strings.TrimSuffix(file, ".html")
}

// Handler serves the landing page at /, the dashboard at /dashboard, the badges page at /badges, the leaderboard at /leaderboard,
// the donation page at /donate, the showcase and the colours of its boxes, written from entries.json, at
// /showcase and /entries.css, and each other embedded file at its own path; every other path is 404.
// Each page carries the tags of its preview, under the address that At or As gave the request. Each
// file carries an ETag, so a reload revalidates without downloading again.
func Handler() http.Handler {
	byPath, pages := map[string]file{}, map[string]file{}
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		f := newFile(body, types[path.Ext(name)])
		switch {
		case strings.HasPrefix(name, "fonts/"):
			f.cache = "public, max-age=86400"
		case strings.HasPrefix(name, "vendor/"):
			f.cache = badgeCache
		case strings.HasPrefix(name, "img/badges/") && !strings.HasPrefix(name, "img/badges/art/"):
			f.cache = badgeCache
		}
		if path.Ext(name) == ".html" {
			pages[pagePath(name)] = f
			return nil
		}
		byPath["/"+name] = f
		return nil
	})
	if err != nil {
		panic(err) // the files are compiled in; a failure here is a build error
	}
	pages["/showcase"] = newFile(showcasePage(Entries(), Add{}), types[".html"])
	byPath["/entries.css"] = newFile(entrySheet(), types[".css"])
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path
		if isHeroBoxPath(name) {
			name = "/hero"
		}
		f, ok := byPath[name]
		page, isPage := pages[name]
		if !ok && !isPage {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if isPage {
			f = withPreview(r, page, name)
		}
		h := w.Header()
		h.Set("Content-Type", f.ctype)
		h.Set("ETag", f.etag)
		h.Set("Cache-Control", f.cache)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.body))
	})
}
