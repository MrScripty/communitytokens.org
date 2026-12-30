package web

import _ "embed"

//go:embed donate.html
var donateSource string

// Support Public AI: a roof garden over the city with a billboard for money and one for compute, the market
// under it, and the hall that the gifts keep going.
var _ = stand(donateSource, Frame{
	Path:    "/donate",
	Title:   "Support the Future of Public AI",
	Line:    "Help build community-powered infrastructure, expand access to artificial intelligence and support a shared technological future.",
	Name:    "Support Public AI",
	Sheets:  []string{"/donate.css"},
	Scripts: []string{"/donate.js"},
	Parts: []Part{
		{To: "support-give", Name: "Money", Icon: "/img/icons/seedling-24.png", Window: true},
		{To: "give-compute", Name: "Compute", Brief: "Share", Icon: "/img/icons/gpu-card-24.png", Window: true},
		{To: "pathways", Name: "Three ways", Brief: "3 ways", Icon: "/img/icons/people-star-24.png"},
		{To: "give-time", Name: "Time", Icon: "/img/icons/tools-24.png", Window: true},
		{To: "sustainability", Name: "Funds", Icon: "/img/icons/server-stack-24.png", Window: true},
	},
	Walkers: []string{"raccoon", "robot", "frog"},
})
