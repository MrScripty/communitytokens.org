package gateway

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// toolCode are the packages that run or serve plugin code. The depguard rule gatewaytools sees
// direct imports alone; this test reads every package the gateway's binary links.
var toolCode = []string{
	"github.com/tetratelabs/wazero",
	"github.com/past5/communitytokens.org/internal/sandbox",
	"github.com/past5/communitytokens.org/internal/fetch",
	"github.com/past5/communitytokens.org/internal/plugkit",
	"github.com/past5/communitytokens.org/internal/execnode",
}

func TestGatewayLinksNoToolCode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "go", "list", "-deps",
		"github.com/past5/communitytokens.org/cmd/ct-gateway",
		"github.com/past5/communitytokens.org/internal/gateway").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}
	deps := strings.Fields(string(out))
	if len(deps) == 0 {
		t.Fatal("go list -deps listed no packages")
	}
	for _, d := range deps {
		for _, bad := range toolCode {
			if d == bad || strings.HasPrefix(d, bad+"/") {
				t.Errorf("the gateway links %s (ADR 0017: the gateway runs no tool code)", d)
			}
		}
	}
}
