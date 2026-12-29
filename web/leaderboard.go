package web

import _ "embed"

//go:embed leaderboard.html
var leaderboardSource string

// The leaderboard, in the arcade of the city: the podium and the two boards, and a machine for every computer.
var _ = stand(leaderboardSource, Frame{
	Path:    "/leaderboard",
	Title:   "Community Leaderboard · Community Tokens",
	Line:    "The founding players of Community Tokens in the order they joined, and the boxes that answered the most calls.",
	Name:    "Leaderboard",
	Sheets:  []string{"/leaderboard.css"},
	Scripts: []string{"/leaderboard.js"},
	Parts: []Part{
		{To: "hall-window", Name: "Hall of Fame", Brief: "Fame", Icon: "/img/icons/laurel-24.png", Window: true},
		{To: "contrib-window", Name: "Top Contributors", Brief: "Top", Icon: "/img/icons/heartbeat-monitor-24.png", Window: true},
		{To: "players", Name: "Players", Icon: "/img/icons/people-star-24.png"},
		{To: "join-window", Name: "Join", Icon: "/img/icons/server-stack-24.png", Window: true},
	},
	Walkers: []string{"bunny", "robot-red", "frog"},
	Foot:    true,
})
