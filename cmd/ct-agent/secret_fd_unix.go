//go:build darwin || linux

package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// readFD reads the secret from the first line of descriptor fd, which the supervisor left open for
// this process, and closes the descriptor. flag names it in errors.
func (s secret) readFD(fd int, flag string) (string, error) {
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil { // checked before os.NewFile, which would close it later
		return "", fmt.Errorf("%s %d: descriptor is not open", flag, fd)
	}
	f := os.NewFile(uintptr(fd), strings.TrimPrefix(flag, "--"))
	defer func() { _ = f.Close() }()
	return s.read(f, flag, "descriptor "+strconv.Itoa(fd))
}
