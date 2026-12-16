package execnode

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// lockFile is the advisory lock every read-modify-write of config.json and secrets.json takes:
// Enroll, Enable, Disable, SetSecret and the node's pin. It sits in the node's directory, outside
// plugins/, so the node's stamp leaves it out.
const lockFile = ".lock"

// lockDir takes an exclusive flock on <dir>/.lock, creating dir with mode 0700 and the file with
// mode 0600 when they are missing, and returns the function that releases it. ct-exec builds for
// darwin and linux, which both have flock. The lock is held by the open file, so two holders in one
// process exclude each other as two processes do.
func lockDir(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, lockFile), os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // G304: a fixed name inside the node's own directory
	if err != nil {
		return nil, err
	}
	fd := int(f.Fd()) //nolint:gosec // G115: a file descriptor fits in an int
	for {
		err = syscall.Flock(fd, syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(fd, syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
