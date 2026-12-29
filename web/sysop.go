package web

import _ "embed"

// Inbox is where a message to the Sysop goes, from the page at /sysop and from the help in the form for
// makers (ADR 0089). It is the one place to change when the community gets another inbox: the templates
// write it into both, and their scripts read it there.
const Inbox = "sev@economyofwisdom.com"

// The reception desk at /sysop, a template beside those of the showcase, whose look it has.
//
//go:embed sysop.html
var sysopSource string

func sysopPage() []byte { return fill("sysop", nil) }
