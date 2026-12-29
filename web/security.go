package web

import _ "embed"

//go:embed security.html
var securitySource string

// The questions and answers on security and privacy, in the gatehouse of the city.
var _ = stand(securitySource, Frame{
	Path:    "/security",
	Title:   "Security & Privacy FAQ · Community Tokens",
	Line:    "Plain-language answers on how CommunityTokens.org handles compute sharing, safety controls, prompt privacy, resource limits and stewardship.",
	Name:    "Security",
	Sheets:  []string{"/security.css"},
	Scripts: []string{"/security.js"},
	Parts: []Part{
		{To: "community-rules", Name: "Rules", Brief: "Rules", Icon: "/img/icons/shield-check-24.png"},
		{To: "q-access", Name: "Safety", Brief: "Safety", Icon: "/img/icons/linked-computers-24.png"},
		{To: "q-prompts", Name: "Prompts", Brief: "Prompts", Icon: "/img/icons/transcript-24.png"},
		{To: "q-resources", Name: "Power", Brief: "Power", Icon: "/img/icons/speed-gauge-24.png"},
		{To: "q-governance", Name: "Who runs it", Brief: "Who", Icon: "/img/icons/people-star-24.png"},
	},
	Walkers: []string{"raccoon", "ghost", "frog"},
	Foot:    true,
})
