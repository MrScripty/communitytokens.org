package main

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// gatewaySide is the code the node binary must not link: the gateway, its SQL and the agent
// (docs/architecture/9-tools-domain-model.md, the cmd/ct-exec row).
var gatewaySide = []string{
	"github.com/past5/communitytokens.org/internal/gateway",
	"github.com/past5/communitytokens.org/internal/store",
	"github.com/past5/communitytokens.org/internal/agent",
}

// TestNodeLinksNoGatewayCode reads what the ct-exec binary links, so an import through any
// package, a test-only exemption in depguard included, cannot pull the gateway in.
func TestNodeLinksNoGatewayCode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "list", "-deps", "github.com/past5/communitytokens.org/cmd/ct-exec")
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Fatalf("go list -deps: %v: %s", err, exit.Stderr)
		}
		t.Fatalf("go list -deps: %v", err)
	}
	deps := strings.Fields(string(out))
	if len(deps) == 0 {
		t.Fatal("go list -deps listed no packages")
	}
	for _, d := range deps {
		for _, bad := range gatewaySide {
			if d == bad || strings.HasPrefix(d, bad+"/") {
				t.Errorf("ct-exec links %s, which belongs to the gateway side", d)
			}
		}
	}
	if !strings.Contains(string(out), "github.com/past5/communitytokens.org/internal/execnode") {
		t.Fatal("go list -deps does not list internal/execnode: the test reads the wrong package")
	}
}
