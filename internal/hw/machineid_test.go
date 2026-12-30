package hw

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testMachine = "0123456789abcdef0123456789abcdef"

// TestMachineIDForm: a machine id is 32 hex digits, with or without a UUID's hyphens, read in lower
// case. What is empty, in another form or one digit throughout, as faulty firmware gives, names no
// computer, and the refusal does not repeat it.
func TestMachineIDForm(t *testing.T) {
	for raw, want := range map[string]string{
		testMachine + "\n":                          testMachine,
		"01234567-89AB-CDEF-0123-456789ABCDEF":      testMachine,
		" 01234567-89ab-cdef-0123-456789abcdef\r\n": testMachine,
		"":                                     "",
		"\n":                                   "",
		"uninitialized\n":                      "", // systemd's word before the first boot
		testMachine[:31]:                       "",
		testMachine + "0":                      "",
		testMachine + "\n" + testMachine:       "",
		strings.Repeat("g", 32):                "",
		strings.Repeat("0", 32):                "",
		"FFFFFFFF-FFFF-FFFF-FFFF-FFFFFFFFFFFF": "",
	} {
		got, err := machineID(raw)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("machineID(%q) = %q, %v; want %q", raw, got, err, want)
		}
		if s := strings.TrimSpace(raw); err != nil && s != "" && strings.Contains(err.Error(), s) {
			t.Errorf("machineID(%q): the error repeats it: %v", raw, err)
		}
	}
}

// TestLinuxMachineID: the id is /etc/machine-id's. In a container it counts as none, since every
// copy of an image that holds one shares it, and so does a file that is missing, empty or not yet
// filled in.
func TestLinuxMachineID(t *testing.T) {
	const etc = "etc/machine-id"
	for name, c := range map[string]struct {
		files map[string]string
		env   map[string]string
		want  string
	}{
		"a computer":        {files: map[string]string{etc: testMachine + "\n"}, want: testMachine},
		"no file":           {},
		"an empty file":     {files: map[string]string{etc: ""}},
		"before first boot": {files: map[string]string{etc: "uninitialized\n"}},
		"Docker":            {files: map[string]string{etc: testMachine, ".dockerenv": ""}},
		"Podman":            {files: map[string]string{etc: testMachine, "run/.containerenv": ""}},
		"systemd-nspawn":    {files: map[string]string{etc: testMachine, "run/systemd/container": "systemd-nspawn\n"}},
		"Kubernetes":        {files: map[string]string{etc: testMachine}, env: map[string]string{"KUBERNETES_SERVICE_HOST": "10.0.0.1"}},
		"another runtime":   {files: map[string]string{etc: testMachine}, env: map[string]string{"container": "lxc"}},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for f, body := range c.files {
				p := filepath.Join(root, filepath.FromSlash(f))
				if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := linuxMachineID(root, func(k string) string { return c.env[k] })
			if got != c.want || (err == nil) != (c.want != "") {
				t.Fatalf("%q, %v; want %q", got, err, c.want)
			}
		})
	}
}

// TestParseIORegUUID: the platform UUID is read from ioreg's entry for the Mac, and nothing else is.
func TestParseIORegUUID(t *testing.T) {
	const out = `+-o J616sAP  <class IOPlatformExpertDevice, id 0x100000227, registered, matched, active, busy 0 (58190 ms), retain 40>
    {
      "manufacturer" = <"Apple Inc.">
      "IOPlatformSerialNumber" = "C02XXXXXXXXX"
      "IOPlatformUUID" = "01234567-89AB-CDEF-0123-456789ABCDEF"
      "model" = <"Mac16,8">
    }
`
	if got := parseIORegUUID(out); got != "01234567-89AB-CDEF-0123-456789ABCDEF" {
		t.Errorf("got %q", got)
	}
	for _, bad := range []string{"", "ioreg: error\n", `"IOPlatformUUID" = `, `"IOPlatformUUID" = "`} {
		if got := parseIORegUUID(bad); got != "" {
			t.Errorf("parseIORegUUID(%q) = %q, want none", bad, got)
		}
	}
}
