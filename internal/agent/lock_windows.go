//go:build windows

package agent

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

// lockOffset is where lockRun's one locked byte sits, far past the "PID BOX" line. A Windows lock
// also stops other handles reading the bytes it covers, so the line itself stays unlocked and a
// second run can read who holds the lock.
const lockOffset = 1 << 62

// lockRun takes an exclusive, non-blocking LockFileEx lock on path and holds it until release is
// called or the process ends, so one configuration is served by one process at a time. The file
// holds the holder's process id and box, "PID BOX": when the lock is taken, lockRun returns
// errLocked and that line. It behaves as the flock in lock_unix.go does.
func lockRun(path, box string) (release func(), holder string, err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // G304: path is the lock beside the producer's own configuration file
	if err != nil {
		return nil, "", err
	}
	ol := &windows.Overlapped{Offset: uint32(lockOffset & 0xffffffff), OffsetHigh: uint32(lockOffset >> 32)}
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, ol); err != nil {
		defer func() { _ = f.Close() }()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			b, _ := io.ReadAll(io.LimitReader(f, 128))
			return nil, strings.TrimSpace(string(b)), errLocked
		}
		return nil, "", err
	}
	if f.Truncate(0) == nil {
		_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+" "+box+"\n"), 0)
	}
	return func() { _ = f.Close() }, "", nil // closing the handle releases the lock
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
	ol := &windows.Overlapped{Offset: uint32(lockOffset & 0xffffffff), OffsetHigh: uint32(lockOffset >> 32)}
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, ol); err == nil {
		return 0, "", false, nil
	} else if !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return 0, "", false, err
	}
	b, err := io.ReadAll(io.LimitReader(f, 128))
	if err != nil {
		return 0, "", true, err
	}
	pid, box = parseLockHolder(string(b))
	return pid, box, true, nil
}

// stopProcess ends pid on Windows.
func stopProcess(pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	err = p.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}
