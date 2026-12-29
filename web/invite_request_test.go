package web

import (
	"net/url"
	"strings"
	"testing"
)

// TestInviteRequestLink: the share window offers a mailto link to ask for an invite code, the same in three
// places: a button on the closed door, a button in the first step, and a link beside the field. The subject and the body are percent-encoded (spaces as %20, line breaks as %0D%0A), and
// the body is a template of five labels for the sender to fill in.
func TestInviteRequestLink(t *testing.T) {
	root := parsePage(t, "index.html", read(t, "index.html"))
	shares := root.find(func(n *node) bool { return n.attr["id"] == "share-your-computer" })
	if len(shares) != 1 {
		t.Fatalf("index.html has %d share windows, want 1", len(shares))
	}
	links := shares[0].find(func(n *node) bool {
		return n.tag == "a" && strings.HasPrefix(n.attr["href"], "mailto:")
	})
	if len(links) != 3 {
		t.Fatalf("the share window has %d mailto links, want 3", len(links))
	}
	for _, l := range links[1:] {
		if got := strings.TrimSpace(l.textContent()); got != "Request an invite code" || l.attr["href"] != links[0].attr["href"] {
			t.Errorf("a further link reads %q and leads to %q", got, l.attr["href"])
		}
	}
	if !links[1].is("btn") || links[2].parent.attr["id"] != "invite-hint" {
		t.Error("the first step lacks its button, or the hint of the field its link")
	}
	a := links[0]
	href := a.attr["href"]
	const prefix = "mailto:compute@communitytokens.org?subject=Community%20Tokens%20invite%20request"
	if !strings.HasPrefix(href, prefix) {
		t.Errorf("href %q does not start with %q", href, prefix)
	}
	if !a.is("btn") {
		t.Errorf("the link has class %q, want the button's", a.attr["class"])
	}
	if got := strings.Join(strings.Fields(a.textContent()), " "); got != "Request an invite code" {
		t.Errorf("the link reads %q", got)
	}
	if strings.Contains(href, "+") || strings.Contains(href, " ") {
		t.Errorf("href %q has an unencoded space", href)
	}
	_, query, _ := strings.Cut(href, "?")
	var body string
	for _, kv := range strings.Split(query, "&") {
		if v, ok := strings.CutPrefix(kv, "body="); ok {
			body = v
		}
	}
	if body == "" {
		t.Fatalf("href %q has no body", href)
	}
	if strings.Contains(body, "\n") || !strings.Contains(body, "%0D%0A") {
		t.Errorf("body %q must separate lines with %%0D%%0A", body)
	}
	decoded, err := url.PathUnescape(body)
	if err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"Name:", "Computer and memory:", "Model I plan to share:", "Box name I would like:", "Where did you hear of us?:"} {
		if !strings.Contains(decoded, label) {
			t.Errorf("body %q lacks the label %q", decoded, label)
		}
	}
	if lines := strings.Split(decoded, "\r\n"); len(lines) < 5 {
		t.Errorf("body has %d lines, want one per label", len(lines))
	}
	// The share window's script adds "Invited by" at the body's end, so the last label closes its line.
	if !strings.HasSuffix(href, "&body="+body) || !strings.HasSuffix(decoded, "\r\nWhere did you hear of us?:\r\n") {
		t.Errorf("body %q must stand last in the link and end with the last label's line", decoded)
	}
}
