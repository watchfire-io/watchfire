//go:build !windows

package config

import (
	"os"
	"syscall"
)

// processAlive reports whether a process with this ID is running.
func processAlive(pid int) bool {
	process, err := os.FindProcess(pid)
	return err == nil && process.Signal(syscall.Signal(0)) == nil
}
