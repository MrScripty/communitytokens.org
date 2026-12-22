//go:build !darwin && !linux && !windows

package agent

import "errors"

// lockRun takes no lock where neither flock nor LockFileEx is used; ct-agent ships for macOS, Linux
// and Windows.
func lockRun(string, string) (func(), string, error) { return func() {}, "", nil }

func lockHolder(string) (int, string, bool, error) {
	return 0, "", false, errors.New("lock inspection is unsupported on this operating system")
}

func stopProcess(int) error {
	return errors.New("stopping a running agent is unsupported on this operating system")
}
