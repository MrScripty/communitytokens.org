//go:build !windows

package privfile

// These tests read Unix modes; restrict_windows_test.go checks the access list Windows gets.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// onlyEntry fails unless dir holds name alone: a temporary file left behind would show here.
func onlyEntry(t *testing.T, dir, name string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != name {
		t.Fatalf("directory holds %v (%v), want %s alone", entries, err, name)
	}
}

func modeOf(t *testing.T, path string) fs.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// Write makes a missing directory with mode 0700, writes the file with mode 0600, replaces it on a
// second write, and leaves no temporary file.
func TestWrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	path := filepath.Join(dir, "config.json")
	if err := Write(path, []byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("two\n")); err != nil {
		t.Fatal(err)
	}
	if m := modeOf(t, dir); m != 0o700 {
		t.Fatalf("directory mode %v, want 0700", m)
	}
	if m := modeOf(t, path); m != 0o600 {
		t.Fatalf("file mode %v, want 0600", m)
	}
	b, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temporary file
	if err != nil || string(b) != "two\n" {
		t.Fatalf("file holds %q (%v), want the second write", b, err)
	}
	onlyEntry(t, dir, "config.json")
}

// Create writes a new file with mode 0600, refuses a path that exists with fs.ErrExist and leaves
// that file as it was, and refuses a missing directory.
func TestCreate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "key")
	if err := Create(path, []byte("first\n")); err != nil {
		t.Fatal(err)
	}
	if m := modeOf(t, path); m != 0o600 {
		t.Fatalf("file mode %v, want 0600", m)
	}
	if err := Create(path, []byte("second\n")); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("Create over an existing file = %v, want fs.ErrExist", err)
	}
	b, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temporary file
	if err != nil || string(b) != "first\n" {
		t.Fatalf("file holds %q (%v), want the first write", b, err)
	}
	onlyEntry(t, dir, "key")
	if err := Create(filepath.Join(dir, "absent", "key"), []byte("x")); err == nil {
		t.Fatal("Create made a file in a missing directory")
	}
}

// Read returns a 0600 file's bytes, refuses a file group or others can read with a ModeError that
// names the mode, refuses a file over the limit with ErrTooLarge, and passes fs.ErrNotExist on.
func TestRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secrets.json")
	if err := Write(path, []byte("12345")); err != nil {
		t.Fatal(err)
	}
	if b, err := Read(path, 5); err != nil || string(b) != "12345" {
		t.Fatalf("Read at the limit = %q, %v", b, err)
	}
	if _, err := Read(path, 4); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Read over the limit = %v, want ErrTooLarge", err)
	}
	for _, mode := range []fs.FileMode{0o640, 0o604, 0o620} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		var me *ModeError
		if _, err := Read(path, 5); !errors.As(err, &me) || me.Mode != mode {
			t.Fatalf("Read at mode %v = %v, want a ModeError naming the mode", mode, err)
		}
	}
	if _, err := Read(filepath.Join(dir, "absent"), 5); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Read of a missing file = %v, want fs.ErrNotExist", err)
	}
}
