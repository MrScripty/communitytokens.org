package web

import _ "embed"

//go:embed faq.html
var faqSource string

// The questions that everybody asks, at a booth in the street (ADR 0095). docs/art/faq draws the pictures.
var _ = stand(faqSource, Frame{
	Path:    "/faq",
	Title:   "Questions and answers · Community Tokens",
	Line:    "Short answers, each with a picture: what Community Tokens is, what it costs, who can read what you write, and how to share a computer.",
	Name:    "FAQ",
	Sheets:  []string{"/faq.css"},
	Scripts: []string{"/faq.js"},
	Parts: []Part{
		{To: "new", Name: "New here", Brief: "New", Icon: "/img/icons/seedling-24.png", Window: true},
		{To: "careful", Name: "Is it safe?", Brief: "Safe?", Icon: "/img/icons/shield-check-24.png", Window: true},
		{To: "share", Name: "Share", Brief: "Share", Icon: "/img/icons/server-stack-24.png", Window: true},
		{To: "makers", Name: "Makers", Brief: "Makers", Icon: "/img/showcase/icon-game.svg", Window: true},
		{To: "code", Name: "API", Brief: "API", Icon: "/img/icons/lightning-bolt-24.png", Window: true},
	},
	Walkers: []string{"raccoon", "robot", "frog"},
})
