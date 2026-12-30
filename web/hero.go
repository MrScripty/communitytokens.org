package web

import _ "embed"

//go:embed hero.html
var heroSource string

// The heroes: the shop where the figure of every shared computer stands on a shelf, and at /hero/<box> the page
// of one, which begins in front of its window. One file holds both, and hero.js shows the one that the address
// asks for. The gateway puts a box's own title and line into the head (HeroPage).
var _ = stand(heroSource, Frame{
	Path:    "/hero",
	Title:   "Heroes · Community Tokens",
	Line:    "The computers that people share with the community: what each one did, the badges it holds, and a page of its own to show to friends.",
	Name:    "Heroes",
	Early:   []string{"/api/boxes", "/api/heroes"},
	Sheets:  []string{"/cases.css", "/hero.css"},
	Scripts: []string{"/cases.js", "/rooms.js", "/hero.js", "/own-box.js"},
	Parts: []Part{
		{To: "profile", Name: "Profile", Class: "needs-js", Icon: "/img/icons/linked-computers-24.png"},
		{To: "deeds", Name: "Story", Class: "needs-js", Icon: "/img/icons/transcript-24.png"},
		{To: "treasures", Name: "Badges", Class: "needs-js", Icon: "/img/icons/shield-check-24.png"},
		{To: "own-window", Name: "Your box", Brief: "Owner", Class: "needs-js", Icon: "/img/icons/tools-24.png", Window: true},
		{To: "directory-window", Name: "Heroes", Class: "needs-js", Icon: "/img/icons/people-star-24.png", Window: true},
		{To: "/#share-your-computer", Name: "Share your computer", Brief: "Share", Icon: "/img/icons/server-stack-24.png"},
	},
	Walkers: []string{"cat", "robot", "slime"},
	Foot:    true,
})
