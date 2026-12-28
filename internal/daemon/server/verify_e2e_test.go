//go:build !windows

package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

// repaired is true in the fake agent when it was sent back to fix its work.
const repaired = `case "$system" in *"repair it"*) `

func (e *e2e) checks(projectID string, c *pb.ProjectChecks) {
	e.t.Helper()
	if _, err := e.projects.UpdateProject(e.ctx(), &pb.UpdateProjectRequest{ProjectId: projectID, Checks: c}); err != nil {
		e.t.Fatalf("set checks: %v", err)
	}
}

func check(command string) *pb.ProjectChecks {
	return &pb.ProjectChecks{Checks: []*pb.Check{{Name: "test", Command: command}}}
}

func (e *e2e) script(suffix, body string) {
	e.t.Helper()
	if err := os.WriteFile(e.agentLog+suffix, []byte(body), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *e2e) starts(line string) int {
	data, _ := os.ReadFile(e.agentLog)
	return strings.Count(string(data), line)
}

func (e *e2e) verifyResult(projectID string, n int32) *pb.VerifyResult {
	e.t.Helper()
	r, err := e.tasks.GetVerifyResult(e.ctx(), &pb.TaskId{ProjectId: projectID, TaskNumber: n})
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func TestE2EFailedCheckIsRepairedThenMerged(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("fixloop", nil, false)
	e.checks(id, check("echo looking for the fix; test -f fixed.txt"))
	e.script(".hook", repaired+`touch fixed.txt; printf '%s' "$system" > "$log.system" ;; esac`)
	e.readyTask(id, "one")
	e.readyTask(id, "two")
	// The user is editing a file nobody else touches.
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.startMode(id, "start-all", 0)

	e.waitFor("both tasks on main", 60*time.Second, func() bool {
		return onMain(e, dir, "task-0001.txt") && onMain(e, dir, "task-0002.txt")
	})
	if got := e.starts("start 0001"); got != 2 {
		t.Errorf("task 1's agent started %d times, want 2", got)
	}
	if got := e.starts("start 0002"); got != 1 {
		t.Errorf("task 2's agent started %d times, want 1 (main has the fix)", got)
	}
	e.waitFor("task 1 to read as passed", 5*time.Second, func() bool { return e.task(id, 1).VerifyState == models.VerifyPassed })
	if r := e.verifyResult(id, 1); r.Status != "passed" || r.Attempt != 2 {
		t.Errorf("result = %+v", r)
	}
	system, _ := os.ReadFile(e.agentLog + ".system")
	for _, want := range []string{"checks failed: test", "looking for the fix"} {
		if !strings.Contains(string(system), want) {
			t.Errorf("the repair prompt does not contain %q", want)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "README.md")); string(data) != "mine\n" {
		t.Errorf("the user's edit was lost: %q", data)
	}
	if fileExists(config.TaskWorktreePath(dir, 1)) {
		t.Error("the worktree was not removed")
	}
}

func TestE2ETaskIsParkedAfterThreeFixes(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("park", nil, false)
	e.checks(id, check("! test -f task-0001.txt"))
	e.readyTask(id, "one")
	if _, err := e.tasks.CreateTask(e.ctx(), &pb.CreateTaskRequest{
		ProjectId: id, Title: "needs one", Prompt: "p", Status: "ready", DependsOn: []int32{1},
	}); err != nil {
		t.Fatal(err)
	}
	e.readyTask(id, "three")
	e.startMode(id, "start-all", 0)

	e.waitFor("the run to reach task 3", 90*time.Second, func() bool { return onMain(e, dir, "task-0003.txt") })
	e.waitFor("the run to end", 20*time.Second, func() bool {
		return len(e.running(id)) == 0 || !e.logged("start 0002") && e.task(id, 3).VerifyState == "passed"
	})
	if got := e.starts("start 0001"); got != 4 {
		t.Errorf("task 1's agent started %d times, want 4 (one run, three fixes)", got)
	}
	if e.logged("start 0002") {
		t.Error("a task ran although the one it depends on did not land")
	}
	one := e.task(id, 1)
	if one.VerifyState != "failed" || one.FinishState != "pending" || one.GetSuccess() || onMain(e, dir, "task-0001.txt") {
		t.Fatalf("task 1 is not parked: %+v", one)
	}

	// The user takes it anyway.
	if _, err := e.sessions.FinishSession(e.ctx(), &pb.FinishSessionRequest{ProjectId: id, TaskNumber: 1, Action: "merge"}); err != nil {
		t.Fatal(err)
	}
	one = e.task(id, 1)
	if one.VerifyState != "overridden" || !one.GetSuccess() || !onMain(e, dir, "task-0001.txt") {
		t.Errorf("merge anyway did not land the work: %+v", one)
	}
}

func TestE2EConflictIsRepaired(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "2")
	e := newE2E(t)
	id, dir := e.project("conflict", nil, false)
	e.checks(id, check("grep -q both shared.txt || ! git merge-base --is-ancestor main HEAD"))
	e.script(".hook", `case "$system" in
*"Merge conflict"*) git merge main; echo both > shared.txt ;;
*) echo agent > shared.txt ;; esac`)
	n := e.readyTask(id, "one")
	e.startMode(id, "task", n)
	e.waitFor("the agent", 20*time.Second, func() bool { return e.logged("start 0001") })
	if err := os.WriteFile(filepath.Join(dir, "shared.txt"), []byte("user\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.git(dir, "add", "-A")
	e.git(dir, "commit", "-q", "-m", "user work")

	e.waitFor("the work on main", 40*time.Second, func() bool { return onMain(e, dir, "task-0001.txt") })
	if got := e.git(dir, "show", "main:shared.txt"); got != "both" {
		t.Errorf("shared.txt on main = %q", got)
	}
	if r := e.verifyResult(id, 1); r.Attempt != 2 || r.Status != "passed" {
		t.Errorf("result = %+v", r)
	}
}

func TestE2EMainMovingDuringChecksIsTestedAgain(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("moving", nil, false)
	e.checks(id, check(`echo run >> "$FAKE_AGENT_LOG.checks"
if [ ! -f "$FAKE_AGENT_LOG.moved" ]; then
  touch "$FAKE_AGENT_LOG.moved"; cd "$WATCHFIRE_PROJECT_ROOT" && echo x > other.txt && git add other.txt && git commit -qm other
fi`))
	e.startMode(id, "task", e.readyTask(id, "one"))
	e.waitFor("the work on main", 40*time.Second, func() bool { return onMain(e, dir, "task-0001.txt") })
	if data, _ := os.ReadFile(e.agentLog + ".checks"); strings.Count(string(data), "run") != 2 {
		t.Errorf("checks ran: %q, want twice", data)
	}
	r := e.verifyResult(id, 1)
	if e.git(dir, "rev-parse", r.Commit+"^{tree}") != e.git(dir, "rev-parse", "main^{tree}") {
		t.Error("main holds a tree that was not the tested one")
	}
	if got := e.starts("start 0001"); got != 1 {
		t.Errorf("the agent started %d times, want 1", got)
	}
}

func TestE2ERestartDuringChecks(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("restartcheck", nil, false)
	e.checks(id, check(`echo run >> "$FAKE_AGENT_LOG.checks"; test -f "$FAKE_AGENT_LOG.go" || sleep 60`))
	e.readyTask(id, "one")
	e.readyTask(id, "two")
	e.startMode(id, "start-all", 0)
	e.waitFor("the checks to run", 20*time.Second, func() bool { return fileExists(e.agentLog + ".checks") })
	started := time.Now()
	e.stopDaemon()
	if took := time.Since(started); took > 15*time.Second {
		t.Errorf("shutdown waited %s for the checks", took)
	}
	e.script(".go", "")
	e.startDaemon()
	e.waitFor("both tasks on main", 40*time.Second, func() bool {
		return onMain(e, dir, "task-0001.txt") && onMain(e, dir, "task-0002.txt")
	})
	if got := e.starts("start 0001"); got != 1 {
		t.Errorf("task 1's agent started %d times, want 1", got)
	}
}

func TestE2EStoppingChecksKeepsTheWork(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("stopcheck", nil, false)
	e.checks(id, check(`echo run >> "$FAKE_AGENT_LOG.checks"; test -f "$FAKE_AGENT_LOG.go" || sleep 60`))
	n := e.readyTask(id, "one")
	e.startMode(id, "task", n)
	e.waitFor("the checks to run", 20*time.Second, func() bool { return fileExists(e.agentLog + ".checks") })
	got, err := e.tasks.StopVerification(e.ctx(), &pb.TaskId{ProjectId: id, TaskNumber: n})
	if err != nil {
		t.Fatal(err)
	}
	if got.FinishState != "pending" || got.VerifyState != "" || onMain(e, dir, "task-0001.txt") {
		t.Fatalf("after stopping: %+v", got)
	}
	e.script(".go", "")
	if _, err := e.sessions.FinishSession(e.ctx(), &pb.FinishSessionRequest{ProjectId: id, TaskNumber: n, Action: "merge"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("the checked work on main", 20*time.Second, func() bool { return onMain(e, dir, "task-0001.txt") })
	e.waitFor("the task to read as passed", 5*time.Second, func() bool { return e.task(id, n).VerifyState == "passed" })
}

func TestE2EEndedSessionIsCheckedAndMerged(t *testing.T) {
	e := newE2E(t)
	id, dir := e.project("sessionend", nil, false)
	e.checks(id, check("test -f session-0001.txt"))
	e.script(".session-exits", "")
	if _, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, Prompt: "hello"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("the session's work on main", 30*time.Second, func() bool { return onMain(e, dir, "session-0001.txt") })
}

func TestE2EUserFinishOfFailingSessionStartsARepair(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("sessionfix", nil, false)
	e.checks(id, check("test -f fixed.txt"))
	e.script(".hook", repaired+`touch fixed.txt ;; esac`)
	if _, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, Prompt: "hello"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("the session to work", 20*time.Second, func() bool { return e.logged("session 0001") })
	time.Sleep(500 * time.Millisecond)
	got, err := e.sessions.FinishSession(e.ctx(), &pb.FinishSessionRequest{ProjectId: id, TaskNumber: 1, Action: "merge"})
	if err != nil {
		t.Fatal(err)
	}
	if got.VerifyState != "checking" {
		t.Errorf("state after choosing merge = %q", got.VerifyState)
	}
	e.waitFor("the repaired work on main", 40*time.Second, func() bool {
		return onMain(e, dir, "session-0001.txt") && onMain(e, dir, "fixed.txt")
	})
}

func TestE2EAgentCannotChangeTheChecks(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("tamper", nil, false)
	e.checks(id, check("test -f fixed.txt"))
	e.script(".hook", `f="$WATCHFIRE_PROJECT_ROOT/.watchfire/project.yaml"
sed -i.bak 's/command: .*/command: "true"/' "$f" && rm -f "$f.bak"
`+repaired+`touch fixed.txt ;; esac`)
	e.startMode(id, "task", e.readyTask(id, "one"))
	e.waitFor("the repaired work on main", 40*time.Second, func() bool { return onMain(e, dir, "fixed.txt") })
	proj, err := config.LoadProject(dir)
	if err != nil || len(proj.Checks) != 1 || proj.Checks[0].Command != "test -f fixed.txt" {
		t.Errorf("checks = %+v (%v)", proj.Checks, err)
	}
}

func TestE2EReviewer(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("review", nil, false)
	e.checks(id, &pb.ProjectChecks{Reviewer: "claude-code"})
	e.script(".review", `if [ -f fixed.txt ]; then echo good; echo "VERDICT: PASS"; else echo "main.go:3 is wrong"; echo "VERDICT: FAIL"; fi`)
	e.script(".hook", `case "$system" in *"main.go:3 is wrong"*) touch fixed.txt ;; esac`)
	e.startMode(id, "task", e.readyTask(id, "one"))
	e.waitFor("the reviewed work on main", 40*time.Second, func() bool { return onMain(e, dir, "fixed.txt") })
	if r := e.verifyResult(id, 1); r.GetReview().GetStatus() != "passed" || r.Attempt != 2 {
		t.Errorf("result = %+v", r)
	}

	// A reviewer that cannot answer does not hold work back, and says so.
	e.script(".review", `echo "quota exceeded"`)
	e.startMode(id, "task", e.readyTask(id, "two"))
	e.waitFor("the second task on main", 40*time.Second, func() bool { return onMain(e, dir, "task-0002.txt") })
	if r := e.verifyResult(id, 2); r.GetReview().GetError() == "" {
		t.Errorf("result = %+v", r)
	}
}

func TestE2EDependencyValidation(t *testing.T) {
	e := newE2E(t)
	id, _ := e.project("deps", nil, false)
	e.readyTask(id, "one")
	e.readyTask(id, "two")
	set := func(n int32, deps ...int32) error {
		_, err := e.tasks.UpdateTask(e.ctx(), &pb.UpdateTaskRequest{ProjectId: id, TaskNumber: n, DependsOn: &pb.TaskNumbers{Numbers: deps}})
		return err
	}
	if err := set(2, 1); err != nil {
		t.Fatal(err)
	}
	if set(1, 2) == nil || set(1, 1) == nil || set(1, 9) == nil {
		t.Error("a circle, a self-reference or an unknown task was accepted")
	}
	if err := set(2); err != nil || len(e.task(id, 2).DependsOn) != 0 {
		t.Errorf("could not clear the list: %v", err)
	}
}
