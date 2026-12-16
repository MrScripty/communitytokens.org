package execnode

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/plugin"
	"github.com/past5/communitytokens.org/internal/sandbox"
)

// The sandbox's test plugin, built once per test binary. sharedCache keeps its compiled code in
// the folder internal/sandbox's tests use, so a warm run loads it in place of the compile, which
// takes about 11 s under -race.
var (
	testPluginWasm []byte
	sharedCache    *sandbox.Cache
)

func TestMain(m *testing.M) { os.Exit(runMain(m)) }

func runMain(m *testing.M) int {
	dir, err := os.MkdirTemp("", "execnode-guest-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "ABORTED: temp dir:", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out := filepath.Join(dir, "testplugin.wasm")
	// -buildvcs=false keeps the commit out of the module, so its bytes and its compile cache entry
	// stay the same from one commit to the next.
	cmd := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", out, "../sandbox/testdata/testplugin") //nolint:gosec // G204: out is this run's temporary file and the package is the sandbox's test plugin
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if msg, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "ABORTED: building the test plugin: %v: %s\n", err, msg)
		return 1
	}
	if testPluginWasm, err = os.ReadFile(out); err != nil { //nolint:gosec // G304: out is the file go build wrote in this run's temporary directory
		fmt.Fprintln(os.Stderr, "ABORTED: reading the test plugin:", err)
		return 1
	}
	base, err := os.UserCacheDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "ABORTED: the user's cache folder:", err)
		return 1
	}
	if sharedCache, err = sandbox.NewCacheDir(filepath.Join(base, "communitytokens.org", "wazero")); err != nil {
		fmt.Fprintln(os.Stderr, "ABORTED: the compile cache:", err)
		return 1
	}
	// Compile once into the shared cache, so each test's load takes milliseconds, under -race too.
	p, err := sandbox.Load(ctx, sharedCache, testPluginWasm, plugin.Limits{TimeoutMS: 1000, MemoryMB: 64, MaxResultBytes: 1024})
	if err != nil {
		fmt.Fprintln(os.Stderr, "ABORTED: compiling the test plugin:", err)
		return 1
	}
	_ = p.Close(ctx)
	return m.Run()
}

const testSecret = "s3cret-VALUE-0123456789"

// manifestJSON is a manifest for the test plugin under name. With secret set it names one host
// whose requests carry the operator's value of that secret.
func manifestJSON(name, sha, secret string) string {
	if secret == "" {
		return fmt.Sprintf(`{"name":%q,"description":"The test plugin.","input_schema":{"type":"object"},"sha256":%q,`+
			`"hosts":[],"secrets":[],"limits":{"timeout_ms":30000,"memory_mb":64,"max_result_bytes":262144}}`, name, sha)
	}
	return fmt.Sprintf(`{"name":%q,"description":"The test plugin.","input_schema":{"type":"object"},"sha256":%q,`+
		`"hosts":[{"scheme":"https","host":"api.example.com","port":443,"methods":["GET"],"secret":%q,"secret_header":"X-Api-Key"}],`+
		`"secrets":[%q],"limits":{"timeout_ms":30000,"memory_mb":64,"max_result_bytes":262144,"max_requests":1,"max_response_bytes":1000}}`, name, sha, secret, secret)
}

// installPlugin writes the test plugin's module and a manifest under name into dir/plugins.
func installPlugin(t *testing.T, dir, name, secret string) {
	t.Helper()
	writePluginFiles(t, dir, name, testPluginWasm, manifestJSON(name, plugin.FileSHA256(testPluginWasm), secret))
}

func writePluginFiles(t *testing.T, dir, name string, wasm []byte, manifest string) {
	t.Helper()
	pd := filepath.Join(dir, "plugins")
	if err := os.MkdirAll(pd, 0o700); err != nil {
		t.Fatal(err)
	}
	if wasm != nil {
		if err := os.WriteFile(filepath.Join(pd, name+".wasm"), wasm, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if manifest != "" {
		if err := os.WriteFile(filepath.Join(pd, name+".json"), []byte(manifest), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func closeLoaded(t *testing.T, ls []loadedPlugin) {
	t.Helper()
	t.Cleanup(func() {
		for _, l := range ls {
			_ = l.Plugin.Close(context.Background())
		}
	})
}

func TestLoadPlugins(t *testing.T) {
	dir := t.TempDir()
	installPlugin(t, dir, "good_one", "")
	installPlugin(t, dir, "with_secret", "API_KEY")
	installPlugin(t, dir, "not_enabled", "")
	writePluginFiles(t, dir, "no_manifest", testPluginWasm, "")
	writePluginFiles(t, dir, "bad_manifest", testPluginWasm, `{"name":"bad_manifest"}`)
	writePluginFiles(t, dir, "wrong_name", testPluginWasm, manifestJSON("other_name", plugin.FileSHA256(testPluginWasm), ""))
	writePluginFiles(t, dir, "no_module", nil, manifestJSON("no_module", plugin.FileSHA256(testPluginWasm), ""))
	writePluginFiles(t, dir, "hash_off", testPluginWasm, manifestJSON("hash_off", strings.Repeat("0", 64), ""))
	installPlugin(t, dir, "secret_gone", "GONE_KEY")
	installPlugin(t, dir, "secret_short", "SHORT_KEY")
	notWasm := []byte("not a module")
	writePluginFiles(t, dir, "not_wasm", notWasm, manifestJSON("not_wasm", plugin.FileSHA256(notWasm), ""))

	enabled := []string{"good_one", "with_secret", "no_manifest", "bad_manifest", "wrong_name", "no_module",
		"hash_off", "secret_gone", "secret_short", "not_wasm", "Bad-Name"}
	secrets := map[string]string{"API_KEY": testSecret, "SHORT_KEY": "short"}
	loaded, skipped := loadPlugins(t.Context(), dir, enabled, secrets, sharedCache, "ct-exec/test", defaultLoadOptions())
	closeLoaded(t, loaded)

	var names []string
	for _, l := range loaded {
		names = append(names, l.Manifest.Name)
		if l.Plugin == nil || l.Guard == nil {
			t.Fatalf("%s loaded without its plugin or guard", l.Manifest.Name)
		}
	}
	if want := []string{"good_one", "with_secret"}; !slices.Equal(names, want) {
		t.Fatalf("loaded %v, want %v", names, want)
	}
	want := []skippedPlugin{
		{"Bad-Name", ReasonBadManifest},
		{"bad_manifest", ReasonBadManifest},
		{"hash_off", ReasonHashMismatch},
		{"no_manifest", ReasonNoManifest},
		{"no_module", ReasonNoModule},
		{"not_wasm", ReasonLoadFailed},
		{"secret_gone", ReasonMissingSecret},
		{"secret_short", ReasonBadSecret},
		{"wrong_name", ReasonBadManifest},
	}
	if !slices.Equal(skipped, want) {
		t.Fatalf("skipped\n %v\nwant\n %v", skipped, want)
	}
	r, err := loaded[0].Plugin.Call(t.Context(), []byte(`{"do":"echo","text":"hi"}`), loaded[0].Guard.Session())
	if err != nil || r.Text != "hi" {
		t.Fatalf("the loaded plugin answered %+v, %v", r, err)
	}
}

// loadPlugins reads the operator's secrets map for every plugin.
func TestLoadPluginsMissingSecret(t *testing.T) {
	dir := t.TempDir()
	installPlugin(t, dir, "with_secret", "API_KEY")
	loaded, skipped := loadPlugins(t.Context(), dir, []string{"with_secret"}, map[string]string{}, sharedCache, "ct-exec/test", defaultLoadOptions())
	closeLoaded(t, loaded)
	if len(loaded) != 0 || !slices.Equal(skipped, []skippedPlugin{{"with_secret", ReasonMissingSecret}}) {
		t.Fatalf("loaded %d, skipped %v", len(loaded), skipped)
	}
	loaded, skipped = loadPlugins(t.Context(), dir, []string{"with_secret", "with_secret"}, map[string]string{"API_KEY": testSecret}, sharedCache, "ct-exec/test", defaultLoadOptions())
	closeLoaded(t, loaded)
	if len(loaded) != 1 || len(skipped) != 0 {
		t.Fatalf("a name enabled twice: loaded %d, skipped %v", len(loaded), skipped)
	}
}

// A module over the size cap is refused from its size, before the node reads it.
func TestLoadPluginsSizeCap(t *testing.T) {
	dir := t.TempDir()
	installPlugin(t, dir, "big_one", "")
	opts := defaultLoadOptions()
	opts.maxModuleBytes = int64(len(testPluginWasm)) - 1
	reads := 0
	opts.load = func(ctx context.Context, c *sandbox.Cache, wasm []byte, lim plugin.Limits) (*sandbox.Plugin, error) {
		reads++
		return sandbox.Load(ctx, c, wasm, lim)
	}
	loaded, skipped := loadPlugins(t.Context(), dir, []string{"big_one"}, nil, sharedCache, "ct-exec/test", opts)
	closeLoaded(t, loaded)
	if len(loaded) != 0 || !slices.Equal(skipped, []skippedPlugin{{"big_one", ReasonTooLarge}}) || reads != 0 {
		t.Fatalf("loaded %d, skipped %v, loads %d; want the module refused before a load", len(loaded), skipped, reads)
	}
	if defaultLoadOptions().maxModuleBytes < int64(len(testPluginWasm)) {
		t.Fatalf("the default cap %d refuses the test plugin of %d bytes", defaultLoadOptions().maxModuleBytes, len(testPluginWasm))
	}
}

// Load runs under a deadline, and a load past it reports the fixed reason alone.
func TestLoadPluginsDeadlineAndFixedReason(t *testing.T) {
	dir := t.TempDir()
	installPlugin(t, dir, "slow_one", "")
	opts := defaultLoadOptions()
	opts.loadTimeout = 50 * time.Millisecond
	const marker = "MODULE-ERROR-TEXT"
	var hadDeadline bool
	opts.load = func(ctx context.Context, _ *sandbox.Cache, _ []byte, _ plugin.Limits) (*sandbox.Plugin, error) {
		_, hadDeadline = ctx.Deadline()
		select {
		case <-ctx.Done():
			return nil, errors.New(marker + ": " + ctx.Err().Error())
		case <-time.After(10 * time.Second):
			return nil, errors.New("the load ran past its deadline")
		}
	}
	start := time.Now()
	loaded, skipped := loadPlugins(t.Context(), dir, []string{"slow_one"}, nil, sharedCache, "ct-exec/test", opts)
	if !hadDeadline {
		t.Fatal("the load's context had no deadline")
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the load took %v; the deadline did not end it", took)
	}
	if len(loaded) != 0 || !slices.Equal(skipped, []skippedPlugin{{"slow_one", ReasonLoadTimeout}}) {
		t.Fatalf("loaded %d, skipped %v", len(loaded), skipped)
	}
	if strings.Contains(fmt.Sprint(skipped), marker) {
		t.Fatalf("skipped %v holds the module's error text", skipped)
	}
}

// The load deadline holds with the real sandbox.Load: with a fresh cache the test plugin's compile
// takes far longer than 1 ms, and the plugin is skipped within 500 ms.
func TestLoadPluginsRealLoadDeadline(t *testing.T) {
	dir := t.TempDir()
	installPlugin(t, dir, "slow_one", "")
	opts := defaultLoadOptions()
	opts.loadTimeout = time.Millisecond
	start := time.Now()
	loaded, skipped := loadPlugins(t.Context(), dir, []string{"slow_one"}, nil, sandbox.NewCache(), "ct-exec/test", opts)
	took := time.Since(start)
	closeLoaded(t, loaded)
	if len(loaded) != 0 || !slices.Equal(skipped, []skippedPlugin{{"slow_one", ReasonLoadTimeout}}) {
		t.Fatalf("loaded %d, skipped %v after %v; want slow_one skipped with %q", len(loaded), skipped, took, ReasonLoadTimeout)
	}
	if took > 500*time.Millisecond {
		t.Fatalf("the load answered after %v, want within 500 ms", took)
	}
}
