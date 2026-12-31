package agent

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func startWindows(t *testing.T, args ...string) *Process {
	t.Helper()
	p, err := NewProcess(ProcessOptions{Cmd: exec.Command(args[0], args[1:]...), Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Cleanup)
	return p
}

func waitDone(t *testing.T, p *Process) {
	t.Helper()
	select {
	case <-p.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("the process does not end")
	}
}

func screen(p *Process) string { return strings.Join(p.SnapshotScreen().Lines, "\n") }

func TestWindowsTerminalShowsOutputAndExitCode(t *testing.T) {
	p := startWindows(t, "cmd", "/C", "echo hello from the console& exit 3")
	waitDone(t, p)
	if !strings.Contains(screen(p), "hello from the console") {
		t.Errorf("screen:\n%s", screen(p))
	}
	exit, ok := p.ExitErr().(*exec.ExitError)
	if !ok || exit.ExitCode() != 3 {
		t.Errorf("exit = %v, want code 3", p.ExitErr())
	}
}

func TestWindowsTerminalTakesInputAndStops(t *testing.T) {
	p := startWindows(t, "cmd", "/Q", "/K", "prompt $G")
	if err := p.Resize(30, 100); err != nil {
		t.Errorf("resize: %v", err)
	}
	if err := p.SendInput([]byte("echo typed-%OS%\r")); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(15 * time.Second); !strings.Contains(screen(p), "typed-Windows_NT"); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no answer to the input; screen:\n%s", screen(p))
		}
	}
	p.Stop()
	waitDone(t, p)
	if err := p.SendInput([]byte("x")); err == nil {
		t.Error("input to an ended process is accepted")
	}
}

func TestWindowsShellCommandKeepsQuotes(t *testing.T) {
	path, args := shellCommand(`node -e "console.log('a b', 1+1)" && echo done`)
	cmd := exec.Command(path, args...)
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	ownGroup(cmd)
	if err := cmd.Run(); err != nil || !strings.Contains(out.String(), "a b 2") || !strings.Contains(out.String(), "done") {
		t.Errorf("%v: %q", err, out.String())
	}
}

func TestWindowsKillGroupEndsTheTree(t *testing.T) {
	marker := t.TempDir() + `\alive`
	path, args := shellCommand(`node -e "setInterval(() => require('fs').writeFileSync(process.argv[1], ''), 100)" ` + marker)
	cmd := exec.Command(path, args...)
	ownGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(15 * time.Second); !exists(marker); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the command did not start")
		}
	}
	killGroup(cmd)
	_ = cmd.Wait()
	time.Sleep(300 * time.Millisecond)
	_ = os.Remove(marker)
	time.Sleep(500 * time.Millisecond)
	if exists(marker) {
		t.Error("the program behind the shell is still running")
	}
}
