package web

import _ "embed"

// Inbox is where a message to the Sysop goes, from the page at /sysop and from the help in the form for
// makers (ADR 0089). It is the one place to change when the community gets another inbox: the templates
// write it into both, and their scripts read it there.
const Inbox = "sev@economyofwisdom.com"

//go:embed sysop.html
var sysopSource string

// The reception desk, with the message to the community's human team.
var _ = stand(sysopSource, Frame{
	Path:    "/sysop",
	Title:   "Message the Sysop · Community Tokens",
	Line:    "Write to the human team of Community Tokens: help, joining, the Showcase, a fault, a partnership. You need no key.",
	Name:    "Sysop",
	Sheets:  []string{"/sysop.css"},
	Scripts: []string{"/letter.js", "/sysop.js"},
	Class:   "sysop",
	Parts: []Part{
		{To: "message", Name: "New message", Brief: "Write", Window: true, Icon: "/img/showcase/icon-letter.svg"},
		{To: "more", Name: "More at the desk", Brief: "More", Icon: "/img/showcase/icon-all.svg"},
	},
})
