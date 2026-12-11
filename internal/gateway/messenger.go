package gateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/past5/communitytokens.org/internal/proto"
)

// The Public AI Messenger. A box host serves the messenger page at / and its files under /_/
// (from Chat), and the box's status at /_/status; the apex serves the same page at /messenger
// and its files under /_/. Only GET and HEAD reach it: every other method and path on a box host
// keeps the Proxy's answer, /v1/* included.

// boxPageCSP is the policy on a box host's messenger: everything from the box host itself. The
// page calls only its own host (/v1/* with the consumer's key, and /_/status), and it submits no
// form, so a page whose script failed cannot send a typed key or message anywhere.
const boxPageCSP = "default-src 'self'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; " +
	"connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// isMessengerPath reports whether a box host's request is the messenger's: GET or HEAD of / or
// of anything under /_/.
func isMessengerPath(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	return r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/_/")
}

// boxPage serves the messenger on a box host: the page and its files from Chat, and /_/status.
// A name that is not an enrolled box gets the Proxy's "unknown box".
func (g *Gateway) boxPage(w http.ResponseWriter, r *http.Request) {
	hd := w.Header()
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", boxPageCSP)
	hd.Set("X-Frame-Options", "DENY")
	hd.Set("Referrer-Policy", "no-referrer")
	name := g.proxy.boxName(r)
	if name == "" {
		writeError(w, http.StatusNotFound, "unknown box")
		return
	}
	b, err := g.st.GetBox(name)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "unknown box")
		return
	}
	if err != nil {
		internalError(w, "box "+name, err)
		return
	}
	if r.URL.Path != "/_/status" {
		g.Chat.ServeHTTP(w, r)
		return
	}
	v := boxStatusView{Name: b.Name, DisplayName: b.DisplayName, Status: "offline", Slots: g.hub.Slots,
		InFlight: g.hub.running(b.Name), Queue: g.hub.Queue(b.Name)}
	models := g.hub.models(b.Name)
	if g.hub.Online(b.Name) && !b.Disabled {
		v.Status = "online"
	}
	if models == nil && b.CardJSON != "" { // offline since the gateway started: the card saved at the last hello
		var c proto.Card
		if err := json.Unmarshal([]byte(b.CardJSON), &c); err != nil {
			log.Printf("box %s: card: %v", b.Name, err)
		}
		models = c.Models
	}
	v.Models = modelsOf(models)
	hd.Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, v)
}

// boxStatusView is /_/status: the figures of the box's card that the messenger's status bar and
// model list read, so the page needs no call to another host. Public, like the card.
type boxStatusView struct {
	Name        string      `json:"name"`
	DisplayName string      `json:"display_name"` // declared by the producer
	Status      string      `json:"status"`       // online or offline
	Slots       int         `json:"slots"`
	InFlight    int         `json:"in_flight"`
	Queue       int         `json:"queue"`
	Models      []modelView `json:"models"`
}

// messenger serves the messenger on the apex: the page at /messenger and its files under /_/,
// with the site's headers and no framing.
func (g *Gateway) messenger(w http.ResponseWriter, r *http.Request) {
	if g.Chat == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Frame-Options", "DENY")
	g.Chat.ServeHTTP(w, r)
}
