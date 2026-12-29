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
)

// The reception desk at /sysop, a template beside those of the showcase, whose look it has.
//
//go:embed sysop.html
var sysopSource string

func sysopPage() []byte { return fill("sysop", nil) }
