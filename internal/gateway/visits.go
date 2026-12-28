package gateway

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"regexp"
	"time"

	"github.com/past5/communitytokens.org/web"
)

// Google Analytics counts the visits to a gateway's pages while its steward has given a Measurement ID, by
// admin analytics-id (ADR 0087). The setting is empty at first, and then no page names the script, /_/visit
// answers 404 and nothing goes to Google.

// analyticsID is a Measurement ID of a web stream of Google Analytics 4: G- and ten capitals or digits, with
// room for a shorter or a longer one.
var analyticsID = regexp.MustCompile(`^G-[A-Z0-9]{6,14}$`)

func checkAnalyticsID(id string) error {
	if !analyticsID.MatchString(id) {
		return errors.New("analytics-id takes the Measurement ID of a web stream, G-XXXXXXXXXX with capitals and digits, or off")
	}
	return nil
}

// analyticsIDNow is the ID to count under, and "" on a gateway that counts nothing: the setting is unset,
// unreadable or no ID. It reads the database at most once in capTTL.
func (g *Gateway) analyticsIDNow(ctx context.Context) string {
	g.visitsMu.Lock()
	defer g.visitsMu.Unlock()
	now := g.now()
	if age := now.Sub(g.visitsAt); g.visitsAt.IsZero() || age < 0 || age >= capTTL {
		v, err := g.st.Setting(ctx, settingAnalyticsID)
		if err != nil {
			log.Printf("analytics_id setting: %v", err)
		}
		if err != nil || checkAnalyticsID(v) != nil {
			v = ""
		}
		g.visitsID, g.visitsAt = v, now
	}
	return g.visitsID
}

// counting is r with word of whether its page counts the visit.
func (g *Gateway) counting(r *http.Request) *http.Request {
	if g.analyticsIDNow(context.WithoutCancel(r.Context())) == "" {
		return r
	}
	return web.Counting(r)
}

// visitFrame serves the document that holds Google's script, on the site and at a box's own address, since
// a page there loads from its own host alone. Its policy takes the place of the page's.
func (g *Gateway) visitFrame(w http.ResponseWriter, r *http.Request) {
	id := g.analyticsIDNow(context.WithoutCancel(r.Context()))
	if id == "" {
		http.NotFound(w, r)
		return
	}
	page, policy := web.VisitFrame(id)
	hd := w.Header()
	hd.Del("X-Frame-Options") // a page of the same host frames it, as frame-ancestors says
	hd.Set("Content-Security-Policy", policy)
	hd.Set("Cross-Origin-Embedder-Policy", "credentialless") // requests to Google go without its cookies
	hd.Set("Content-Type", "text/html; charset=utf-8")
	hd.Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(page))
}
