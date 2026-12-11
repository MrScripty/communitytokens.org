// Package hw detects the producer's computer for the card the agent sends.
package hw

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
)

const gib = 1 << 30

// DarwinOS formats the output of `sw_vers -productVersion`.
func DarwinOS(swVers string) string {
	return "macOS " + strings.TrimSpace(swVers)
}

// ParseDarwin builds a Hardware from the outputs of
// `sysctl -n machdep.cpu.brand_string`, `sysctl -n hw.memsize` and
// `system_profiler SPDisplaysDataType -json`. OS and Arch are left for the caller.
func ParseDarwin(cpu, memBytes string, spDisplaysJSON []byte) proto.Hardware {
	h := proto.Hardware{Chip: strings.TrimSpace(cpu)}
	if n, err := strconv.ParseFloat(strings.TrimSpace(memBytes), 64); err == nil {
		h.MemoryGB = int(math.Round(n / gib))
	}
	var sp struct {
		Displays []struct {
			Model string `json:"sppci_model"`
			Name  string `json:"_name"`
			Cores string `json:"sppci_cores"`
		} `json:"SPDisplaysDataType"`
	}
	if json.Unmarshal(spDisplaysJSON, &sp) == nil && len(sp.Displays) > 0 {
		d := sp.Displays[0]
		h.GPU = d.Model
		if h.GPU == "" {
			h.GPU = d.Name
		}
		h.GPUCores, _ = strconv.Atoi(strings.TrimSpace(d.Cores))
	}
	return h
}

// ParseLinux builds a Hardware from /proc/cpuinfo, /proc/meminfo and the output
// of `nvidia-smi --query-gpu=name,memory.total --format=csv,noheader` (may be empty).
// OS and Arch are left for the caller.
func ParseLinux(cpuinfo, meminfo, nvidiaSMI string) proto.Hardware {
	var h proto.Hardware
	for _, line := range strings.Split(cpuinfo, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "model name", "Model", "Hardware":
			if h.Chip == "" {
				h.Chip = strings.TrimSpace(v)
			}
		}
	}
	for _, line := range strings.Split(meminfo, "\n") {
		if rest, ok := strings.CutPrefix(line, "MemTotal:"); ok {
			f := strings.Fields(rest)
			if len(f) > 0 {
				if kb, err := strconv.ParseFloat(f[0], 64); err == nil {
					h.MemoryGB = int(math.Round(kb * 1024 / gib))
				}
			}
			break
		}
	}
	if first, _, _ := strings.Cut(strings.TrimSpace(nvidiaSMI), "\n"); first != "" {
		name, _, _ := strings.Cut(first, ",")
		h.GPU = strings.TrimSpace(name)
	}
	return h
}

// Hostname is the computer's name: on macOS its LocalHostName, which the Sharing settings show.
func Hostname() string {
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, "scutil", "--get", "LocalHostName").Output(); err == nil {
			if h := strings.TrimSpace(string(out)); h != "" {
				return h
			}
		}
	}
	h, _ := os.Hostname()
	return h
}
