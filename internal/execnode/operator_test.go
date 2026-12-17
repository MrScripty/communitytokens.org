package execnode

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// TestValidTokenTakesWhatTheGatewayIssues: `admin add-node` prints the token the steward hands to
// the operator, and the operator's `enroll` must take it.
func TestValidTokenTakesWhatTheGatewayIssues(t *testing.T) {
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var out bytes.Buffer
	if err := gateway.Admin(t.Context(), st, []string{"add-node", "node-issued"}, &out); err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(out.String())
	if !proto.ValidNodeToken(token) {
		t.Fatalf("ValidNodeToken refuses a token the gateway issued (%d characters, prefix %.4s)", len(token), token)
	}
	if err := Enroll(t.TempDir(), "https://communitytokens.org", token); err != nil {
		t.Fatalf("Enroll refuses a token the gateway issued: %v", err)
	}
}
