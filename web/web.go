// Package web is the communitytokens.org landing page, dashboard and donation page, embedded in the gateway:
// index.html, dashboard.html, donate.html, their scripts and stylesheet, the pixel art, and the self-hosted
// fonts with their licences. window-buttons.js, which wires every window's title-bar buttons, is
// served here and by the messenger (Chat).
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed index.html dashboard.html donate.html common.js app.js dashboard.js donate.js window-buttons.js style.css fonts/*.ttf fonts/*.txt img/*.png img/*.webp img/*.svg img/donate/*.png img/donate/*.webp
var files embed.FS

var types = map[string]string{
	".html": "text/html; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".svg":  "image/svg+xml",
	".ttf":  "font/ttf",
	".png":  "image/png",
	".webp": "image/webp",
	".txt":  "text/plain; charset=utf-8",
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

// Handler serves the landing page at /, the dashboard at /dashboard, the donation page at /donate, and each other embedded file
// at its own path; every other path is 404.
// Each file carries an ETag, so a reload revalidates without downloading again.
func Handler() http.Handler {
	byPath := map[string]file{}
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		f := newFile(body, types[path.Ext(name)])
		if strings.HasPrefix(name, "fonts/") {
			f.cache = "public, max-age=86400"
		}
		switch name {
		case "index.html":
			name = ""
		case "dashboard.html":
			name = "dashboard"
		case "donate.html":
			name = "donate"
		}
		byPath["/"+name] = f
		return nil
	})
	if err != nil {
		panic(err) // the files are compiled in; a failure here is a build error
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, ok := byPath[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h := w.Header()
		h.Set("Content-Type", f.ctype)
		h.Set("ETag", f.etag)
		h.Set("Cache-Control", f.cache)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.body))
	})
}
