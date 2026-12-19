//go:build darwin || linux

package main

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

// fdWord is what readFD's messages call the number N.
const fdWord = "descriptor"

// dupFD returns a new descriptor for f's open file.
func dupFD(t *testing.T, f *os.File) int {
	t.Helper()
	fd, err := syscall.Dup(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	return fd
}

// closeFD closes descriptor fd.
func closeFD(fd int) { _ = syscall.Close(fd) }

// stdFDs returns the numbers of standard output and standard error.
func stdFDs() (stdout, stderr int) { return 1, 2 }

// readerGone reports whether err is a write to a pipe whose read end is closed.
func readerGone(err error) bool { return errors.Is(err, syscall.EPIPE) }
