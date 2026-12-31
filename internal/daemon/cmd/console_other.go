//go:build !windows

package cmd

// moveToOwnConsole is only needed on Windows.
func moveToOwnConsole() bool { return false }
