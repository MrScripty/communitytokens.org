//go:build darwin || linux

package main

import (
	"fmt"
	"os"
	"strconv"
	"syscall"
)

// readTokenFD reads the box token from the first line of descriptor fd, which the supervisor left
// open for this process, and closes the descriptor.
func readTokenFD(fd int) (string, error) {
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil { // checked before os.NewFile, which would close it later
		return "", fmt.Errorf("--token-fd %d: descriptor is not open", fd)
	}
	f := os.NewFile(uintptr(fd), "token-fd")
	defer func() { _ = f.Close() }()
	return readToken(f, "--token-fd", "descriptor "+strconv.Itoa(fd))
}
