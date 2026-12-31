//go:build windows

package cmd

import (
	"log"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

const ownConsoleEnv = "WATCHFIRE_OWN_CONSOLE"

// moveToOwnConsole starts the daemon again with a hidden console when it has
// none, as when the app starts it, and reports whether this process is done.
// Without a console, every git command would open a window of its own.
func moveToOwnConsole() bool {
	tried := os.Getenv(ownConsoleEnv) != ""
	_ = os.Unsetenv(ownConsoleEnv) // not for the agents
	if cp, err := windows.GetConsoleCP(); (err == nil && cp != 0) || tried {
		return false
	}
	self, err := os.Executable()
	if err != nil {
		return false
	}
	cmd := exec.Command(self, os.Args[1:]...) //nolint:gosec // this program itself
	cmd.Env = append(os.Environ(), ownConsoleEnv+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
	if err := cmd.Start(); err != nil {
		log.Printf("Could not start with a console: %v", err)
		return false
	}
	return true
}
