package gateway

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// LoadOrCreateReceiptKey reads the gateway's Ed25519 key from path, or makes one there with mode
// 0600. The file holds the 32-byte seed in base64 and a newline. It refuses a file that group or
// others can read.
func LoadOrCreateReceiptKey(path string) (ed25519.PrivateKey, error) {
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return createReceiptKey(path)
	}
	if err != nil {
		return nil, fmt.Errorf("receipt key: %w", err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("receipt key %s: mode %v lets group or others read it; set it to 0600", path, fi.Mode().Perm())
	}
	b, err := os.ReadFile(path) //nolint:gosec // G304: the operator names the key file with --receipt-key
	if err != nil {
		return nil, fmt.Errorf("receipt key: %w", err)
	}
	seed, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("receipt key %s: the file holds no base64 %d-byte seed", path, ed25519.SeedSize)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// createReceiptKey writes a new seed to a temporary file in path's directory, syncs it, links it
// to path and syncs the directory, so a crash leaves either no key file or a whole one. The link
// fails when path exists, so a second gateway starting at the same moment stops there.
func createReceiptKey(path string) (ed25519.PrivateKey, error) {
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, fmt.Errorf("receipt key: %w", err)
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".receipt-key-*")
	if err != nil {
		return nil, fmt.Errorf("receipt key: %w", err)
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	err = f.Chmod(0o600)
	if err == nil {
		_, err = f.WriteString(base64.StdEncoding.EncodeToString(seed) + "\n")
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Link(tmp, path)
	}
	if err == nil {
		err = syncDir(dir)
	}
	if err != nil {
		return nil, fmt.Errorf("receipt key: %w", err)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// syncDir flushes dir's entries, so a new name in it survives a crash.
func syncDir(dir string) error {
	d, err := os.Open(dir) //nolint:gosec // G304: the directory of the key file the operator named
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}
