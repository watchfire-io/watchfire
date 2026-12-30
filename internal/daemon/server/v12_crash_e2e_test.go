//go:build !windows

package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

// A daemon that dies in the middle of a check leaves the check running and its
// files in the worktree. Neither may end up in the task's work.
func TestE2ECrashDuringChecks(t *testing.T) {
	crash := func(t *testing.T, mode string) (e *e2e, id, dir string, gone chan struct{}) {
		e = newE2E(t)
		id, dir = e.project("crash", nil, false)
		e.checks(id, check("true"))
		e.readyTask(id, "one")
		e.stopDaemon()
		doneButUnmerged(e, dir, 1, models.RunningAgentInfo{ProjectID: id, ProjectName: "crash", Mode: mode, Sandbox: "none"}, time.Now().UTC())
		wt := config.TaskWorktreePath(dir, 1)

		cmd := exec.Command("sleep", "60")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		gone = make(chan struct{})
		go func() { _ = cmd.Wait(); close(gone) }()
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		ps := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(cmd.Process.Pid))
		ps.Env = append(os.Environ(), "TZ=UTC", "LC_ALL=C")
		started, _ := ps.Output()

		task, err := config.LoadTask(dir, 1)
		if err != nil {
			t.Fatal(err)
		}
		task.VerifyState = models.VerifyChecking
		if err := config.SaveTask(dir, task); err != nil {
			t.Fatal(err)
		}
		if err := config.SaveVerifyResult(dir, &models.VerifyResult{
			Version: 1, TaskNumber: 1, Status: models.CheckRunning, Attempt: 1, Commit: e.git(wt, "rev-parse", "HEAD"),
			PID: cmd.Process.Pid, ProcessStart: strings.TrimSpace(string(started)),
		}); err != nil {
			t.Fatal(err)
		}
		for name, text := range map[string]string{"leftover.txt": "junk\n", "recovered.txt": "overwritten\n"} {
			if err := os.WriteFile(filepath.Join(wt, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		e.startDaemon()
		return e, id, dir, gone
	}
	landedClean := func(t *testing.T, e *e2e, dir string, gone chan struct{}) {
		e.waitFor("the work on main", 30*time.Second, func() bool { return onMain(e, dir, "recovered.txt") })
		if onMain(e, dir, "leftover.txt") || e.git(dir, "show", "main:recovered.txt") != "work" {
			t.Error("what the interrupted check wrote was merged")
		}
		select {
		case <-gone:
		case <-time.After(5 * time.Second):
			t.Error("the interrupted check is still running")
		}
	}

	t.Run("in a run, which goes on", func(t *testing.T) {
		e, _, dir, gone := crash(t, "task")
		landedClean(t, e, dir, gone)
	})
	t.Run("started by the user, who finishes it again", func(t *testing.T) {
		e, id, dir, gone := crash(t, "chat")
		e.waitFor("the task to wait", 10*time.Second, func() bool { return e.task(id, 1).FinishState == "pending" })
		if _, err := e.sessions.FinishSession(e.ctx(), &pb.FinishSessionRequest{ProjectId: id, TaskNumber: 1, Action: "merge"}); err != nil {
			t.Fatal(err)
		}
		landedClean(t, e, dir, gone)
	})
}
