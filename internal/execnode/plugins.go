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

// loadedPlugin is one plugin ready to run: its manifest, its compiled module and its checked fetch.
type loadedPlugin struct {
	Manifest plugin.Manifest
	Plugin   *sandbox.Plugin
	Guard    *fetch.Guard
}

// skippedPlugin is one enabled plugin the node did not load, with a fixed reason. A reason holds no text
// from the module, the manifest or a secret.
type skippedPlugin struct{ Name, Reason string }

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
	// ReasonLoadTimeout is a load that ran past loadTimeout. The compile runs on and fills the
	// cache, so the node loads the plugin again at each recheck until it loads.
	ReasonLoadTimeout = "load ran past its deadline"
)

const (
	// maxModuleBytes caps a plugin's module. A minimal Go guest is 4.2 MiB (ADR 0022).
	maxModuleBytes = 64 << 20
	// maxManifestBytes caps a manifest file: its schema holds at most 16 384 bytes.
	maxManifestBytes = 64 << 10
	// loadTimeout bounds one sandbox.Load, which compiles the module.
	loadTimeout = 30 * time.Second
)

// loadOptions are loadPlugins' limits and its load function, which tests replace.
type loadOptions struct {
	maxModuleBytes int64
	loadTimeout    time.Duration
	load           func(ctx context.Context, c *sandbox.Cache, wasm []byte, lim plugin.Limits) (*sandbox.Plugin, error)
}

func defaultLoadOptions() loadOptions {
	return loadOptions{maxModuleBytes: maxModuleBytes, loadTimeout: loadTimeout, load: sandbox.Load}
}

// loadPlugins loads each enabled plugin from <dir>/plugins: a plugin loads when checkPlugin finds
// nothing wrong and the sandbox loads it within its deadline. userAgent is the User-Agent of the
// plugin's requests. Both lists are sorted by name; a plugin outside enabled is in neither.
func loadPlugins(ctx context.Context, dir string, enabled []string, secrets map[string]string, cache *sandbox.Cache, userAgent string, o loadOptions) ([]loadedPlugin, []skippedPlugin) {
	var loaded []loadedPlugin
	var skipped []skippedPlugin
	names := slices.Clone(enabled)
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		l, reason := loadPlugin(ctx, filepath.Join(dir, pluginsDir), name, secrets, cache, userAgent, o)
		if reason != "" {
			skipped = append(skipped, skippedPlugin{Name: name, Reason: reason})
			continue
		}
		loaded = append(loaded, l)
	}
	return loaded, skipped
}

// checked is what checkPlugin found in one plugin's files.
type checked struct {
	manifest plugin.Manifest
	wasm     []byte
	parsed   bool     // the manifest parses and names the plugin
	hashOK   bool     // the module is within the cap and hashes to the manifest's SHA-256
	missing  []string // secrets the manifest names that have no value
	refused  []string // secrets the manifest names whose value fetch.CheckSecret refuses
	reason   string   // the first reason a load stops at, or "" when the plugin can load
}

// checkPlugin reads <pdir>/<name>.json and <pdir>/<name>.wasm and checks them as a load does,
// short of the sandbox: the manifest parses and names the plugin, every secret it names has a value
// fetch takes, and the module is within maxModule and hashes to the manifest's SHA-256. reason is
// the first failure in that order. loadPlugins and ListPlugins both read it.
func checkPlugin(pdir, name string, secrets map[string]string, maxModule int64) checked {
	var c checked
	fail := func(reason string) {
		if c.reason == "" {
			c.reason = reason
		}
	}
	if !plugin.ValidName(name) {
		fail(ReasonBadManifest)
		return c
	}
	mb, err := readCapped(filepath.Join(pdir, name+".json"), maxManifestBytes)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		fail(ReasonNoManifest)
		return c
	case err != nil:
		fail(ReasonBadManifest)
		return c
	}
	m, err := plugin.Parse(mb)
	if err != nil || m.Name != name {
		fail(ReasonBadManifest)
		return c
	}
	c.manifest, c.parsed = m, true
	for _, s := range m.Secrets {
		v, ok := secrets[s]
		switch {
		case !ok:
			c.missing = append(c.missing, s)
		case fetch.CheckSecret(v) != nil:
			c.refused = append(c.refused, s)
		}
	}
	if len(c.missing) > 0 {
		fail(ReasonMissingSecret)
	}
	wasm, err := readCapped(filepath.Join(pdir, name+".wasm"), maxModule)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		fail(ReasonNoModule)
	case errors.Is(err, errTooLarge):
		fail(ReasonTooLarge)
	case err != nil:
		fail(ReasonLoadFailed)
	case plugin.FileSHA256(wasm) != m.SHA256:
		fail(ReasonHashMismatch)
	default:
		c.wasm, c.hashOK = wasm, true
	}
	if len(c.refused) > 0 {
		fail(ReasonBadSecret)
	}
	return c
}

func loadPlugin(ctx context.Context, pdir, name string, secrets map[string]string, cache *sandbox.Cache, userAgent string, o loadOptions) (loadedPlugin, string) {
	c := checkPlugin(pdir, name, secrets, o.maxModuleBytes)
	if c.reason != "" {
		return loadedPlugin{}, c.reason
	}
	g, err := fetch.New(c.manifest, secrets, userAgent)
	if err != nil {
		return loadedPlugin{}, ReasonBadSecret
	}
	lctx, cancel := context.WithTimeout(ctx, o.loadTimeout)
	defer cancel()
	p, err := o.load(lctx, cache, c.wasm, c.manifest.Limits)
	if err != nil {
		// The module's error text stays out of the node's output. A load that ran past its own
		// deadline, while ctx still runs, has its own reason: the node tries it again.
		if errors.Is(lctx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			return loadedPlugin{}, ReasonLoadTimeout
		}
		return loadedPlugin{}, ReasonLoadFailed
	}
	return loadedPlugin{Manifest: c.manifest, Plugin: p, Guard: g}, ""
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
