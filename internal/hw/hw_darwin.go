//go:build darwin

package hw

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"

	"github.com/past5/communitytokens.org/internal/proto"
)

func run(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output() //nolint:gosec // G204: callers pass the fixed probes below (sysctl, system_profiler, sw_vers)
	return string(out), err
}

// Detect reads this Mac's chip, memory, GPU and OS.
func Detect(ctx context.Context) (proto.Hardware, error) {
	cpu, err := run(ctx, "sysctl", "-n", "machdep.cpu.brand_string")
	if err != nil {
		return proto.Hardware{}, fmt.Errorf("sysctl cpu: %w", err)
	}
	mem, err := run(ctx, "sysctl", "-n", "hw.memsize")
	if err != nil {
		return proto.Hardware{}, fmt.Errorf("sysctl memsize: %w", err)
	}
	sp, _ := run(ctx, "system_profiler", "SPDisplaysDataType", "-json") // GPU is best effort
	h := ParseDarwin(cpu, mem, []byte(sp))
	if v, err := run(ctx, "sw_vers", "-productVersion"); err == nil {
		h.OS = DarwinOS(v)
	} else {
		h.OS = "macOS"
	}
	h.Arch = runtime.GOARCH
	return h, nil
}
