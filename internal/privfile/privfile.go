// Package privfile writes and reads files that hold a secret: mode 0600, written whole through a
// temporary file in the same directory, so a reader or a crash sees the old file or the new one.
// On Windows, where mode bits grant no access, a written file gets an access list that lets its
// user alone open it (restrict_windows.go). ct-agent's configuration, ct-exec's config.json and
// secrets.json, and the gateway's receipt key use it. It imports the standard library, and
// golang.org/x/sys/windows on Windows.
package privfile

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrTooLarge is Read's error for a file over its limit.
var ErrTooLarge = errors.New("larger than its size limit")

// ModeError is Read's error for a file whose mode lets group or others read or write it.
type ModeError struct{ Mode fs.FileMode }

func (e *ModeError) Error() string {
	return fmt.Sprintf("mode %v lets group or others read it", e.Mode)
}

// Write replaces path with b at mode 0600: a temporary file in path's directory is set to 0600
// (on Windows, its user's alone), written, synced and renamed over path. A missing directory is made with mode 0700.
func Write(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := writeTemp(path, b)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Create writes b to path at mode 0600 when path does not exist yet: a temporary file is written
// and synced, linked to path, and the directory is synced, so a crash leaves no file or a whole
// one. The link fails with an error that wraps fs.ErrExist when path exists, so of two processes
// creating it at once, one stops there. The directory must exist.
func Create(path string, b []byte) error {
	tmp, err := writeTemp(path, b)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	if err := os.Link(tmp, path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

// writeTemp writes b to a new file beside path with mode 0600, synced and closed, and returns its
// name. On an error it leaves no file.
func writeTemp(path string, b []byte) (tmp string, err error) {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return "", err
	}
	tmp = f.Name()
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if err = restrict(f); err != nil {
		return "", err
	}
	if _, err = f.Write(b); err != nil {
		return "", err
	}
	if err = f.Sync(); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	return tmp, nil
}

// syncDir flushes dir's entries, so a new name in it survives a crash.
func syncDir(dir string) error {
	d, err := os.Open(dir) //nolint:gosec // G304: the directory of a file the caller names
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}

// Read reads path, at most limit bytes. It refuses a file whose mode lets group or others read or
// write it with a *ModeError, checked on the open file before any byte is read, and a file over
// limit with ErrTooLarge. Windows reports every writable file as mode 0666, so there Read refuses
// every file; its callers, the gateway and ct-exec, ship for macOS and Linux. A missing file is an error that wraps fs.ErrNotExist.
func Read(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the caller names its own private file
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return nil, &ModeError{Mode: fi.Mode().Perm()}
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, ErrTooLarge
	}
	return b, nil
}
