//go:build darwin || linux

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// inOwnGroup starts cmd in a process group of its own, as a supervisor starts ct-agent.
func inOwnGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// stop asks p to stop as a supervisor does on macOS and Linux: SIGTERM.
func stop(p *os.Process) error { return p.Signal(syscall.SIGTERM) }
