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

// createReceiptKey writes a new seed to path, which must not exist, and returns its key.
func createReceiptKey(path string) (ed25519.PrivateKey, error) {
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, fmt.Errorf("receipt key: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: the operator names the key file with --receipt-key
	if err != nil {
		return nil, fmt.Errorf("receipt key: %w", err)
	}
	if _, err := f.WriteString(base64.StdEncoding.EncodeToString(seed) + "\n"); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("receipt key: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("receipt key: %w", err)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}
