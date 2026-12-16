package plugkit

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// buildFlags are the go build flags docs/plugins.md gives for a plugin: the module's bytes then
// hold no folder path and no version-control stamp, so the steward's build matches the author's.
const buildFlags = "-trimpath -buildvcs=false"

// copyTree copies the files of src that keep returns true for into dst, keeping their paths.
func copyTree(t *testing.T, src, dst string, keep func(rel string) bool) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil || !keep(rel) {
			return err
		}
		b, err := os.ReadFile(p) //nolint:gosec // G304: p is a file under the repository's own source
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(dst, filepath.Dir(rel)), 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o600) //nolint:gosec // G703: rel is a path under the repository that WalkDir found, written under the test's temporary folder
	})
	if err != nil {
		t.Fatal(err)
	}
}

// buildIn copies the module files the test plugin needs into a folder of its own under parent,
// builds the plugin there with buildFlags and returns the module's bytes.
func buildIn(t *testing.T, parent string) []byte {
	t.Helper()
	root := filepath.Join("..", "..")
	dir := filepath.Join(parent, "src")
	copyTree(t, root, dir, func(rel string) bool {
		switch {
		case rel == "go.mod", rel == "go.sum":
			return true
		case strings.HasPrefix(rel, filepath.Join("internal", "plugkit")+string(filepath.Separator)):
			return strings.HasSuffix(rel, ".go") && !strings.HasSuffix(rel, "_test.go") && !strings.Contains(rel, "testdata")
		case strings.HasPrefix(rel, filepath.Join("internal", "sandbox", "testdata", "testplugin")+string(filepath.Separator)):
			return strings.HasSuffix(rel, ".go")
		}
		return false
	})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	out := filepath.Join(parent, "plugin.wasm")
	args := append([]string{"build"}, strings.Fields(buildFlags)...)
	args = append(args, "-o", out, "./internal/sandbox/testdata/testplugin")
	cmd := exec.CommandContext(ctx, "go", args...) //nolint:gosec // G204: fixed arguments and this test's own temporary paths
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0", "GOWORK=off")
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the test plugin in %s: %v: %s", dir, err, msg)
	}
	b, err := os.ReadFile(out) //nolint:gosec // G304: the file go build wrote in this test's temporary folder
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestPluginBuildIsReproducible: the build docs/plugins.md gives makes the same bytes from two
// folders, so the hash in a manifest names one module whoever builds it.
func TestPluginBuildIsReproducible(t *testing.T) {
	a := buildIn(t, t.TempDir())
	b := buildIn(t, filepath.Join(t.TempDir(), "a", "longer", "folder"))
	if !bytes.Equal(a, b) {
		t.Fatalf("the two builds differ: %d and %d bytes", len(a), len(b))
	}
	if bytes.Contains(a, []byte(filepath.Clean(os.TempDir()))) || bytes.Contains(a, []byte("vcs.revision")) {
		t.Fatalf("the module holds a folder path or a version-control stamp (%d bytes)", len(a))
	}
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "plugins.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(doc, []byte("go build "+buildFlags+" ")) {
		t.Fatalf("docs/plugins.md gives no build with %q", buildFlags)
	}
	mod, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	var toolchain string
	for line := range strings.Lines(string(mod)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "toolchain "); ok {
			toolchain = v
		}
	}
	if toolchain == "" || !bytes.Contains(doc, []byte("GOTOOLCHAIN="+toolchain+" ")) {
		t.Fatalf("docs/plugins.md does not build with go.mod's toolchain %q", toolchain)
	}
}
