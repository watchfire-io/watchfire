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
	"github.com/watchfire-io/watchfire/internal/daemon/agent"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

func (e *e2e) logged(line string) bool {
	data, _ := os.ReadFile(e.agentLog)
	return strings.Contains(string(data), line)
}

func (e *e2e) startMode(projectID, mode string, task int32) {
	e.t.Helper()
	if _, err := e.agents.StartAgent(e.ctx(), &pb.StartAgentRequest{ProjectId: projectID, Mode: mode, TaskNumber: task}); err != nil {
		e.t.Fatalf("StartAgent %s: %v", mode, err)
	}
}

func onMain(e *e2e, dir, file string) bool {
	return exec.Command("git", "-C", dir, "cat-file", "-e", "main:"+file).Run() == nil
}

// doneButUnmerged leaves a project as a daemon that died between "agent
// marked the task done" and "work merged" would.
func doneButUnmerged(e *e2e, dir string, n int, journal models.RunningAgentInfo, at time.Time) {
	e.t.Helper()
	wt, err := agent.EnsureWorktree(dir, n)
	if err != nil {
		e.t.Fatal(err)
	}
	if stepErr := os.WriteFile(filepath.Join(wt, "recovered.txt"), []byte("work\n"), 0o644); stepErr != nil {
		e.t.Fatal(stepErr)
	}
	e.git(wt, "add", "-A")
	e.git(wt, "commit", "-q", "-m", "work")
	task, err := config.LoadTask(dir, n)
	if err != nil || task == nil {
		e.t.Fatalf("load task: %v", err)
	}
	ok := true
	task.Status, task.Success = models.TaskStatusDone, &ok
	if err := config.SaveTask(dir, task); err != nil {
		e.t.Fatal(err)
	}
	journal.ProjectPath, journal.TaskNumber, journal.WorktreePath = dir, n, wt
	state := models.NewAgentState()
	state.UpdatedAt = at
	state.Agents = []models.RunningAgentInfo{journal}
	if err := config.SaveAgentState(state); err != nil {
		e.t.Fatal(err)
	}
}

func TestE2ERunAllResumesAfterDaemonRestart(t *testing.T) {
	e := newE2E(t)
	id, dir := e.project("restart", nil, false)
	e.readyTask(id, "one")
	e.readyTask(id, "two")
	e.startMode(id, "start-all", 0)
	e.waitFor("task 1 to start", 20*time.Second, func() bool { return e.logged("start 0001") })

	e.stopDaemon()
	if onMain(e, dir, "task-0001.txt") {
		t.Fatal("task 1 finished before the restart; the test proves nothing")
	}
	e.startDaemon()

	e.waitFor("both tasks on main", 40*time.Second, func() bool {
		return onMain(e, dir, "task-0001.txt") && onMain(e, dir, "task-0002.txt")
	})
	e.waitFor("an empty journal", 10*time.Second, func() bool {
		st, err := config.LoadAgentState()
		return err == nil && len(st.Agents) == 0
	})
}

func TestE2ESingleTaskResumesAfterDaemonRestart(t *testing.T) {
	e := newE2E(t)
	id, dir := e.project("restart1", nil, false)
	n := e.readyTask(id, "one")
	e.readyTask(id, "two")
	e.startMode(id, "task", n)
	e.waitFor("task 1 to start", 20*time.Second, func() bool { return e.logged("start 0001") })
	e.stopDaemon()
	if onMain(e, dir, "task-0001.txt") {
		t.Fatal("task 1 finished before the restart; the test proves nothing")
	}
	e.startDaemon()
	e.waitFor("task 1 on main", 40*time.Second, func() bool { return onMain(e, dir, "task-0001.txt") })
	e.waitFor("the run to end", 20*time.Second, func() bool { return e.srv.AgentManager().ActiveCount() == 0 })
	if e.logged("start 0002") {
		t.Error("a single-task run went on to the next task")
	}
}

func TestE2EQuitDoesNotResume(t *testing.T) {
	e := newE2E(t)
	id, dir := e.project("quit", nil, false)
	e.readyTask(id, "one")
	e.startMode(id, "start-all", 0)
	e.waitFor("task 1 to start", 20*time.Second, func() bool { return e.logged("start 0001") })

	e.srv.AgentManager().MarkQuit()
	e.stopDaemon()
	e.startDaemon()

	e.waitFor("the journal to clear", 10*time.Second, func() bool {
		st, err := config.LoadAgentState()
		return err == nil && len(st.Agents) == 0
	})
	time.Sleep(time.Second)
	if n := e.srv.AgentManager().ActiveCount(); n != 0 {
		t.Errorf("%d agents running after a deliberate quit, want 0", n)
	}
	if onMain(e, dir, "task-0001.txt") {
		t.Error("the task ran after a deliberate quit")
	}
}

func TestE2ECrashBetweenDoneAndMerge(t *testing.T) {
	e := newE2E(t)
	id, dir := e.project("crash", nil, false)
	e.readyTask(id, "one")
	e.readyTask(id, "two")
	e.stopDaemon()
	doneButUnmerged(e, dir, 1, models.RunningAgentInfo{
		ProjectID: id, ProjectName: "crash", Mode: "start-all", Sandbox: "none",
	}, time.Now().UTC())
	e.startDaemon()

	e.waitFor("task 1's work on main", 20*time.Second, func() bool { return onMain(e, dir, "recovered.txt") })
	e.waitFor("the run to go on with task 2", 30*time.Second, func() bool { return onMain(e, dir, "task-0002.txt") })
	if e.logged("start 0001") {
		t.Error("the finished task was run again")
	}
	task, err := config.LoadTask(dir, 1)
	if err != nil || task.CompletedAt == nil {
		t.Errorf("recovered task has no completed_at (%v)", err)
	}
}

func TestE2EOldInterruptionFinishesButDoesNotResume(t *testing.T) {
	e := newE2E(t)
	id, dir := e.project("old", nil, false)
	e.readyTask(id, "one")
	e.readyTask(id, "two")
	e.stopDaemon()
	doneButUnmerged(e, dir, 1, models.RunningAgentInfo{
		ProjectID: id, ProjectName: "old", Mode: "start-all", Sandbox: "none",
	}, time.Now().UTC().Add(-3*time.Hour))
	e.startDaemon()

	e.waitFor("task 1's work on main", 20*time.Second, func() bool { return onMain(e, dir, "recovered.txt") })
	e.waitFor("the journal to clear", 10*time.Second, func() bool {
		st, err := config.LoadAgentState()
		return err == nil && len(st.Agents) == 0
	})
	time.Sleep(time.Second)
	if e.logged("start 0002") || e.srv.AgentManager().ActiveCount() != 0 {
		t.Error("a run interrupted hours ago resumed by itself")
	}
}

// A leftover branch that is not in the journal is somebody's business, not
// recovery's: nothing may be merged by guessing.
func TestE2EUnjournaledBranchIsLeftAlone(t *testing.T) {
	e := newE2E(t)
	id, dir := e.project("leftover", nil, false)
	e.readyTask(id, "one")
	e.stopDaemon()
	doneButUnmerged(e, dir, 1, models.RunningAgentInfo{ProjectID: id, Mode: "chat"}, time.Now().UTC())
	e.startDaemon()
	time.Sleep(2 * time.Second)
	if onMain(e, dir, "recovered.txt") {
		t.Error("a branch outside the journal was merged")
	}
}

func TestE2ERerunOfFinishedTaskIsFinishedAgain(t *testing.T) {
	e := newE2E(t)
	id, dir := e.project("rerun", &pb.ProjectWorkflow{FinishAction: models.FinishMerge}, false)
	n := e.readyTask(id, "one")
	content := func() string {
		out, _ := exec.Command("git", "-C", dir, "show", "main:task-0001.txt").Output()
		return string(out)
	}
	e.startMode(id, "task", n)
	e.waitFor("the first result on main", 30*time.Second, func() bool { return content() == "task 0001\n" })
	e.waitFor("the first run to end", 20*time.Second, func() bool { return e.srv.AgentManager().ActiveCount() == 0 })

	ready := "ready"
	if _, err := e.tasks.UpdateTask(e.ctx(), &pb.UpdateTaskRequest{ProjectId: id, TaskNumber: n, Status: &ready}); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	task, _ := config.LoadTask(dir, int(n))
	if task.FinishState != "" || task.CompletedAt != nil || task.Success != nil {
		t.Errorf("reopened task still carries its outcome: %+v", task)
	}
	e.startMode(id, "task", n)
	e.waitFor("the second result on main", 30*time.Second, func() bool { return content() == "task 0001\ntask 0001\n" })
}

func TestStopOrphan(t *testing.T) {
	start := func() (*exec.Cmd, chan struct{}) {
		cmd := exec.Command("sleep", "60")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		return cmd, done
	}
	startedAt := func(cmd *exec.Cmd) string {
		ps := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(cmd.Process.Pid))
		ps.Env = append(os.Environ(), "TZ=UTC", "LC_ALL=C")
		out, _ := ps.Output()
		return strings.TrimSpace(string(out))
	}

	cmd, done := start()
	if agent.StopOrphan(models.RunningAgentInfo{PID: cmd.Process.Pid, ProcessStart: "Thu Jan  1 00:00:00 1970"}) {
		t.Error("stopped a process whose start time does not match the journal")
	}
	if agent.StopOrphan(models.RunningAgentInfo{PID: cmd.Process.Pid}) {
		t.Error("stopped a process with no recorded start time")
	}
	select {
	case <-done:
		t.Fatal("the process is gone")
	default:
	}
	if !agent.StopOrphan(models.RunningAgentInfo{PID: cmd.Process.Pid, ProcessStart: startedAt(cmd)}) {
		t.Error("did not recognize the orphan")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the orphan is still running")
	}
}
