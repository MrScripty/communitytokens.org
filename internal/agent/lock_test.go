//go:build darwin || linux || windows

package agent

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// TestLockRun: a second lockRun on the same lock file, from another open file as a second
// ct-agent run makes, gets errLocked and the holder's "PID BOX" line. Once the first releases, the
// lock is free again and the file names the new holder. flock (macOS and Linux) and LockFileEx
// (Windows) behave alike here.
func TestLockRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json.lock")
	release, holder, err := lockRun(path, "sevslaptop")
	if err != nil || holder != "" {
		t.Fatalf("first lock: holder %q, err %v", holder, err)
	}
	pid := strconv.Itoa(os.Getpid())
	if _, holder, err := lockRun(path, "studio"); !errors.Is(err, errLocked) || holder != pid+" sevslaptop" {
		t.Fatalf("second lock while the first holds it: holder %q, err %v; want %q and errLocked", holder, err, pid+" sevslaptop")
	}
	release()
	release2, holder, err := lockRun(path, "studio")
	if err != nil || holder != "" {
		t.Fatalf("lock after release: holder %q, err %v", holder, err)
	}
	defer release2()
	b, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temporary folder
	if err != nil || string(b) != pid+" studio\n" {
		t.Fatalf("lock file holds %q (%v); want %q", b, err, pid+" studio\n")
	}
}
