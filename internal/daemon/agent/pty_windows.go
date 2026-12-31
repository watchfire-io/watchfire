//go:build windows

package agent

import (
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"

	"github.com/charmbracelet/x/conpty"
	"golang.org/x/sys/windows"
)

// windowsTerminal is a Windows pseudo console (ConPTY). Unlike a Unix PTY it
// does not end with its process: the console has to be closed for the output
// to reach its end.
type windowsTerminal struct {
	con *conpty.ConPty
	out *os.File // a handle of our own, so that output is read to its end after con is closed

	mu     sync.RWMutex // held for writing while con is closed
	closed bool

	exited  chan struct{}
	exitErr error
}

// startTerminal starts cmd in a terminal of its own.
func startTerminal(cmd *exec.Cmd, rows, cols int) (terminal, error) {
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	con, err := conpty.New(cols, rows, 0)
	if err != nil {
		return nil, err
	}
	self := windows.CurrentProcess()
	var out windows.Handle
	if err = windows.DuplicateHandle(self, windows.Handle(con.OutPipeReadFd()), self, &out, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		_ = con.Close()
		return nil, fmt.Errorf("duplicate the console's output: %w", err)
	}
	t := &windowsTerminal{con: con, out: os.NewFile(uintptr(out), "conpty"), exited: make(chan struct{})}

	pid, handle, err := con.Spawn(cmd.Path, cmd.Args, &syscall.ProcAttr{Dir: cmd.Dir, Env: cmd.Env, Sys: cmd.SysProcAttr})
	if err != nil {
		go func() { _ = t.Close() }() // may wait for its output to be read
		return nil, err
	}
	// Our handle keeps the process ID from being reused until it is found.
	proc, err := os.FindProcess(pid)
	if err != nil {
		_ = windows.TerminateProcess(windows.Handle(handle), 1)
		_ = windows.CloseHandle(windows.Handle(handle))
		go func() { _ = t.Close() }()
		return nil, err
	}
	_ = windows.CloseHandle(windows.Handle(handle))
	cmd.Process = proc

	go func() {
		state, err := proc.Wait()
		cmd.ProcessState = state
		if err == nil && !state.Success() {
			err = &exec.ExitError{ProcessState: state}
		}
		t.exitErr = err
		t.closeConsole()
		close(t.exited)
	}()
	return t, nil
}

func (t *windowsTerminal) Read(p []byte) (int, error) { return t.out.Read(p) }

func (t *windowsTerminal) Write(p []byte) (int, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.closed {
		return 0, os.ErrClosed
	}
	return t.con.Write(p)
}

func (t *windowsTerminal) Resize(rows, cols int) error {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.closed {
		return os.ErrClosed
	}
	return t.con.Resize(cols, rows)
}

func (t *windowsTerminal) Wait() error {
	<-t.exited
	return t.exitErr
}

// closeConsole ends whatever still runs in the console and, with it, the
// output.
func (t *windowsTerminal) closeConsole() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.closed {
		t.closed = true
		_ = t.con.Close()
	}
}

func (t *windowsTerminal) Close() error {
	t.closeConsole()
	return t.out.Close()
}
