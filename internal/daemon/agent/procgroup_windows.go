//go:build windows

package agent

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// ownGroup prepares cmd to run in the background. Killing it goes by its
// process tree, so it needs no group.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	// cmd.exe has quoting rules of its own: with /S it takes off the outer
	// quotes and leaves the line as the user wrote it.
	if name := strings.ToLower(filepath.Base(cmd.Path)); (name == "cmd" || name == "cmd.exe") && len(cmd.Args) == 3 {
		cmd.SysProcAttr.CmdLine = `cmd /S /C "` + cmd.Args[2] + `"`
	}
}

// killGroup ends cmd and the processes it started. Those it leaves running
// when it ends by itself are not found.
func killGroup(cmd *exec.Cmd) {
	kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)) //nolint:gosec // a process ID
	kill.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	_ = kill.Run()
	_ = cmd.Process.Kill()
}
