//go:build !windows

package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

func (e *e2e) remote(dir string) string {
	r := filepath.Join(e.home, "remote-"+filepath.Base(dir)+".git")
	e.git(dir, "init", "-q", "--bare", r)
	e.git(dir, "remote", "add", "origin", r)
	return r
}

func TestE2EVerifyArtifactPushed(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("pushart", &pb.ProjectWorkflow{FinishAction: "push"}, false)
	r := e.remote(dir)
	e.checks(id, check("echo junk > coverage.out"))
	n := e.readyTask(id, "one")
	e.startMode(id, "task", n)
	e.waitFor("finish", 40*time.Second, func() bool { return e.task(id, n).FinishState != "" })
	br := e.task(id, n).Branch
	files := e.git(r, "ls-tree", "-r", "--name-only", br)
	t.Logf("tested=%s pushed=%s files=%s", e.verifyResult(id, n).Commit, e.git(r, "rev-parse", br), files)
	if strings.Contains(files, "coverage.out") {
		t.Errorf("BUG: artifact pushed, untested commit")
	}
}

func TestE2EVerifyArtifactMergedAfterFix(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("mergeart", nil, false)
	e.checks(id, check(`echo junk > coverage.out
if [ ! -f "$FAKE_AGENT_LOG.moved" ]; then
  touch "$FAKE_AGENT_LOG.moved"; cd "$WATCHFIRE_PROJECT_ROOT" && echo x > other.txt && git add other.txt && git commit -qm other
fi`))
	e.startMode(id, "task", e.readyTask(id, "one"))
	e.waitFor("main", 40*time.Second, func() bool { return onMain(e, dir, "task-0001.txt") })
	if onMain(e, dir, "coverage.out") {
		t.Errorf("BUG: artifact on main")
	}
}

func TestE2EVerifyConflictMarkers(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "2")
	e := newE2E(t)
	id, dir := e.project("markers", nil, false)
	e.checks(id, check("true"))
	// The repair agent starts the merge as told, but reports done without resolving; its commit does not happen.
	e.script(".hook", `case "$system" in
*"Merge conflict"*) git merge main; f="$WATCHFIRE_PROJECT_ROOT/.watchfire/tasks/$n.yaml"; sed -i.bak 's/^status: ready/status: done/' "$f"; rm -f "$f.bak"; exec sleep 600 ;;
*) echo agent > shared.txt ;; esac`)
	n := e.readyTask(id, "one")
	e.startMode(id, "task", n)
	e.waitFor("agent", 20*time.Second, func() bool { return e.logged("start 0001") })
	os.WriteFile(filepath.Join(dir, "shared.txt"), []byte("user\n"), 0o644)
	e.git(dir, "add", "-A")
	e.git(dir, "commit", "-q", "-m", "user work")
	e.waitFor("settle", 40*time.Second, func() bool {
		s := e.task(id, n)
		return s.VerifyState == "passed" || s.VerifyState == "failed"
	})
	got := e.git(dir, "show", "main:shared.txt")
	if strings.Contains(got, "<<<<<<<") {
		t.Errorf("BUG: markers on main:\n%s", got)
	}
}

func TestE2EVerifyFinishChangedDuringChecks(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("changed", nil, false)
	e.checks(id, check(`echo run >> "$FAKE_AGENT_LOG.checks"; while [ ! -f "$FAKE_AGENT_LOG.go" ]; do sleep 0.2; done`))
	n := e.readyTask(id, "one")
	e.startMode(id, "task", n)
	e.waitFor("checks", 20*time.Second, func() bool { return fileExists(e.agentLog + ".checks") })
	ask := "ask"
	if _, err := e.tasks.UpdateTask(e.ctx(), &pb.UpdateTaskRequest{ProjectId: id, TaskNumber: n, Finish: &ask}); err != nil {
		t.Fatal(err)
	}
	e.script(".go", "")
	e.waitFor("settle", 20*time.Second, func() bool { return e.task(id, n).FinishState != "" })
	if onMain(e, dir, "task-0001.txt") {
		t.Errorf("BUG: merged although finish=ask: %+v", e.task(id, n))
	}
}

func TestE2EVerifyReplaceDuringChecks(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, _ := e.project("replace", nil, false)
	e.checks(id, check(`echo run >> "$FAKE_AGENT_LOG.checks"; while [ ! -f "$FAKE_AGENT_LOG.go" ]; do sleep 0.2; done; false`))
	n := e.readyTask(id, "one")
	m := e.readyTask(id, "two")
	e.startMode(id, "task", n)
	e.waitFor("checks", 20*time.Second, func() bool { return fileExists(e.agentLog + ".checks") })
	if _, err := e.agents.StartAgent(e.ctx(), &pb.StartAgentRequest{ProjectId: id, Mode: "task", TaskNumber: m}); err != nil {
		t.Fatalf("start two while one is being checked: %v", err)
	}
	if one := e.task(id, n); one.FinishState != "pending" || one.VerifyState != "" {
		t.Errorf("task one: verify=%q finish=%q, want it waiting for the user", one.VerifyState, one.FinishState)
	}
}

func TestE2EVerifyPushBlocksDaemon(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "1")
	e := newE2E(t)
	id, dir := e.project("slowpush", &pb.ProjectWorkflow{FinishAction: "push", MaxParallel: 2}, false)
	other, _ := e.project("other", nil, false)
	e.remote(dir)
	os.MkdirAll(filepath.Join(dir, ".git", "hooks"), 0o755)
	os.WriteFile(filepath.Join(dir, ".git", "hooks", "pre-push"), []byte("#!/bin/sh\ntouch \"$FAKE_AGENT_LOG.pushing\"\nsleep 12\n"), 0o755)
	e.script(".hook", `[ "$n" = 0002 ] && sleep 2`)
	e.readyTask(id, "one")
	e.readyTask(id, "two")
	e.startMode(id, "start-all", 0)
	e.waitFor("push", 30*time.Second, func() bool { return fileExists(e.agentLog + ".pushing") })
	var worst time.Duration
	for end := time.Now().Add(14 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		s := time.Now()
		_, _ = e.agents.GetAgentStatus(e.ctx(), &pb.ProjectId{ProjectId: other})
		if d := time.Since(s); d > worst {
			worst = d
		}
	}
	t.Logf("worst GetAgentStatus latency for ANOTHER project: %s", worst)
	if worst > 2*time.Second {
		t.Errorf("BUG: daemon blocked %s", worst)
	}
}

func TestE2EVerifyStuckCheckingAfterRecovery(t *testing.T) {
	e := newE2E(t)
	id, dir := e.project("stuck", nil, false)
	e.checks(id, check("true"))
	n := e.readyTask(id, "one")
	tk, _ := config.LoadTask(dir, int(n))
	tk.MarkDone(true, "")
	tk.VerifyState = models.VerifyChecking // branch already merged and removed, save lost
	config.SaveTask(dir, tk)
	st := models.NewAgentState()
	st.UpdatedAt = time.Now().UTC()
	st.Agents = []models.RunningAgentInfo{{ProjectID: id, ProjectName: "stuck", ProjectPath: dir, Mode: "start-all", TaskNumber: int(n), WorktreePath: config.LegacyWorktreePath(dir, int(n))}}
	e.stopDaemon()
	config.SaveAgentState(st)
	e.startDaemon()
	time.Sleep(3 * time.Second)
	if g := e.task(id, n); g.VerifyState == "checking" {
		t.Errorf("BUG: stuck: %+v verifying=%v", g, agent.IsVerifying(dir, int(n)))
	}
}

func TestE2EVerifyRetryAfterWorktreeRemoved(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("lost", nil, false)
	e.checks(id, check("false"))
	n := e.readyTask(id, "one")
	e.script(".hook", `[ -f precious.txt ] || { [ -f "$log.once" ] || { touch "$log.once"; echo p > precious.txt; }; }`)
	e.startMode(id, "task", n)
	e.waitFor("parked", 90*time.Second, func() bool { return e.task(id, n).VerifyState == "failed" })
	br := pb.NewBranchServiceClient(e.conn)
	if _, err := br.BulkDelete(e.ctx(), &pb.BulkBranchRequest{ProjectId: id, BranchNames: []string{"watchfire/0001"}}); err != nil {
		t.Fatal(err)
	}
	t.Logf("branch after BulkDelete: %s", e.git(dir, "ls-tree", "--name-only", "watchfire/0001"))
	ready := "ready"
	e.tasks.UpdateTask(e.ctx(), &pb.UpdateTaskRequest{ProjectId: id, TaskNumber: n, Status: &ready})
	t.Logf("after reopen: %s", e.task(id, n).VerifyState)
	e.startMode(id, "task", n)
	time.Sleep(2 * time.Second)
	files := e.git(dir, "ls-tree", "--name-only", "watchfire/0001")
	if !strings.Contains(files, "precious.txt") {
		t.Errorf("BUG: committed work lost on retry; branch has %s", files)
	}
}

func TestE2EVerifyStopWhileQueued(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("queued", &pb.ProjectWorkflow{FinishAction: "merge", MaxParallel: 2}, false)
	e.checks(id, check(`echo run >> "$FAKE_AGENT_LOG.checks"; while [ ! -f "$FAKE_AGENT_LOG.go" ]; do sleep 0.2; done`))
	e.readyTask(id, "one")
	e.readyTask(id, "two")
	e.startMode(id, "start-all", 0)
	e.waitFor("both to reach their checks", 30*time.Second, func() bool {
		return e.task(id, 1).VerifyState == "checking" && e.task(id, 2).VerifyState == "checking" && fileExists(e.agentLog+".checks")
	})
	started := time.Now()
	if _, err := e.tasks.StopVerification(e.ctx(), &pb.TaskId{ProjectId: id, TaskNumber: 2}); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Errorf("stopping took %s", took)
	}
	if two := e.task(id, 2); two.FinishState != "pending" {
		t.Errorf("task 2: %+v", two)
	}
	// Deleting stops checks too, and restoring leaves nothing stuck.
	if _, err := e.tasks.DeleteTask(e.ctx(), &pb.TaskId{ProjectId: id, TaskNumber: 1}); err != nil {
		t.Fatal(err)
	}
	if agent.IsVerifying(dir, 1) {
		t.Error("the checks of a deleted task still run")
	}
	one, err := e.tasks.RestoreTask(e.ctx(), &pb.TaskId{ProjectId: id, TaskNumber: 1})
	if err != nil || one.VerifyState == "checking" {
		t.Errorf("restored: %+v, %v", one, err)
	}
	e.script(".go", "")
}

func TestE2EVerifyRemovingChecksReleasesTheWork(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("dropped", nil, false)
	e.checks(id, check(`false`))
	e.script(".hook", repaired+`sleep 3 ;; esac`)
	n := e.readyTask(id, "one")
	e.startMode(id, "task", n)
	e.waitFor("the repair", 20*time.Second, func() bool { return e.starts("start 0001") == 2 })
	e.checks(id, &pb.ProjectChecks{})
	e.waitFor("the work on main", 20*time.Second, func() bool { return onMain(e, dir, "task-0001.txt") })
	if got := e.task(id, n).VerifyState; got != "" {
		t.Errorf("verify state = %q", got)
	}
}
