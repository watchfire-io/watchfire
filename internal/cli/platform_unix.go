//go:build !windows

package cli

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/term"

	"github.com/watchfire-io/watchfire/internal/models"
)

// askDaemonToStop tells the daemon to shut down and does not wait for it.
func askDaemonToStop(info *models.DaemonInfo) error {
	process, err := os.FindProcess(info.PID)
	if err != nil {
		return err
	}
	return process.Signal(syscall.SIGTERM)
}

// inBackground makes cmd outlive this terminal; nothing is needed here.
func inBackground(*exec.Cmd) {}

func terminalSize() (cols, rows int, err error) { return term.GetSize(int(os.Stdin.Fd())) }

// showEscapes makes the terminal act on escape sequences, as it always does.
func showEscapes() {}
