package execnode

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/past5/communitytokens.org/internal/fetch"
	"github.com/past5/communitytokens.org/internal/plugin"
	"github.com/past5/communitytokens.org/internal/sandbox"
)

// Loaded is one plugin ready to run: its manifest, its compiled module and its checked fetch.
type Loaded struct {
	Manifest plugin.Manifest
	Plugin   *sandbox.Plugin
	Guard    *fetch.Guard
}

// Skipped is one enabled plugin the node did not load, with a fixed reason. A reason holds no text
// from the module, the manifest or a secret.
type Skipped struct{ Name, Reason string }

// The reasons a plugin is skipped.
const (
	ReasonNoManifest    = "no manifest"
	ReasonBadManifest   = "bad manifest"
	ReasonNoModule      = "no module"
	ReasonTooLarge      = "module too large"
	ReasonHashMismatch  = "hash mismatch"
	ReasonMissingSecret = "missing secret"
	ReasonBadSecret     = "bad secret"
	ReasonLoadFailed    = "load failed"
)

const (
	// maxModuleBytes caps a plugin's module. A minimal Go guest is 4.2 MiB (ADR 0021).
	maxModuleBytes = 64 << 20
	// maxManifestBytes caps a manifest file: its schema holds at most 16 384 bytes.
	maxManifestBytes = 64 << 10
	// loadTimeout bounds one sandbox.Load, which compiles the module.
	loadTimeout = 30 * time.Second
)

// loadOptions are LoadPlugins' limits and its load function, which tests replace.
type loadOptions struct {
	maxModuleBytes int64
	loadTimeout    time.Duration
	load           func(ctx context.Context, c *sandbox.Cache, wasm []byte, lim plugin.Limits) (*sandbox.Plugin, error)
}

func defaultLoadOptions() loadOptions {
	return loadOptions{maxModuleBytes: maxModuleBytes, loadTimeout: loadTimeout, load: sandbox.Load}
}

// LoadPlugins loads each enabled plugin, the pair <dir>/plugins/<name>.wasm and
// <dir>/plugins/<name>.json. A plugin loads when its manifest parses and names it, its module is
// within the size cap and its SHA-256 equals the manifest's, every secret the manifest names has a
// value the checked fetch takes, and the sandbox loads it within its deadline. userAgent is the
// User-Agent of the plugin's requests. Both lists are sorted by name; a plugin outside enabled is
// in neither.
func LoadPlugins(ctx context.Context, dir string, enabled []string, secrets map[string]string, cache *sandbox.Cache, userAgent string) ([]Loaded, []Skipped) {
	return loadPlugins(ctx, dir, enabled, secrets, cache, userAgent, defaultLoadOptions())
}

func loadPlugins(ctx context.Context, dir string, enabled []string, secrets map[string]string, cache *sandbox.Cache, userAgent string, o loadOptions) ([]Loaded, []Skipped) {
	var loaded []Loaded
	var skipped []Skipped
	names := slices.Clone(enabled)
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		l, reason := loadPlugin(ctx, filepath.Join(dir, pluginsDir), name, secrets, cache, userAgent, o)
		if reason != "" {
			skipped = append(skipped, Skipped{Name: name, Reason: reason})
			continue
		}
		loaded = append(loaded, l)
	}
	return loaded, skipped
}

func loadPlugin(ctx context.Context, pdir, name string, secrets map[string]string, cache *sandbox.Cache, userAgent string, o loadOptions) (Loaded, string) {
	if !plugin.ValidName(name) {
		return Loaded{}, ReasonBadManifest
	}
	mb, err := readCapped(filepath.Join(pdir, name+".json"), maxManifestBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return Loaded{}, ReasonNoManifest
	}
	if err != nil {
		return Loaded{}, ReasonBadManifest
	}
	m, err := plugin.Parse(mb)
	if err != nil || m.Name != name {
		return Loaded{}, ReasonBadManifest
	}
	for _, s := range m.Secrets {
		if _, ok := secrets[s]; !ok {
			return Loaded{}, ReasonMissingSecret
		}
	}
	wasm, err := readCapped(filepath.Join(pdir, name+".wasm"), o.maxModuleBytes)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Loaded{}, ReasonNoModule
	case errors.Is(err, errTooLarge):
		return Loaded{}, ReasonTooLarge
	case err != nil:
		return Loaded{}, ReasonLoadFailed
	}
	if plugin.FileSHA256(wasm) != m.SHA256 {
		return Loaded{}, ReasonHashMismatch
	}
	g, err := fetch.New(m, secrets, userAgent)
	if err != nil {
		return Loaded{}, ReasonBadSecret
	}
	lctx, cancel := context.WithTimeout(ctx, o.loadTimeout)
	defer cancel()
	p, err := o.load(lctx, cache, wasm, m.Limits)
	if err != nil {
		return Loaded{}, ReasonLoadFailed // the module's error text stays out of the node's output
	}
	return Loaded{Manifest: m, Plugin: p, Guard: g}, ""
}

var errTooLarge = errors.New("file over its size cap")

// readCapped reads path when its size is at most limit. The size is checked on the open file
// before any byte is read, and the read stops past limit in case the file grows.
func readCapped(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // G304: path is <dir>/plugins/<name> for a name plugin.ValidName passed
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if fi.Size() > limit {
		return nil, errTooLarge
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errTooLarge
	}
	return b, nil
}
