package web

import (
	"net/url"
	"strings"
	"testing"
)

// TestInviteRequestLink: the share window offers a button-styled mailto link to ask for an invite
// code. The subject and the body are percent-encoded (spaces as %20, line breaks as %0D%0A), and
// the body is a template of four labels for the sender to fill in.
func TestInviteRequestLink(t *testing.T) {
	root := parsePage(t, "index.html", read(t, "index.html"))
	shares := root.find(func(n *node) bool { return n.attr["id"] == "share-your-computer" })
	if len(shares) != 1 {
		t.Fatalf("index.html has %d share windows, want 1", len(shares))
	}
	links := shares[0].find(func(n *node) bool {
		return n.tag == "a" && strings.HasPrefix(n.attr["href"], "mailto:")
	})
	if len(links) != 1 {
		t.Fatalf("the share window has %d mailto links, want 1", len(links))
	}
	a := links[0]
	href := a.attr["href"]
	const prefix = "mailto:sev@economyofwisdom.com?subject=Community%20Tokens%20invite%20request"
	if !strings.HasPrefix(href, prefix) {
		t.Errorf("href %q does not start with %q", href, prefix)
	}
	if !a.is("button") {
		t.Errorf("the link has class %q, want the button class", a.attr["class"])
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
	for _, label := range []string{"Name:", "Computer and memory:", "Model I plan to share:", "Box name I would like:"} {
		if !strings.Contains(decoded, label) {
			t.Errorf("body %q lacks the label %q", decoded, label)
		}
	}
	if lines := strings.Split(decoded, "\r\n"); len(lines) < 4 {
		t.Errorf("body has %d lines, want one per label", len(lines))
	}
}
