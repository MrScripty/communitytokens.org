package gateway

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"

	"github.com/past5/communitytokens.org/internal/privfile"
)

// LoadOrCreateReceiptKey reads the gateway's Ed25519 key from path, or makes one there with mode
// 0600. The file holds the 32-byte seed in base64 and a newline. It refuses a file that group or
// others can read.
func LoadOrCreateReceiptKey(path string) (ed25519.PrivateKey, error) {
	b, err := privfile.Read(path, maxReceiptKeyBytes)
	var me *privfile.ModeError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return createReceiptKey(path)
	case errors.As(err, &me):
		return nil, fmt.Errorf("receipt key %s: mode %v lets group or others read it; set it to 0600", path, me.Mode)
	case errors.Is(err, privfile.ErrTooLarge):
		return nil, fmt.Errorf("receipt key %s: the file holds no base64 %d-byte seed", path, ed25519.SeedSize)
	case err != nil:
		return nil, fmt.Errorf("receipt key: %w", err)
	}
	seed, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("receipt key %s: the file holds no base64 %d-byte seed", path, ed25519.SeedSize)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// maxReceiptKeyBytes bounds the key file as the gateway reads it: the seed in base64 is 44 bytes.
const maxReceiptKeyBytes = 4096

// createReceiptKey writes a new seed to path with privfile.Create, so a crash leaves either no key
// file or a whole one, and a second gateway starting at the same moment stops at the link.
func createReceiptKey(path string) (ed25519.PrivateKey, error) {
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, fmt.Errorf("receipt key: %w", err)
	}
	if err := privfile.Create(path, []byte(base64.StdEncoding.EncodeToString(seed)+"\n")); err != nil {
		return nil, fmt.Errorf("receipt key: %w", err)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}
