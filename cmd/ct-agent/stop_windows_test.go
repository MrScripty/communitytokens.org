//go:build windows

package main

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// inOwnGroup starts cmd in a process group of its own, as a supervisor starts ct-agent:
// CREATE_NEW_PROCESS_GROUP, which also turns Ctrl-C off in the child.
func inOwnGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

// stop asks p to stop as a supervisor does on Windows: Ctrl-Break to p's process group, whose id
// is p's process id. It needs a console shared with p.
func stop(p *os.Process) error {
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(p.Pid)) //nolint:gosec // G115: a process id fits in a DWORD
}
