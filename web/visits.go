package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed" // the frame's script
	"encoding/base64"
	"fmt"
	"net/http"
)

// How many people come to the site, counted by Google Analytics for a gateway whose steward gave it an ID
// (ADR 0087). Google's script runs in a document of its own, VisitFrame, which visits.js loads into every
// page as a hidden frame. No page of ours runs a script of another company, and its policy stays as it is.

//go:embed visits-frame.js
var visitFrameScript string

// visitsTag stands right below a page's title, before every script that takes the fragment out of the
// address.
const visitsTag = `<script src="/_/visits.js" defer></script>` + "\n"

type countingKey struct{}

// Counting is r on a gateway that counts visits.
func Counting(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), countingKey{}, true))
}

// WithVisits is a page for r with the script that counts the visit, on a gateway that counts them.
func WithVisits(r *http.Request, page []byte) []byte {
	if on, _ := r.Context().Value(countingKey{}).(bool); !on {
		return page
	}
	return tagged(page, visitsTag)
}

// VisitFrame is the document of that frame for a Google Analytics Measurement ID, which the gateway has
// checked, and its Content-Security-Policy. The sandbox without allow-same-origin gives the document an
// origin that nobody shares, so whatever runs in it reaches neither the page around it nor a cookie. The
// hosts are those that Google names for Analytics without its features for advertisers, narrowed from all of
// google.com to its Analytics hosts:
// https://developers.google.com/tag-platform/security/guides/csp
func VisitFrame(id string) (page []byte, policy string) {
	sum := sha256.Sum256([]byte(visitFrameScript))
	policy = "default-src 'none'; script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "' https://www.googletagmanager.com; " +
		"connect-src https://www.googletagmanager.com https://*.google-analytics.com https://analytics.google.com https://*.analytics.google.com; " +
		"img-src https://www.googletagmanager.com https://*.google-analytics.com; " +
		"frame-ancestors 'self'; base-uri 'none'; form-action 'none'; sandbox allow-scripts"
	var b bytes.Buffer
	_, _ = fmt.Fprintf(&b, "<!DOCTYPE html>\n<html lang=\"en-CA\" data-id=\"%s\">\n<head>\n<meta charset=\"utf-8\">\n<title>Visit count</title>\n<script>%s</script>\n</head>\n<body></body>\n</html>\n", id, visitFrameScript)
	return b.Bytes(), policy
}
