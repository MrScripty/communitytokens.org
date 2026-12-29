package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/past5/communitytokens.org/web"
)

// What search engines read before the pages (ADR 0092): robots.txt keeps them off what is for programs, and
// sitemap.xml names every page of the site under this gateway's own address, as the previews do.

// shownTTL is how long the list of computers lasts. Whoever is taken off the front page leaves it that soon.
const shownTTL = time.Minute

// shownBox is a computer that the front page shows, and when its Hero Profile last gained a badge.
type shownBox struct {
	name  string
	badge time.Time // zero for one without a badge
}

type shownBoxes struct {
	mu    sync.Mutex
	at    time.Time // of the last read, zero before the first
	list  []shownBox
	err   error
	reads int // for tests
}

// boxesShown are the computers that a page may point to: enrolled, no test, neither disabled nor taken off the
// front page (ADR 0083). It reads them once in shownTTL, and after a fault again once statsTTL has passed.
func (g *Gateway) boxesShown(ctx context.Context) ([]shownBox, error) {
	s := &g.shown
	s.mu.Lock()
	defer s.mu.Unlock()
	now, lasts := g.now(), shownTTL
	if s.err != nil {
		lasts = statsTTL
	}
	if s.at.IsZero() || now.Before(s.at) || now.Sub(s.at) >= lasts {
		s.list, s.err = g.readShown(ctx)
		if s.at, s.reads = now, s.reads+1; s.err != nil {
			g.hub.logf("sitemap: the computers cannot be read: %v", s.err)
		}
	}
	return s.list, s.err
}

func (g *Gateway) readShown(ctx context.Context) ([]shownBox, error) {
	boxes, err := g.st.ListBoxes(ctx)
	if err != nil {
		return nil, err
	}
	awards, err := g.st.AwardsAll(ctx)
	if err != nil {
		return nil, err
	}
	var list []shownBox
	for _, b := range boxes {
		if b.Disabled || b.FeatureOff || isTest(b.Name) {
			continue
		}
		one := shownBox{name: b.Name}
		for _, held := range badgeViews(b.Name, awards[b.Name]) {
			if held.AwardedAt.After(one.badge) {
				one.badge = held.AwardedAt
			}
		}
		list = append(list, one)
	}
	return list, nil
}

// closed are the paths that robots stay off. They are for programs: calls, connections, downloads, and the files of
// the messenger, where the count of visits stands as well. opened are the parts of them that a page needs to draw
// itself: a Hero Profile that a robot reads without them says that the gateway is away. A robot goes by the longest
// rule that fits.
var (
	closed = []string{"/api/", "/v1/", "/mcp", "/_/", "/agent/", "/exec/", "/dl/"}
	opened = []string{"/_/img/", "/_/messenger.css", "/_/messenger.js", "/api/activity", "/api/badges", "/api/banter", "/api/boxes", "/api/browser-nodes",
		"/api/constellation", "/api/heroes", "/api/leaderboard", "/api/ledger", "/api/showcase", "/api/site", "/api/stats", "/api/stickers", "/api/vouches"}
)

func (g *Gateway) robots(w http.ResponseWriter, r *http.Request) {
	if g.Site == nil {
		http.NotFound(w, r)
		return
	}
	serveKept(w, r, "text/plain; charset=utf-8", "public, max-age=3600",
		[]byte("User-agent: *\nAllow: "+strings.Join(opened, "\nAllow: ")+"\nDisallow: "+strings.Join(closed, "\nDisallow: ")+"\n\nSitemap: "+g.baseURL()+"/sitemap.xml\n"))
}

type siteURL struct {
	Loc  string `xml:"loc"`
	Date string `xml:"lastmod,omitempty"`
}

// sitemap lists the pages of the table of previews, our games, the live ones of makers, and the Hero Profiles.
// A date stands where the store has one: the day an entry was approved, and that of a computer's newest badge.
func (g *Gateway) sitemap(w http.ResponseWriter, r *http.Request) {
	if g.Site == nil {
		http.NotFound(w, r)
		return
	}
	site := g.baseURL()
	doc := struct {
		XMLName xml.Name  `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
		URLs    []siteURL `xml:"url"`
	}{}
	add := func(path string, changed time.Time) {
		u := siteURL{Loc: site + path}
		if !changed.IsZero() {
			u.Date = changed.UTC().Format(time.DateOnly)
		}
		doc.URLs = append(doc.URLs, u)
	}
	for _, p := range web.Previews() {
		if p.Path != "" {
			add(p.Path, time.Time{})
		}
	}
	for _, e := range web.Entries() {
		add("/showcase/"+e.Name, time.Time{})
	}
	ctx := context.WithoutCancel(r.Context())
	boxes, err := g.boxesShown(ctx)
	if err == nil && g.ShowcaseEntries {
		live, broken := g.liveEntries(ctx)
		if err = broken; err != nil {
			g.hub.logf("sitemap: the entries of makers cannot be read: %v", err)
		}
		for _, e := range live {
			add("/showcase/"+e.Name, e.DecidedAt)
		}
	}
	for _, b := range boxes {
		add("/hero/"+b.name, b.badge)
	}
	var body []byte
	if err == nil {
		body, err = xml.MarshalIndent(doc, "", " ")
	}
	if err != nil { // a shorter list would say that the other pages are gone
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Retry-After", "60")
		http.Error(w, "the sitemap cannot be written now", http.StatusServiceUnavailable)
		return
	}
	serveKept(w, r, "application/xml; charset=utf-8", "public, max-age=600", append([]byte(xml.Header), append(body, '\n')...))
}

// serveKept answers with a file that whoever reads it may keep for as long as cache says.
func serveKept(w http.ResponseWriter, r *http.Request, ctype, cache string, body []byte) {
	sum := sha256.Sum256(body)
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Cache-Control", cache)
	h.Set("ETag", `"`+hex.EncodeToString(sum[:16])+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}
