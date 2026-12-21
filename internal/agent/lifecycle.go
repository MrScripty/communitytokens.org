package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	darwinServiceLabel = "org.communitytokens.agent"
	linuxServiceName   = "ct-agent.service"
	stopWait           = 5 * time.Second
	stopPollEvery      = 25 * time.Millisecond
)

// parseLockHolder parses a lock file's "PID [BOX]" line.
func parseLockHolder(s string) (pid int, box string) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return 0, ""
	}
	if n, err := strconv.Atoi(fields[0]); err == nil && n > 0 {
		pid = n
	}
	if len(fields) >= 2 && validBox(fields[1]) {
		box = fields[1]
	}
	return pid, box
}

// Stop finds the ct-agent run process holding the configuration's lock file and asks it to shut
// down cleanly. When no agent is running for that configuration, Stop prints a clear message and
// returns nil.
func Stop(ctx context.Context, env Env) error {
	env, err := env.withDefaults()
	if err != nil {
		return err
	}
	stopped, err := stopRunning(ctx, env)
	if err != nil {
		return err
	}
	if !stopped {
		env.printf("ct-agent is not running for %s.\n", env.ConfigPath)
	}
	return nil
}

// stopRunning sends a stop signal to an active lock holder and waits briefly for the lock to
// release. It reports whether a running agent was found and stopped.
func stopRunning(ctx context.Context, env Env) (bool, error) {
	lockPath := env.ConfigPath + ".lock"
	pid, box, running, err := lockHolder(lockPath)
	if err != nil {
		return false, fmt.Errorf("checking %s: %w", lockPath, err)
	}
	if !running {
		return false, nil
	}
	if pid <= 0 {
		return false, fmt.Errorf("%s is locked by a running ct-agent, whose process id could not be read", lockPath)
	}
	if err := stopProcess(pid); err != nil {
		return false, fmt.Errorf("stopping ct-agent (process %d): %w", pid, err)
	}
	deadline := env.Now().Add(stopWait)
	for {
		_, _, stillRunning, err := lockHolder(lockPath)
		if err != nil || !stillRunning {
			if box != "" {
				env.printf("Stopped ct-agent for %s (process %d).\n", box, pid)
			} else {
				env.printf("Stopped ct-agent (process %d).\n", pid)
			}
			return true, nil
		}
		if !env.Now().Before(deadline) {
			return false, fmt.Errorf("sent stop signal to ct-agent (process %d), which is still shutting down", pid)
		}
		if err := env.Sleep(ctx, stopPollEvery); err != nil {
			return false, err
		}
	}
}

// serviceUnitPath returns the user-level launchd or systemd service file path for goos under home.
func serviceUnitPath(goos, home string) (string, error) {
	switch goos {
	case "darwin":
		return filepath.Join(home, "Library", "LaunchAgents", darwinServiceLabel+".plist"), nil
	case "linux":
		return filepath.Join(home, ".config", "systemd", "user", linuxServiceName), nil
	default:
		return "", fmt.Errorf("ct-agent service supports macOS (launchd) and Linux (systemd user units); this system is %s", goos)
	}
}

// xmlEscape escapes text for an XML element body.
func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// systemdQuote quotes an ExecStart argument when it holds whitespace or quotes.
func systemdQuote(s string) string {
	if !strings.ContainsAny(s, " \t\"'\\") {
		return s
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`
}

// renderServiceUnit formats the opt-in user service unit for macOS or Linux.
func renderServiceUnit(goos, binPath, configPath, logPath string) (string, error) {
	args := []string{binPath, "run"}
	if configPath != "" {
		args = append(args, "--config", configPath)
	}
	switch goos {
	case "darwin":
		var b strings.Builder
		b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
		b.WriteString("<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n")
		b.WriteString("<plist version=\"1.0\">\n")
		b.WriteString("<dict>\n")
		b.WriteString("  <key>Label</key>\n")
		fmt.Fprintf(&b, "  <string>%s</string>\n", xmlEscape(darwinServiceLabel))
		b.WriteString("  <key>ProgramArguments</key>\n")
		b.WriteString("  <array>\n")
		for _, a := range args {
			fmt.Fprintf(&b, "    <string>%s</string>\n", xmlEscape(a))
		}
		b.WriteString("  </array>\n")
		b.WriteString("  <key>RunAtLoad</key>\n")
		b.WriteString("  <true/>\n")
		b.WriteString("  <key>KeepAlive</key>\n")
		b.WriteString("  <dict>\n")
		b.WriteString("    <key>SuccessfulExit</key>\n")
		b.WriteString("    <false/>\n")
		b.WriteString("  </dict>\n")
		if logPath != "" {
			b.WriteString("  <key>StandardOutPath</key>\n")
			fmt.Fprintf(&b, "  <string>%s</string>\n", xmlEscape(logPath))
			b.WriteString("  <key>StandardErrorPath</key>\n")
			fmt.Fprintf(&b, "  <string>%s</string>\n", xmlEscape(logPath))
		}
		b.WriteString("</dict>\n")
		b.WriteString("</plist>\n")
		return b.String(), nil
	case "linux":
		quoted := make([]string, len(args))
		for i, a := range args {
			quoted[i] = systemdQuote(a)
		}
		var b strings.Builder
		b.WriteString("[Unit]\n")
		b.WriteString("Description=Community Tokens Agent\n")
		b.WriteString("After=network-online.target\n\n")
		b.WriteString("[Service]\n")
		b.WriteString("Type=simple\n")
		fmt.Fprintf(&b, "ExecStart=%s\n", strings.Join(quoted, " "))
		b.WriteString("Restart=on-failure\n")
		b.WriteString("RestartSec=5\n\n")
		b.WriteString("[Install]\n")
		b.WriteString("WantedBy=default.target\n")
		return b.String(), nil
	default:
		return "", fmt.Errorf("ct-agent service supports macOS (launchd) and Linux (systemd user units); this system is %s", goos)
	}
}

// ServiceInstall writes an opt-in user launchd agent (macOS) or systemd user unit (Linux) for
// ct-agent run and prints the command to enable or load it.
func ServiceInstall(env Env, binPath string) error {
	explicitConfig := env.ConfigPath
	env, err := env.withDefaults()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	unitPath, err := serviceUnitPath(runtime.GOOS, home)
	if err != nil {
		return err
	}
	if binPath == "" {
		binPath = "ct-agent"
	}
	logPath := filepath.Join(filepath.Dir(env.ConfigPath), "ct-agent.log")
	content, err := renderServiceUnit(runtime.GOOS, binPath, explicitConfig, logPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil { //nolint:gosec // G301: LaunchAgents and systemd/user are standard 0755 user directories
		return err
	}
	if err := os.WriteFile(unitPath, []byte(content), 0o644); err != nil { //nolint:gosec // G306: service unit holds no secret and launchd/systemd expect 0644
		return err
	}
	switch runtime.GOOS {
	case "darwin":
		env.printf("Wrote launchd agent: %s\n", unitPath)
		env.printf("Load it with: launchctl load -w %s\n", unitPath)
	case "linux":
		env.printf("Wrote systemd user unit: %s\n", unitPath)
		env.printf("Enable and start it with: systemctl --user daemon-reload && systemctl --user enable --now %s\n", linuxServiceName)
	}
	return nil
}

// ServiceRemove deletes the user launchd agent (macOS) or systemd user unit (Linux) and prints the
// unload or disable command. Removing an absent unit succeeds cleanly.
func ServiceRemove(env Env) error {
	env, err := env.withDefaults()
	if err != nil {
		return err
	}
	removed, unitPath, err := removeServiceUnit(env)
	if err != nil {
		return err
	}
	if !removed {
		env.printf("User service unit not found at %s.\n", unitPath)
	}
	return nil
}

func removeServiceUnit(env Env) (removed bool, unitPath string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return false, "", err
	}
	unitPath, err = serviceUnitPath(runtime.GOOS, home)
	if err != nil {
		return false, "", err
	}
	if err := os.Remove(unitPath); errors.Is(err, fs.ErrNotExist) {
		return false, unitPath, nil
	} else if err != nil {
		return false, unitPath, err
	}
	switch runtime.GOOS {
	case "darwin":
		env.printf("Removed launchd agent: %s\n", unitPath)
		env.printf("Unload it if loaded: launchctl unload -w %s\n", unitPath)
	case "linux":
		env.printf("Removed systemd user unit: %s\n", unitPath)
		env.printf("Disable it if running: systemctl --user disable --now %s && systemctl --user daemon-reload\n", linuxServiceName)
	}
	return true, unitPath, nil
}

// Uninstall stops a running ct-agent for this configuration, removes any installed user service
// unit, deletes the local ~/.communitytokens directory (or configured config files), and prints
// what remains public on the network. When yes is false, Uninstall asks on env.In first.
func Uninstall(ctx context.Context, env Env, yes bool) error {
	env, err := env.withDefaults()
	if err != nil {
		return err
	}
	dir := filepath.Dir(env.ConfigPath)
	removeDir := filepath.Base(dir) == ".communitytokens"
	target := env.ConfigPath
	if removeDir {
		target = dir
	}
	if !yes {
		if env.In == nil {
			return errors.New("refusing to uninstall without a terminal: pass --yes to confirm")
		}
		env.printf("Remove local ct-agent files at %s and any user service unit? [y/N] ", target)
		r := bufio.NewReader(env.In)
		line, err := r.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans != "y" && ans != "yes" {
			env.printf("Uninstall cancelled.\n")
			return nil
		}
	}

	if _, err := stopRunning(ctx, env); err != nil {
		return err
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		if _, _, err := removeServiceUnit(env); err != nil {
			return err
		}
	}

	if removeDir {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("removing %s: %w", dir, err)
		}
		env.printf("Removed %s.\n", dir)
	} else {
		for _, p := range []string{env.ConfigPath, env.ConfigPath + ".lock"} {
			if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("removing %s: %w", p, err)
			}
		}
		env.printf("Removed %s.\n", env.ConfigPath)
	}

	env.printf("\nWhat stays public on the network:\n")
	env.printf("  Public ledger rows stay public.\n")
	env.printf("  Your box card stays listed offline until an operator releases the name.\n")
	return nil
}
