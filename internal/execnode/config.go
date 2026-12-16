// Package execnode is the Execution Node: its configuration, the plugins it loads, and the loop
// that dials the gateway, checks each signed call and runs it in the sandbox (ADR 0017, ADR 0020,
// ADR 0021). cmd/ct-exec is its thin entry point.
package execnode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Config is ct-exec's state, at <dir>/config.json with mode 0600. Token is the node token and is
// never printed.
type Config struct {
	Server     string   `json:"server"`
	Token      string   `json:"token"`
	GatewayKey string   `json:"gateway_key"` // base64 of the pinned Ed25519 public key; "" before the first connection
	MaxCalls   int      `json:"max_calls"`   // calls in flight; 0 means 4
	Enabled    []string `json:"enabled"`     // plugin names the operator switched on
}

const (
	configFile   = "config.json"
	secretsFile  = "secrets.json"
	pluginsDir   = "plugins"
	receiptsFile = "receipts.jsonl"

	// defaultMaxCalls is the calls in flight when the configuration gives 0.
	defaultMaxCalls = 4
	// maxStateBytes bounds config.json and secrets.json as the node reads them.
	maxStateBytes = 1 << 20
)

// maxCalls is the configured number of calls in flight, or defaultMaxCalls.
func (c Config) maxCalls() int {
	if c.MaxCalls <= 0 {
		return defaultMaxCalls
	}
	return c.MaxCalls
}

// DefaultDir is ~/.communitytokens/exec.
func DefaultDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".communitytokens", "exec"), nil
}

// LoadConfig reads <dir>/config.json. A missing file is an error that wraps fs.ErrNotExist. A file
// that group or others can read is refused, since it holds the node token.
func LoadConfig(dir string) (Config, error) {
	b, err := readPrivate(filepath.Join(dir, configFile))
	if err != nil {
		return Config{}, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}, fmt.Errorf("%s: does not parse", configFile) // the decoder's error can quote the token
	}
	return c, nil
}

// SaveConfig writes c to <dir>/config.json with mode 0600: written whole, then renamed, so a reader
// sees the old file or the new one.
func SaveConfig(dir string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writePrivate(dir, configFile, append(b, '\n'))
}

// LoadSecrets reads <dir>/secrets.json, which maps a secret's name to the operator's value. A
// missing file is an empty map. A file that group or others can read is refused.
func LoadSecrets(dir string) (map[string]string, error) {
	b, err := readPrivate(filepath.Join(dir, secretsFile))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	s := map[string]string{}
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: does not parse", secretsFile) // the decoder's error can quote a value
	}
	return s, nil
}

// SaveSecrets writes s to <dir>/secrets.json with mode 0600, whole and then renamed.
func SaveSecrets(dir string, s map[string]string) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writePrivate(dir, secretsFile, append(b, '\n'))
}

// readPrivate reads path, at most maxStateBytes, and refuses a file whose mode lets group or others
// read or write it.
func readPrivate(path string) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // G304: path is a fixed name inside the node's own directory
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s: mode %v lets others read it; run chmod 600 on it", filepath.Base(path), fi.Mode().Perm())
	}
	b, err := io.ReadAll(io.LimitReader(f, maxStateBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxStateBytes {
		return nil, fmt.Errorf("%s: larger than %d bytes", filepath.Base(path), maxStateBytes)
	}
	return bytes.TrimSpace(b), nil
}

// writePrivate writes b to <dir>/<name> with mode 0600 through a temporary file in dir and a
// rename, creating dir with mode 0700 when it is missing.
func writePrivate(dir, name string, b []byte) (err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+name+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if err = f.Chmod(0o600); err != nil {
		return err
	}
	if _, err = f.Write(b); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}
