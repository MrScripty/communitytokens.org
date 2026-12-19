//go:build windows

package main

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

// fdWord is what readFD's messages call the number N.
const fdWord = "handle"

// dupFD returns the value of a new handle for f's open file, as a supervisor passes an inherited
// pipe handle to ct-agent.
func dupFD(t *testing.T, f *os.File) int {
	t.Helper()
	self := windows.CurrentProcess()
	var h windows.Handle
	if err := windows.DuplicateHandle(self, windows.Handle(f.Fd()), self, &h, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		t.Fatal(err)
	}
	return int(h)
}

// closeFD closes the handle whose value is fd.
func closeFD(fd int) { _ = windows.CloseHandle(windows.Handle(uintptr(fd))) }

// stdFDs returns the values of this process's standard output and standard error handles.
func stdFDs() (stdout, stderr int) { return int(os.Stdout.Fd()), int(os.Stderr.Fd()) }

// readerGone reports whether err is a write to a pipe whose read end is closed.
func readerGone(err error) bool {
	return errors.Is(err, windows.ERROR_NO_DATA) || errors.Is(err, windows.ERROR_BROKEN_PIPE)
}
