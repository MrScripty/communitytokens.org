package web

import (
	"strings"
	"testing"
)

// shareDoor is the part of a landing page in which somebody shares a computer.
func shareDoor(t *testing.T, page string) *node {
	t.Helper()
	found := parsePage(t, "index.html", page).find(func(n *node) bool { return n.attr["id"] == "share-your-computer" })
	if len(found) != 1 {
		t.Fatalf("the page has %d share doors, want 1", len(found))
	}
	return found[0]
}

// TestInviteAddress: the mail address stands as text at each of the three ways to ask for an invite code,
// since a mail link opens nothing on a computer without a mail program, and it is the address of the links.
func TestInviteAddress(t *testing.T) {
	door := shareDoor(t, served(t, "/"))
	const address = "compute@communitytokens.org"
	texts := door.find(byClass("mail"))
	if len(texts) != 3 {
		t.Fatalf("the address stands %d times in the share door, want 3", len(texts))
	}
	for _, n := range texts {
		if got := words(n); got != address || n.tag == "a" {
			t.Errorf("<%s> says %q, want the address as text", n.tag, got)
		}
	}
	for _, a := range door.find(func(n *node) bool { return strings.HasPrefix(n.attr["href"], "mailto:") }) {
		if !strings.HasPrefix(a.attr["href"], "mailto:"+address+"?") {
			t.Errorf("a link writes to %q", a.attr["href"])
		}
	}
}

// TestInviteScriptComesFirst: the script that takes an invite's code out of the address runs before every
// other one, and before the page's body is read.
func TestInviteScriptComesFirst(t *testing.T) {
	page := served(t, "/")
	const script = `<script src="/invite-link.js"></script>`
	at := strings.Index(page, script)
	if at < 0 || strings.Index(page, "<script") != at || strings.Index(page, "<link rel=\"stylesheet\"") < at || strings.Index(page, "<body") < at {
		t.Errorf("%s stands at %d, behind something that it has to come before", script, at)
	}
}
