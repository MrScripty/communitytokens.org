package execnode

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := Config{Server: "https://communitytokens.org", Token: "cte_" + strings.Repeat("A", 52),
		GatewayKey: "a2V5", MaxCalls: 3, Enabled: []string{"echo_tool", "other_tool"}}
	if err := SaveConfig(dir, want); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	got, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("LoadConfig = %+v, want %+v", got, want)
	}
}

// A reader that runs while SaveConfig writes sees the old file or the new one whole.
func TestConfigReaderNeverSeesHalfAFile(t *testing.T) {
	dir := t.TempDir()
	small := Config{Server: "https://communitytokens.org", Token: "cte_small"}
	big := Config{Server: "https://communitytokens.org", Token: "cte_big", Enabled: make([]string, 2000)}
	for i := range big.Enabled {
		big.Enabled[i] = "plugin_name_that_is_long"
	}
	if err := SaveConfig(dir, small); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	bad := make(chan error, 1)
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			c, err := LoadConfig(dir)
			if err == nil && c.Token != small.Token && c.Token != big.Token {
				err = errors.New("unknown token " + c.Token)
			}
			if err == nil && c.Token == big.Token && len(c.Enabled) != len(big.Enabled) {
				err = errors.New("a partial enabled list")
			}
			if err != nil {
				select {
				case bad <- err:
				default:
				}
				return
			}
		}
	})
	for i := range 200 {
		c := small
		if i%2 == 0 {
			c = big
		}
		if err := SaveConfig(dir, c); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
	select {
	case err := <-bad:
		t.Fatalf("a reader saw a half-written config: %v", err)
	default:
	}
}

func TestLoadConfigMissing(t *testing.T) {
	_, err := LoadConfig(t.TempDir())
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("LoadConfig on an empty dir: %v, want fs.ErrNotExist", err)
	}
}

// config.json goes through privfile: a file that others can read is refused.
func TestLoadConfigRefusesLooseMode(t *testing.T) {
	dir := t.TempDir()
	if err := SaveConfig(dir, Config{Server: "https://communitytokens.org", Token: "cte_x"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "config.json"), 0o644); err != nil { //nolint:gosec // G302: the test sets the loose mode the loader must refuse
		t.Fatal(err)
	}
	if _, err := LoadConfig(dir); err == nil {
		t.Fatal("LoadConfig took a config.json that others can read")
	}
}

func TestLoadSecretsMissingIsEmpty(t *testing.T) {
	got, err := LoadSecrets(t.TempDir())
	if err != nil || len(got) != 0 {
		t.Fatalf("LoadSecrets with no file = %v, %v; want an empty map", got, err)
	}
}

func TestSecretsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if err := SaveSecrets(dir, map[string]string{"API_KEY": testSecret}); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSecrets(dir)
	if err != nil || got["API_KEY"] != testSecret {
		t.Fatalf("LoadSecrets = %v, %v", got, err)
	}
}

// TestLoadConfigParseErrorQuotesNothing: config.json holds the node token, so a parse failure
// answers a fixed text that carries none of the file, whatever the decoder would have quoted.
func TestLoadConfigParseErrorQuotesNothing(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"a stray character", `{"token":"cte_x" Q}`},
		{"a stray word", `{"token":"cte_x", "server": ZZMARKER}`},
		{"a wrong type", `{"token": 12345678, "server": "https://x"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := LoadConfig(dir)
			if err == nil {
				t.Fatal("LoadConfig took a file that does not parse")
			}
			if got, want := err.Error(), "config.json: does not parse"; got != want {
				t.Fatalf("error = %q, want %q", got, want)
			}
		})
	}
}
