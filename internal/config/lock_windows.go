//go:build windows

package config

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// AcquireDaemonLock takes an exclusive lock on ~/.watchfire/daemon.lock, like
// its Unix counterpart in lock_unix.go: the caller keeps the file open for the
// daemon's lifetime, and closing it or ending the process releases the lock.
//
// Returns ErrDaemonLockHeld if another process already holds the lock.
func AcquireDaemonLock() (*os.File, error) {
	path, err := daemonLockPath()
	if err != nil {
		return nil, fmt.Errorf("resolve daemon lock path: %w", err)
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open daemon lock file: %w", err)
	}

	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
	if err != nil {
		_ = f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, ErrDaemonLockHeld
		}
		return nil, fmt.Errorf("lock daemon lock file: %w", err)
	}
	return f, nil
}
