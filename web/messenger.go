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

// The Public AI Messenger: messenger.html, its script and stylesheet, the mascot avatars and
// Pixelify Sans with its licence.
//
//go:embed chat/messenger.html chat/messenger.js chat/messenger.css chat/img/*.png chat/fonts/*.ttf chat/fonts/*.txt
var chatFiles embed.FS

var chatTypes = map[string]string{
	".html": "text/html; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".png":  "image/png",
	".ttf":  "font/ttf",
	".txt":  "text/plain; charset=utf-8",
}

// Chat serves the messenger: the page at / (a box host's address) and /messenger (on the site),
// and each other file at /_/<name>. Every other path is 404. The gateway decides which hosts and
// paths reach it. Each file carries an ETag, so a reload revalidates without downloading again.
func Chat() http.Handler {
	byPath := map[string]file{}
	err := fs.WalkDir(chatFiles, "chat", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(chatFiles, name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		f := file{body: body, ctype: chatTypes[path.Ext(name)], etag: `"` + hex.EncodeToString(sum[:16]) + `"`, cache: "no-cache"}
		rel := strings.TrimPrefix(name, "chat/")
		if strings.HasPrefix(rel, "fonts/") || strings.HasPrefix(rel, "img/") {
			f.cache = "public, max-age=86400"
		}
		if rel == "messenger.html" {
			byPath["/"] = f
			byPath["/messenger"] = f
			return nil
		}
		byPath["/_/"+rel] = f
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
