package web

import "time"

// Joining is a badge for the day a computer joined, while it can still be had (ADR 0097). LastDay is a date, and
// Founding says that whoever receives the badge is a founding member.
type Joining struct {
	ID, Label string
	LastDay   time.Time
	Founding  bool
}

// Image is the badge at twice its size.
func (j Joining) Image() string { return "/img/badges/" + j.ID + "@2x.png" }

// Until is the last day as home-heroes.js compares it with the gateway's day, such as 2026-12-31. Day and Year are
// the same day as people read it, and apart, since a line may break between them.
func (j Joining) Until() string { return j.LastDay.Format(time.DateOnly) }

// Day is such as 31 December.
func (j Joining) Day() string { return j.LastDay.Format("2 January") }

// Year is such as 2026.
func (j Joining) Year() string { return j.LastDay.Format("2006") }
