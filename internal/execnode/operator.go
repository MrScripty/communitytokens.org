package execnode

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/past5/communitytokens.org/internal/plugin"
)

// tokenRe is a node token: cte_ and 52 base32 characters (ADR 0020).
var tokenRe = regexp.MustCompile(`^cte_[A-Za-z2-7]{52}$`)

// ValidToken reports whether token has the node token's form.
func ValidToken(token string) bool { return tokenRe.MatchString(token) }

// CheckServer returns the gateway URL the node dials: an https URL, or an http one whose host is a
// loopback address or localhost, with no user, path other than "/", query or fragment. The result
// has no trailing slash.
func CheckServer(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" ||
		(u.Path != "" && u.Path != "/") {
		return "", errors.New("the server must be a URL such as https://communitytokens.org, with no path, query or user")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !loopbackHost(u.Hostname()) {
			return "", errors.New("an http server must be on this computer (127.0.0.1, ::1 or localhost); use https")
		}
	default:
		return "", errors.New("the server must start with https://")
	}
	return u.Scheme + "://" + u.Host, nil
}

func loopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Enroll saves server and token into the configuration in dir and clears the pinned gateway key,
// so the next welcome pins the gateway's key again (ADR 0020, "Rotation"). The enabled plugins and
// max_calls stay.
func Enroll(dir, server, token string) error {
	s, err := CheckServer(server)
	if err != nil {
		return err
	}
	if !ValidToken(token) {
		return errors.New("the node token must be cte_ followed by 52 base32 characters, as the steward gave it")
	}
	c, err := loadOrEmpty(dir)
	if err != nil {
		return err
	}
	c.Server, c.Token, c.GatewayKey = s, token, ""
	return SaveConfig(dir, c)
}

// loadOrEmpty reads the configuration, or an empty one when there is none yet.
func loadOrEmpty(dir string) (Config, error) {
	c, err := LoadConfig(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, nil
	}
	return c, err
}

// Enable switches the plugin name on. It reports whether the name was already on.
func Enable(dir, name string) (bool, error) {
	if !plugin.ValidName(name) {
		return false, fmt.Errorf("%q is not a plugin name: it matches ^[a-z][a-z0-9_]{2,47}$ and does not start with ct_", name)
	}
	c, err := loadOrEmpty(dir)
	if err != nil {
		return false, err
	}
	if slices.Contains(c.Enabled, name) {
		return true, nil
	}
	c.Enabled = append(c.Enabled, name)
	return false, SaveConfig(dir, c)
}

// Disable switches the plugin name off. It reports whether the name was on.
func Disable(dir, name string) (bool, error) {
	c, err := loadOrEmpty(dir)
	if err != nil {
		return false, err
	}
	if !slices.Contains(c.Enabled, name) {
		return false, nil
	}
	c.Enabled = slices.DeleteFunc(c.Enabled, func(n string) bool { return n == name })
	return true, SaveConfig(dir, c)
}

// SetSecret saves the operator's value for the secret name. The value is refused when it is empty
// or holds a line break; fetch checks the rest when a plugin loads.
func SetSecret(dir, name, value string) error {
	if !plugin.ValidSecretName(name) {
		return fmt.Errorf("%q is not a secret name: it matches ^[A-Z][A-Z0-9_]{1,47}$", name)
	}
	if value == "" || strings.ContainsAny(value, "\r\n") {
		return errors.New("the secret's value is empty or holds a line break")
	}
	s, err := LoadSecrets(dir)
	if err != nil {
		return err
	}
	s[name] = value
	return SaveSecrets(dir, s)
}

// PluginStatus is one plugin in the node's directory, as `ct-exec plugins` lists it.
type PluginStatus struct {
	Name     string
	Enabled  bool
	HashOK   bool     // the manifest parses, names the plugin, and the module hashes to its SHA-256
	Missing  []string // the secrets the manifest names that have no value
	Manifest bool     // the manifest parses and names the plugin
}

// ListPlugins describes every plugin with a file in <dir>/plugins and every enabled name, sorted
// by name. It loads no module.
func ListPlugins(dir string, enabled []string, secrets map[string]string) ([]PluginStatus, error) {
	pdir := filepath.Join(dir, pluginsDir)
	names := slices.Clone(enabled)
	entries, err := os.ReadDir(pdir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		for _, ext := range []string{".json", ".wasm"} {
			if n, ok := strings.CutSuffix(e.Name(), ext); ok && plugin.ValidName(n) {
				names = append(names, n)
			}
		}
	}
	slices.Sort(names)
	out := []PluginStatus{}
	for _, name := range slices.Compact(names) {
		st := PluginStatus{Name: name, Enabled: slices.Contains(enabled, name)}
		if plugin.ValidName(name) {
			describe(pdir, &st, secrets)
		}
		out = append(out, st)
	}
	return out, nil
}

func describe(pdir string, st *PluginStatus, secrets map[string]string) {
	mb, err := readCapped(filepath.Join(pdir, st.Name+".json"), maxManifestBytes)
	if err != nil {
		return
	}
	m, err := plugin.Parse(mb)
	if err != nil || m.Name != st.Name {
		return
	}
	st.Manifest = true
	for _, s := range m.Secrets {
		if _, ok := secrets[s]; !ok {
			st.Missing = append(st.Missing, s)
		}
	}
	wasm, err := readCapped(filepath.Join(pdir, st.Name+".wasm"), maxModuleBytes)
	st.HashOK = err == nil && plugin.FileSHA256(wasm) == m.SHA256
}
