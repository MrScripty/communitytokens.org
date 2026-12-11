package hw

import (
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/proto"
)

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := fs.ReadFile(os.DirFS("testdata"), name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseDarwin(t *testing.T) {
	got := ParseDarwin(
		strings.TrimSpace(string(read(t, "darwin-cpu.txt"))),
		strings.TrimSpace(string(read(t, "darwin-memsize.txt"))),
		read(t, "darwin-spdisplays.json"))
	got.OS = DarwinOS(string(read(t, "darwin-swvers.txt")))
	got.Arch = strings.TrimSpace(string(read(t, "darwin-uname-m.txt")))
	want := proto.Hardware{Chip: "Apple M4 Pro", MemoryGB: 48, GPU: "Apple M4 Pro", GPUCores: 20, OS: "macOS 15.7.4", Arch: "arm64"}
	if got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestParseDarwinBadInput(t *testing.T) {
	got := ParseDarwin("Apple M1", "garbage", []byte("not json"))
	if got.Chip != "Apple M1" || got.MemoryGB != 0 || got.GPUCores != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestParseLinux(t *testing.T) {
	cpu := "processor\t: 0\nmodel name\t: AMD Ryzen 9 7950X 16-Core Processor\n"
	mem := "MemTotal:       65768204 kB\nMemFree: 1 kB\n"
	got := ParseLinux(cpu, mem, "NVIDIA GeForce RTX 4090, 24564 MiB\n")
	want := proto.Hardware{Chip: "AMD Ryzen 9 7950X 16-Core Processor", MemoryGB: 63, GPU: "NVIDIA GeForce RTX 4090"}
	if got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
	if g := ParseLinux(cpu, mem, ""); g.GPU != "" {
		t.Fatalf("gpu %q", g.GPU)
	}
}
