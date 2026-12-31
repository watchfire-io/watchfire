//go:build !windows

package agent

import (
	"os"
	"os/exec"

	"github.com/creack/pty"
)

type unixTerminal struct {
	*os.File
	cmd *exec.Cmd
}

// startTerminal starts cmd in a terminal of its own.
func startTerminal(cmd *exec.Cmd, rows, cols int) (terminal, error) {
	f, err := pty.StartWithSize(cmd, winsize(rows, cols))
	if err != nil {
		return nil, err
	}
	return &unixTerminal{File: f, cmd: cmd}, nil
}

func (t *unixTerminal) Resize(rows, cols int) error { return pty.Setsize(t.File, winsize(rows, cols)) }

func (t *unixTerminal) Wait() error { return t.cmd.Wait() }

func winsize(rows, cols int) *pty.Winsize {
	return &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)}
}
