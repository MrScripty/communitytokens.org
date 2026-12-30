package gateway

import (
	"testing"

	"github.com/past5/communitytokens.org/internal/preview"
)

// TestHeroHeadInvites: a shared link to a Hero Profile begins with what the visitor can do there, and then says
// that somebody shares the computer, and where.
func TestHeroHeadInvites(t *testing.T) {
	t.Parallel()
	const see = "See its badges and what it did for the community."
	for place, want := range map[string]string{"": see + " Somebody shares this computer.", "Oslo, Norway": see + " Somebody shares this computer in Oslo, Norway."} {
		if p := heroHead(preview.Hero{Box: "moss", Place: place}); p.Line != want {
			t.Errorf("the profile of a box in %q says %q, want %q", place, p.Line, want)
		}
	}
}
