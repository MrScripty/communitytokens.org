package hw

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// MachineID (machineid_GOOS.go) reads the operating system's id of this computer, as 32 lowercase
// hex digits. Any account may read it, with no prompt. It is this computer's secret: ct-agent hashes
// it for one gateway (ADR 0076) and neither sends, prints nor saves it, so no error here repeats it.

var machineIDRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

// machineID reads raw, 32 hex digits with or without a UUID's hyphens. One digit throughout is what
// some firmware gives in place of an id.
func machineID(raw string) (string, error) {
	id := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), "-", ""))
	switch {
	case id == "":
		return "", errors.New("the machine id is empty")
	case !machineIDRE.MatchString(id) || strings.Count(id, id[:1]) == len(id):
		return "", errors.New("the machine id is in no form ct-agent knows")
	}
	return id, nil
}

// linuxMachineID reads etc/machine-id under root, the file system's. It gives none in a container it
// recognizes, where the file may come from the image: every computer that runs the image would then
// share it.
func linuxMachineID(root string, getenv func(string) string) (string, error) {
	inContainer := getenv("KUBERNETES_SERVICE_HOST") != "" || getenv("container") != ""         // the second is systemd's convention, which other runtimes follow
	for _, mark := range []string{".dockerenv", "run/.containerenv", "run/systemd/container"} { // Docker's, Podman's, and systemd's for the others
		if _, err := os.Stat(filepath.Join(root, mark)); err == nil {
			inContainer = true
		}
	}
	if inContainer {
		return "", errors.New("in a container, the machine id may be the image's")
	}
	b, err := os.ReadFile(filepath.Join(root, "etc/machine-id")) //nolint:gosec // G304: root is / but in tests
	if err != nil {
		return "", fmt.Errorf("read the machine id: %w", err)
	}
	return machineID(string(b))
}

// parseIORegUUID finds IOPlatformUUID in the output of `ioreg -rd1 -c IOPlatformExpertDevice`, "" when
// it is not there.
func parseIORegUUID(out string) string {
	for line := range strings.Lines(out) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), `"IOPlatformUUID" = "`); ok {
			if id, ok := strings.CutSuffix(v, `"`); ok {
				return id
			}
		}
	}
	return ""
}
