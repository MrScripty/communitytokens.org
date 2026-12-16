package gateway

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestReceiptKeyFile: a new path gets a 0600 file holding the seed in base64 and a newline; a
// second load returns the same key; a file group or others can read is refused, and so is a file
// that holds no seed.
func TestReceiptKeyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "receipt-ed25519.key")
	key, err := LoadOrCreateReceiptKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(key) != ed25519.PrivateKeySize {
		t.Fatalf("key of %d bytes", len(key))
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 0600", fi.Mode().Perm())
	}
	b, err := os.ReadFile(path) //nolint:gosec // G304: the path is the test's own temporary file
	if err != nil {
		t.Fatal(err)
	}
	if want := base64.StdEncoding.EncodeToString(key.Seed()) + "\n"; string(b) != want {
		t.Fatalf("file holds %d bytes, want the seed in base64 and a newline", len(b))
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != "receipt-ed25519.key" {
		t.Fatalf("directory holds %v (%v), want the key file alone", entries, err)
	}
	again, err := LoadOrCreateReceiptKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, key) {
		t.Fatal("a second load gave another key")
	}

	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // G302: the test widens the mode on purpose to see the refusal
		t.Fatal(err)
	}
	if _, err := LoadOrCreateReceiptKey(path); err == nil || !strings.Contains(err.Error(), "0600") {
		t.Fatalf("a 0644 key file: %v, want a refusal naming 0600", err)
	}

	for name, content := range map[string]string{
		"garbage":    "this is no key\n",
		"short seed": base64.StdEncoding.EncodeToString([]byte("sixteen byte sed")) + "\n",
		"empty":      "",
	} {
		p := filepath.Join(dir, strings.ReplaceAll(name, " ", "-"))
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadOrCreateReceiptKey(p); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	if _, err := LoadOrCreateReceiptKey(filepath.Join(dir, "absent", "receipt-ed25519.key")); err == nil {
		t.Error("a path in a missing directory was accepted")
	}
}
