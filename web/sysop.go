package web

import _ "embed"

// The addresses that the templates write into their pages, each for one subject (ADR 0091). They all arrive
// in the inbox of the human team. The pages at /donate and /security are plain files and name their own,
// and TestRoleAddresses holds every page to its address.
const (
	// Inbox is where a message to the Sysop goes, from the page at /sysop (ADR 0089).
	Inbox = "sysop@communitytokens.org"
	// ComputeInbox is for whoever shares a computer or asks for an invite code.
	ComputeInbox = "compute@communitytokens.org"
	// ShowcaseInbox is for makers, from the form and its help, and for reports of an entry.
	ShowcaseInbox = "showcase@communitytokens.org"
	// SecurityInbox is for a security problem, reported in private (SECURITY.md).
	SecurityInbox = "security@communitytokens.org"
)

//go:embed sysop.html
var sysopSource string

// The reception desk, with the message to the community's human team.
var _ = stand(sysopSource, Frame{
	Path:    "/sysop",
	Title:   "Message the Sysop · Community Tokens",
	Line:    "Message the human team of Community Tokens: technical support, joining, the Showcase, website feedback, partnerships. You need no key.",
	Name:    "Sysop",
	Sheets:  []string{"/sysop.css"},
	Scripts: []string{"/letter.js", "/sysop.js"},
	Class:   "sysop",
	Parts: []Part{
		{To: "message", Name: "New message", Brief: "Message", Window: true, Icon: "/img/showcase/icon-letter.svg"},
		{To: "more", Name: "More at the desk", Brief: "More", Icon: "/img/showcase/icon-all.svg"},
	},
})
