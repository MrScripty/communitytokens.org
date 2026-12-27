package gateway

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestDonatePatternCopiesAgree: the Stripe payment-link pattern lives in the gateway (donateLink)
// and in two scripts (DONATE_RE). A copy that differs shows or refuses links the others do not.
func TestDonatePatternCopiesAgree(t *testing.T) {
	t.Parallel()
	re := regexp.MustCompile(`const DONATE_RE = /(.*)/;`)
	for _, rel := range []string{"web/common.js", "web/chat/messenger.js"} {
		js, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		all := re.FindAllSubmatch(js, -1)
		if len(all) != 1 {
			t.Errorf("%s: want one DONATE_RE definition, found %d", rel, len(all))
			continue
		}
		if got := strings.ReplaceAll(string(all[0][1]), `\/`, `/`); got != donateLink.String() {
			t.Errorf("%s: DONATE_RE %q differs from donateLink %q", rel, got, donateLink)
		}
	}
}
