package store

import (
	"testing"
	"time"
)

// TestShowcaseAlerts: the store knows which versions had their mail and their reminder, and how many mails
// went since a time: versions of one mail count once.
func TestShowcaseAlerts(t *testing.T) {
	s, _ := openTest(t)
	first, second, third := deskNow, deskNow.Add(time.Hour), deskNow.Add(25*time.Hour)
	must(t, s.MarkShowcaseAlerts(t.Context(), []string{"r1", "r2"}, first, false))
	must(t, s.MarkShowcaseAlerts(t.Context(), []string{"r3"}, second, false))
	must(t, s.MarkShowcaseAlerts(t.Context(), []string{"r1", "r2"}, third, true))
	all, err := s.ShowcaseAlerts(t.Context())
	must(t, err)
	if len(all) != 3 || !all["r1"].SentAt.Equal(first) || !all["r1"].RemindedAt.Equal(third) || !all["r3"].RemindedAt.IsZero() {
		t.Errorf("the alerts: %+v", all)
	}
	for since, want := range map[time.Time]int{first: 3, first.Add(1): 2, second.Add(1): 1, third.Add(1): 0} {
		times, err := s.ShowcaseMailTimes(t.Context(), since)
		must(t, err)
		if len(times) != want || want > 0 && !times[len(times)-1].Equal(third) {
			t.Errorf("since %v: %v, want %d", since, times, want)
		}
	}
}
