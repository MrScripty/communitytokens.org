//go:build darwin || linux

package agent

import (
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// lockRun takes an exclusive, non-blocking flock on path and holds it until release is called or
// the process ends, so one configuration is served by one process at a time. The file holds the
// holder's process id and box, "PID BOX": when the lock is taken, lockRun returns errLocked and
// that line.
func lockRun(path, box string) (release func(), holder string, err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // G304: path is the lock beside the producer's own configuration file
	if err != nil {
		return nil, "", err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		defer func() { _ = f.Close() }()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			b, _ := io.ReadAll(io.LimitReader(f, 128))
			return nil, strings.TrimSpace(string(b)), errLocked
		}
		return nil, "", err
	}
	if f.Truncate(0) == nil {
		_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+" "+box+"\n"), 0)
	}
	return func() { _ = f.Close() }, "", nil
}
