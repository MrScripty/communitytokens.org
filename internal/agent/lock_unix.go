//go:build darwin || linux

package agent

import (
	"errors"
	"io"
	"io/fs"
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

// lockHolder checks whether another process currently holds the run lock at path and returns its
// process id and box name from the "PID BOX" line. A missing or unlocked file reports running=false.
func lockHolder(path string) (pid int, box string, running bool, err error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0) //nolint:gosec // G304: path is the lock beside the producer's own configuration file
	if errors.Is(err, fs.ErrNotExist) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		return 0, "", false, nil
	} else if !errors.Is(err, syscall.EWOULDBLOCK) {
		return 0, "", false, err
	}
	b, err := io.ReadAll(io.LimitReader(f, 128))
	if err != nil {
		return 0, "", true, err
	}
	pid, box = parseLockHolder(string(b))
	return pid, box, true, nil
}

// stopProcess sends SIGTERM to pid so ct-agent run drains and exits cleanly.
func stopProcess(pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	err = p.Signal(syscall.SIGTERM)
	if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
