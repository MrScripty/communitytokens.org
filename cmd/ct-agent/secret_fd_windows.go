//go:build windows

package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

// ownFD ends fdFlagProblem's refusal of standard output and standard error.
const ownFD = "pass a handle of its own"

// stdOutOrErr reports whether fd is the value of this process's standard output or standard error
// handle.
func stdOutOrErr(fd int) bool {
	for _, std := range []uint32{windows.STD_OUTPUT_HANDLE, windows.STD_ERROR_HANDLE} {
		if h, err := windows.GetStdHandle(std); err == nil && h != 0 && h != windows.InvalidHandle && uintptr(h) == uintptr(fd) {
			return true
		}
	}
	return false
}

// readFD reads the secret from the first line of the inherited handle whose value is fd, and
// closes the handle. Windows has no descriptor numbers: the supervisor makes the read end of a
// pipe inheritable, starts ct-agent with handle inheritance on, and passes the handle's value in
// decimal as N, the way it passes a descriptor number on macOS and Linux. flag names it in errors.
func (s secret) readFD(fd int, flag string) (string, error) {
	h := windows.Handle(uintptr(fd))
	if _, err := windows.GetFileType(h); err != nil { // checked before os.NewFile, which would close it later
		return "", fmt.Errorf("%s %d: handle is not open", flag, fd)
	}
	f := os.NewFile(uintptr(h), strings.TrimPrefix(flag, "--"))
	defer func() { _ = f.Close() }()
	return s.read(f, flag, "handle "+strconv.Itoa(fd))
}
