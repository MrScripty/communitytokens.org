//go:build darwin || linux || windows

package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
)

// stopHelperEnv makes this test binary run main as ct-agent run, for TestStopDrains.
const stopHelperEnv = "CT_AGENT_STOP_HELPER"

// TestStopDrains: a supervisor's stop request ends ct-agent run through the same path as Ctrl-C.
// run's context ends, the agent returns, and the process exits 0. The supervisor sends SIGTERM on
// macOS and Linux and Ctrl-Break on Windows, to a ct-agent it started in a process group of its
// own. The test runs main in a child process and stands in for the agent with one that waits for
// its context.
func TestStopDrains(t *testing.T) {
	if os.Getenv(stopHelperEnv) == "1" {
		runAgent = func(ctx context.Context, _ agent.Env) error {
			fmt.Println("ready")
			select {
			case <-ctx.Done():
				fmt.Println("drained")
			case <-time.After(20 * time.Second):
				fmt.Println("no stop came")
			}
			return nil
		}
		os.Args = []string{"ct-agent", "run", "--config", os.Getenv(stopHelperEnv + "_CONFIG")}
		main()
		return
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestStopDrains$") //nolint:gosec // G204: the test binary runs itself
	cmd.Env = append(os.Environ(), stopHelperEnv+"=1", stopHelperEnv+"_CONFIG="+t.TempDir()+"/config.json")
	inOwnGroup(cmd)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(out)
	if !lines.Scan() || lines.Text() != "ready" {
		_ = cmd.Process.Kill()
		t.Fatalf("the child did not start: %q", lines.Text())
	}
	if err := stop(cmd.Process); err != nil {
		_ = cmd.Process.Kill()
		t.Skipf("this system cannot send the stop request: %v", err)
	}
	var rest []string
	for lines.Scan() {
		rest = append(rest, lines.Text())
	}
	if err := cmd.Wait(); err != nil || len(rest) == 0 || rest[0] != "drained" {
		t.Fatalf("after the stop request: exit %v, output %q; want exit 0 and drained", err, strings.Join(rest, "\n"))
	}
}
