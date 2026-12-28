package gateway

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"time"

	"github.com/past5/communitytokens.org/web"
)

// showcaseEntry serves the page of one of our games or apps. The gateway writes its head, so a link
// to it shows the game's title and picture wherever it is shared, under this gateway's own address.
func (g *Gateway) showcaseEntry(w http.ResponseWriter, r *http.Request) {
	e, ok := web.EntryNamed(r.PathValue("name"))
	if !ok || g.Site == nil {
		http.NotFound(w, r)
		return
	}
	page := web.EntryPage(e.Head(g.baseURL()))
	sum := sha256.Sum256(page)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("ETag", `"`+hex.EncodeToString(sum[:16])+`"`)
	h.Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(page))
}
