package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/execnode"
	"github.com/past5/communitytokens.org/internal/plugin"
)

var testToken = "cte_" + strings.Repeat("a", 26) + strings.Repeat("7", 26)

const testSecretValue = "operator-value-for-the-test-1234"

// exec runs the command with stdin and returns its exit code, stdout and stderr.
func execCmd(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(context.Background(), args, strings.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestEnroll(t *testing.T) {
	dir := t.TempDir()
	code, out, errOut := execCmd(t, testToken+"\n", "enroll", "--server", "https://communitytokens.org", "--dir", dir)
	if code != 0 {
		t.Fatalf("enroll exited %d: %s", code, errOut)
	}
	for _, s := range []string{out, errOut} {
		if strings.Contains(s, testToken) || strings.Contains(s, testToken[4:]) {
			t.Fatalf("the output holds the token: %q", s)
		}
	}
	c, err := execnode.LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Server != "https://communitytokens.org" || c.Token != testToken {
		t.Fatalf("config %+v", c)
	}
	fi, err := os.Stat(filepath.Join(dir, "config.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("config.json mode %v, %v; want 0600", fi.Mode().Perm(), err)
	}

	for _, server := range []string{"http://127.0.0.1:8080", "http://[::1]:8080", "http://localhost:8080"} {
		if code, _, errOut := execCmd(t, testToken+"\n", "enroll", "--server", server, "--dir", t.TempDir()); code != 0 {
			t.Errorf("enroll --server %s exited %d: %s", server, code, errOut)
		}
	}
	refused := []struct{ server, token string }{
		{"http://communitytokens.org", testToken},
		{"http://192.168.1.10:8080", testToken},
		{"ftp://communitytokens.org", testToken},
		{"https://user@communitytokens.org", testToken},
		{"https://communitytokens.org/path?q=1", testToken},
		{"https://communitytokens.org", strings.TrimPrefix(testToken, "cte_")},
		{"https://communitytokens.org", "ctk_" + testToken[4:]},
		{"https://communitytokens.org", "cte_short"},
		{"https://communitytokens.org", strings.ToUpper(testToken[:4]) + testToken[4:]},
		{"https://communitytokens.org", "cte_" + strings.ToUpper(testToken[4:])},
		{"https://communitytokens.org", ""},
	}
	for _, r := range refused {
		d := t.TempDir()
		code, out, errOut := execCmd(t, r.token+"\n", "enroll", "--server", r.server, "--dir", d)
		if code == 0 {
			t.Errorf("enroll --server %s with token %.6q... exited 0, want a refusal", r.server, r.token)
		}
		if r.token != "" && (strings.Contains(out+errOut, r.token)) {
			t.Errorf("the refusal shows the token: %q", out+errOut)
		}
		if _, err := os.Stat(filepath.Join(d, "config.json")); err == nil {
			t.Errorf("a refused enroll wrote config.json")
		}
	}
}

// enroll clears the pinned gateway key and keeps the enabled plugins.
func TestEnrollClearsPinnedKey(t *testing.T) {
	dir := t.TempDir()
	if err := execnode.SaveConfig(dir, execnode.Config{Server: "https://old.example.org", Token: "cte_" + strings.Repeat("B", 52),
		GatewayKey: "b2xka2V5", MaxCalls: 2, Enabled: []string{"echo_tool"}}); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := execCmd(t, testToken+"\n", "enroll", "--server", "https://communitytokens.org", "--dir", dir); code != 0 {
		t.Fatalf("enroll exited %d: %s", code, errOut)
	}
	c, err := execnode.LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.GatewayKey != "" || c.Token != testToken || c.Server != "https://communitytokens.org" || c.MaxCalls != 2 ||
		!slices.Equal(c.Enabled, []string{"echo_tool"}) {
		t.Fatalf("config after enroll %+v", c)
	}
}

func TestEnableDisable(t *testing.T) {
	dir := t.TempDir()
	if code, _, errOut := execCmd(t, testToken+"\n", "enroll", "--server", "https://communitytokens.org", "--dir", dir); code != 0 {
		t.Fatal(errOut)
	}
	for _, name := range []string{"echo_tool", "weather", "echo_tool"} {
		if code, _, errOut := execCmd(t, "", "enable", name, "--dir", dir); code != 0 {
			t.Fatalf("enable %s exited %d: %s", name, code, errOut)
		}
	}
	c, _ := execnode.LoadConfig(dir)
	if !slices.Equal(c.Enabled, []string{"echo_tool", "weather"}) {
		t.Fatalf("enabled %v", c.Enabled)
	}
	if code, _, errOut := execCmd(t, "", "disable", "echo_tool", "--dir", dir); code != 0 {
		t.Fatalf("disable exited %d: %s", code, errOut)
	}
	c, _ = execnode.LoadConfig(dir)
	if !slices.Equal(c.Enabled, []string{"weather"}) || c.Token != testToken {
		t.Fatalf("after disable: %+v", c)
	}
	for _, args := range [][]string{{"enable", "Bad-Name"}, {"enable", "ct_search"}, {"enable"}, {"disable"}, {"enable", "a", "b"}} {
		if code, _, _ := execCmd(t, "", append(args, "--dir", dir)...); code == 0 {
			t.Errorf("%v exited 0, want a refusal", args)
		}
	}
}

func TestSecret(t *testing.T) {
	dir := t.TempDir()
	code, out, errOut := execCmd(t, testSecretValue+"\n", "secret", "API_KEY", "--dir", dir)
	if code != 0 {
		t.Fatalf("secret exited %d: %s", code, errOut)
	}
	if strings.Contains(out+errOut, testSecretValue) {
		t.Fatalf("the output holds the secret: %q", out+errOut)
	}
	s, err := execnode.LoadSecrets(dir)
	if err != nil || s["API_KEY"] != testSecretValue {
		t.Fatalf("secrets %v, %v", len(s), err)
	}
	fi, err := os.Stat(filepath.Join(dir, "secrets.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("secrets.json mode %v, %v; want 0600", fi.Mode().Perm(), err)
	}
	for _, c := range []struct{ name, value string }{{"lower_case", testSecretValue}, {"API_KEY", ""}, {"API_KEY", "\n"},
		{"API_KEY", "ten-bytes!"}, {"API_KEY", " " + testSecretValue}, {"API_KEY", testSecretValue + "\t"}, {"API_KEY", "short words only here"}, {"API_KEY", "a\x01" + testSecretValue}} {
		if code, out, errOut := execCmd(t, c.value, "secret", c.name, "--dir", dir); code == 0 || strings.Contains(out+errOut, testSecretValue) {
			t.Errorf("secret %s with %d bytes exited %d", c.name, len(c.value), code)
		}
	}
}

func writePlugin(t *testing.T, dir, name, secret string, wasm []byte, sha string) {
	t.Helper()
	pd := filepath.Join(dir, "plugins")
	if err := os.MkdirAll(pd, 0o700); err != nil {
		t.Fatal(err)
	}
	hosts, names, limits := `[]`, `[]`, `{"timeout_ms":1000,"memory_mb":64,"max_result_bytes":1024}`
	if secret != "" {
		hosts = fmt.Sprintf(`[{"scheme":"https","host":"api.example.com","port":443,"methods":["GET"],"secret":%q,"secret_header":"X-Api-Key"}]`, secret)
		names = fmt.Sprintf(`[%q]`, secret)
		limits = `{"timeout_ms":1000,"memory_mb":64,"max_result_bytes":1024,"max_requests":1,"max_response_bytes":1024}`
	}
	m := fmt.Sprintf(`{"name":%q,"description":"A plugin.","input_schema":{"type":"object"},"sha256":%q,"hosts":%s,"secrets":%s,"limits":%s}`,
		name, sha, hosts, names, limits)
	if err := os.WriteFile(filepath.Join(pd, name+".json"), []byte(m), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pd, name+".wasm"), wasm, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPluginsList(t *testing.T) {
	dir := t.TempDir()
	wasm := []byte("module bytes")
	writePlugin(t, dir, "good_one", "API_KEY", wasm, plugin.FileSHA256(wasm))
	writePlugin(t, dir, "hash_off", "", wasm, strings.Repeat("0", 64))
	writePlugin(t, dir, "no_secret", "OTHER_KEY", wasm, plugin.FileSHA256(wasm))
	writePlugin(t, dir, "bad_secret", "SHORT_KEY", wasm, plugin.FileSHA256(wasm))
	if err := execnode.SaveConfig(dir, execnode.Config{Enabled: []string{"bad_secret", "good_one", "no_secret"}}); err != nil {
		t.Fatal(err)
	}
	if err := execnode.SaveSecrets(dir, map[string]string{"API_KEY": testSecretValue, "SHORT_KEY": "tooshort"}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := execCmd(t, "", "plugins", "--dir", dir)
	if code != 0 {
		t.Fatalf("plugins exited %d: %s", code, errOut)
	}
	if strings.Contains(out, testSecretValue) {
		t.Fatal("the list shows a secret's value")
	}
	rows := map[string][]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n")[1:] {
		f := strings.Fields(line)
		rows[f[0]] = f[1:]
	}
	want := map[string][]string{
		"good_one":   {"yes", "yes", "yes"},
		"hash_off":   {"no", "no", "yes"},
		"no_secret":  {"yes", "yes", "no"},
		"bad_secret": {"yes", "yes", "no"},
	}
	for name, cols := range want {
		if !slices.Equal(rows[name][:3], cols) {
			t.Errorf("%s: columns %v, want enabled, hash matches, secrets present = %v\n%s", name, rows[name], cols, out)
		}
	}
	if !strings.Contains(out, "OTHER_KEY") {
		t.Errorf("the list does not name the missing secret:\n%s", out)
	}
	if !strings.Contains(out, "SHORT_KEY: refused") || strings.Contains(out, "tooshort") {
		t.Errorf("the list does not name the refused secret, or shows its value:\n%s", out)
	}
}

func TestVersion(t *testing.T) {
	code, out, _ := execCmd(t, "", "version")
	if code != 0 || !strings.HasPrefix(out, "ct-exec ") {
		t.Fatalf("version = %d %q", code, out)
	}
}

func TestUsage(t *testing.T) {
	code, _, errOut := execCmd(t, "", "frobnicate")
	if code != 2 || !strings.Contains(errOut, "Usage:") || !strings.Contains(errOut, "ct-exec enroll") {
		t.Fatalf("an unknown command = %d %q", code, errOut)
	}
	if code, _, errOut := execCmd(t, ""); code != 2 || !strings.Contains(errOut, "Usage:") {
		t.Fatalf("no command = %d %q", code, errOut)
	}
	if code, out, _ := execCmd(t, "", "help"); code != 0 || !strings.Contains(out, "Usage:") {
		t.Fatalf("help = %d %q", code, out)
	}
}

// run on a directory with no configuration stops on a fatal error, so it exits with exitConfig and
// the unit's RestartPreventExitStatus keeps systemd from starting it again.
func TestRunNeedsEnrollment(t *testing.T) {
	code, _, errOut := execCmd(t, "", "run", "--dir", t.TempDir())
	if code != exitConfig || !strings.Contains(errOut, "enroll") {
		t.Fatalf("run with no configuration = %d %q, want exit %d", code, errOut, exitConfig)
	}
}

// A fatal error from the node exits 78 (EX_CONFIG); any other error exits 1.
func TestRunExitStatus(t *testing.T) {
	saved := runNode
	t.Cleanup(func() { runNode = saved })
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"a fatal error", fmt.Errorf("stopped: %w", execnode.ErrFatal), 78},
		{"another error", errors.New("the socket broke"), 1},
		{"no error", nil, 0},
	}
	for _, c := range cases {
		runNode = func(context.Context, execnode.Env) error { return c.err }
		if code, _, errOut := execCmd(t, "", "run", "--dir", t.TempDir()); code != c.want {
			t.Errorf("%s: run exited %d (%q), want %d", c.name, code, errOut, c.want)
		}
	}
}
