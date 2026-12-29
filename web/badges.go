package web

import _ "embed"

//go:embed badges.html
var badgesSource string

// The badges, each on a cushion in a lit case, and the drawer of the icons they are made of.
var _ = stand(badgesSource, Frame{
	Path:    "/badges",
	Title:   "Badges · Community Tokens",
	Line:    "The badges a shared computer can hold, how each one is awarded, the code that shows one on another site, and the pixel icons they draw.",
	Name:    "Badges",
	Sheets:  []string{"/cases.css", "/badges.css"},
	Scripts: []string{"/cases.js", "/badges.js"},
	Parts: []Part{
		{To: "first-day", Name: "First day", Brief: "Day 1", Icon: "/img/icons/laurel-24.png", Window: true},
		{To: "badges-window", Name: "Rule badges", Brief: "Rules", Icon: "/img/icons/shield-check-24.png", Window: true},
		{To: "group-admin", Name: "Foundation", Brief: "Honours", Class: "needs-js", Icon: "/img/icons/eow-logo-24.png", Window: true},
		{To: "stickers-window", Name: "Stickers", Brief: "Skills", Icon: "/img/icons/picture-24.png", Window: true},
		{To: "icons-window", Name: "Icons", Icon: "/img/icons/tools-24.png", Window: true},
	},
	Walkers: []string{"bear", "robot", "cat"},
	Foot:    true,
})
