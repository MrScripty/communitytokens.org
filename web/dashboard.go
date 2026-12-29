package web

import _ "embed"

//go:embed dashboard.html
var dashboardSource string

// The dashboard, the control room of the network at night: a tower with its wall taken off (ADR 0084). Its three
// scripts run ahead of everything else, so that a key handed over in the address has left it before the page is
// drawn. Each part of the taskbar is a window, which comes back from there.
var _ = stand(dashboardSource, Frame{
	Path:   "/dashboard",
	Title:  "Community Compute Dashboard",
	Line:   "Boxes online, calls served and tokens counted by the Community Tokens gateway, live.",
	Name:   "Dashboard",
	Early:  []string{"/api/stats", "/api/boxes"},
	First:  []string{"/common.js", "/network-map.js", "/dashboard.js"},
	Sheets: []string{"/network-map.css", "/dashboard.css"},
	Parts: []Part{
		{To: "stats-window", Name: "Overview", Brief: "Stats", Icon: "/img/icons/speed-gauge-24.png", Window: true},
		{To: "compute-you-can-use", Name: "Boxes", Icon: "/img/showcase/mac-on.svg", Window: true},
		{To: "constellation-window", Name: "Gateways", Brief: "World", Icon: "/img/icons/globe-24.png", Window: true},
		{To: "usage-ledger", Name: "Ledger", Icon: "/img/showcase/icon-story.svg", Window: true},
	},
	Walkers: []string{"raccoon", "troll", "dragon"},
	Foot:    true,
})
