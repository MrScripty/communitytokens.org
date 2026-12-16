//go:build darwin || linux

package main

import (
	"fmt"
	"os"
	"strconv"
	"syscall"
)

// readEngineKeyFD reads the engine key from the first line of descriptor fd, which the supervisor
// left open for this process, and closes the descriptor.
func readEngineKeyFD(fd int) (string, error) {
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil { // checked before os.NewFile, which would close it later
		return "", fmt.Errorf("--engine-key-fd %d: descriptor is not open", fd)
	}
	f := os.NewFile(uintptr(fd), "engine-key-fd")
	defer func() { _ = f.Close() }()
	return readEngineKey(f, "descriptor "+strconv.Itoa(fd))
}
