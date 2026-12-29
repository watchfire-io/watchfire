//go:build !windows

package server

// End-to-end tests for the v11 session model. They run the real daemon
// server in-process (real gRPC, real agent manager, real file watcher, real
// git) with HOME redirected to a temp directory, and stand a scripted shell
// script in for the coding agent. No model API is ever called.
//
// The fake agent behaves like a well-behaved backend: in task mode it
// commits a file in its worktree and marks its task file done; in session
// and chat mode it stays alive until stopped. It appends start/end lines to
// a shared log so the tests can prove that sessions really overlapped.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/watchfire-io/watchfire/internal/config"
	gitpkg "github.com/watchfire-io/watchfire/internal/daemon/git"
	"github.com/watchfire-io/watchfire/internal/daemonclient"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

const fakeAgentScript = `#!/bin/bash
# Fake coding agent for Watchfire's end-to-end tests.
name=""
prompt=""
resume=""
system=""
while [ $# -gt 0 ]; do
  case "$1" in
    --name) name="$2"; shift 2 ;;
    --append-system-prompt) system="$2"; shift 2 ;;
    --resume) resume="$2"; shift 2 ;;
    --settings) shift 2 ;;
    --*) shift ;;
    *) prompt="$1"; shift ;;
  esac
done
log="$FAKE_AGENT_LOG"
n=$(printf %04d "${WATCHFIRE_TASK_NUMBER:-0}")
echo "fake-agent up: $name slot=$WATCHFIRE_SESSION_SLOT"
case "$name" in
  *:session*)
    echo "session $n slot=$WATCHFIRE_SESSION_SLOT branch=$WATCHFIRE_BRANCH prompt=$prompt resume=$resume pwd=$PWD" >> "$log"
    echo "from session: $prompt" > "session-$n.txt"
    git add -A && git commit -q -m "session $n work"
    echo "SESSION-READY"
    [ -f "$log.session-exits" ] && exit 0
    while IFS= read -r line; do echo "GOT:$line"; echo "input $n $line" >> "$log"; done
    exec sleep 600
    ;;
  *:review:*)
    echo "review $n" >> "$log"
    . "$log.review"
    exit 0
    ;;
  *:chat*)
    echo "CHAT-READY"
    exec sleep 600
    ;;
  *)
    echo "start $n slot=$WATCHFIRE_SESSION_SLOT pwd=$PWD branch=$(git rev-parse --abbrev-ref HEAD)" >> "$log"
    sleep "${FAKE_AGENT_TASK_SECONDS:-2}"
    echo "task $n" >> "task-$n.txt"
    # A test can add behaviour of its own; $n, $system and $prompt are set.
    [ -f "$log.hook" ] && . "$log.hook"
    git add -A && git commit -q -m "task $n"
    echo "end $n" >> "$log"
    f="$WATCHFIRE_PROJECT_ROOT/.watchfire/tasks/$n.yaml"
    sed -i.bak 's/^status: ready/status: done/' "$f" && rm -f "$f.bak"
    echo "success: true" >> "$f"
    exec sleep 600
    ;;
esac
`

type e2e struct {
	t        *testing.T
	home     string
	agentLog string
	srv      *Server
	conn     *grpc.ClientConn
	agents   pb.AgentServiceClient
	sessions pb.SessionServiceClient
	review   pb.ReviewServiceClient
	tasks    pb.TaskServiceClient
	projects pb.ProjectServiceClient
	daemon   pb.DaemonServiceClient
}

func newE2E(t *testing.T) *e2e {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME": "wf", "GIT_AUTHOR_EMAIL": "wf@example.com",
		"GIT_COMMITTER_NAME": "wf", "GIT_COMMITTER_EMAIL": "wf@example.com",
	} {
		t.Setenv(k, v)
	}

	agentPath := filepath.Join(home, "fake-agent.sh")
	if err := os.WriteFile(agentPath, []byte(fakeAgentScript), 0o755); err != nil {
		t.Fatal(err)
	}
	// Belt and braces: if the configured path were ever ignored, the PATH
	// lookup for `claude` must still find the fake, never a real agent.
	binDir := filepath.Join(home, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(agentPath, filepath.Join(binDir, "claude")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	agentLog := filepath.Join(home, "agent.log")
	t.Setenv("FAKE_AGENT_LOG", agentLog)

	if err := config.EnsureGlobalDir(); err != nil {
		t.Fatal(err)
	}
	settings := models.NewSettings()
	settings.Agents = map[string]*models.AgentConfig{"claude-code": {Path: agentPath}}
	settings.Defaults.DefaultAgent = "claude-code"
	settings.Defaults.Notifications.Enabled = false
	// No update check: it needs the network, and its goroutine would outlive
	// this test and save its settings into the next test's HOME.
	settings.Updates.CheckOnStartup = false
	if err := config.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}

	e := &e2e{t: t, home: home, agentLog: agentLog}
	e.startDaemon()
	t.Cleanup(func() {
		e.stopDaemon()
		// A task's metrics are written in the background and may still land;
		// removing the folder at the same moment would fail the test.
		for end := time.Now().Add(5 * time.Second); os.RemoveAll(home) != nil && time.Now().Before(end); {
			time.Sleep(50 * time.Millisecond)
		}
	})
	return e
}

// startDaemon brings up a daemon on the test's HOME and connects to it. With
// stopDaemon it lets a test restart the daemon the way a user would.
func (e *e2e) startDaemon() {
	e.t.Helper()
	srv, err := New(0)
	if err != nil {
		e.t.Fatalf("server.New: %v", err)
	}
	go func() { _ = srv.Serve() }()

	info := models.NewDaemonInfo("127.0.0.1", srv.Port(), os.Getpid())
	info.Token = srv.Token()
	conn, err := daemonclient.Dial(info)
	if err != nil {
		srv.Stop()
		e.t.Fatalf("dial: %v", err)
	}
	e.srv, e.conn = srv, conn
	e.agents = pb.NewAgentServiceClient(conn)
	e.sessions = pb.NewSessionServiceClient(conn)
	e.review = pb.NewReviewServiceClient(conn)
	e.tasks = pb.NewTaskServiceClient(conn)
	e.projects = pb.NewProjectServiceClient(conn)
	e.daemon = pb.NewDaemonServiceClient(conn)
}

func (e *e2e) stopDaemon() {
	if e.srv == nil {
		return
	}
	_ = e.conn.Close()
	e.srv.Stop()
	e.srv = nil
}

func (e *e2e) ctx() context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	e.t.Cleanup(cancel)
	return ctx
}

func (e *e2e) git(dir string, args ...string) string {
	e.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		e.t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// project creates a git repository and registers it through the real
// CreateProject RPC. Agents run unsandboxed: the sandbox backends need
// kernel features a CI container may lack, and are covered by their own
// tests.
func (e *e2e) project(name string, wf *pb.ProjectWorkflow, gitExclude bool) (id, dir string) {
	e.t.Helper()
	dir = filepath.Join(e.home, "repos", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		e.t.Fatal(err)
	}
	e.git(dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# "+name+"\n"), 0o644); err != nil {
		e.t.Fatal(err)
	}
	e.git(dir, "add", "-A")
	e.git(dir, "commit", "-q", "-m", "init")

	p, err := e.projects.CreateProject(e.ctx(), &pb.CreateProjectRequest{
		Path: dir, Name: name, AutoMerge: true, AutoDeleteBranch: true,
		GitExclude: gitExclude, Workflow: wf,
	})
	if err != nil {
		e.t.Fatalf("CreateProject: %v", err)
	}
	none := "none"
	if _, err := e.projects.UpdateProject(e.ctx(), &pb.UpdateProjectRequest{ProjectId: p.ProjectId, Sandbox: &none}); err != nil {
		e.t.Fatalf("UpdateProject: %v", err)
	}
	return p.ProjectId, dir
}

func (e *e2e) readyTask(projectID, title string) int32 {
	e.t.Helper()
	t, err := e.tasks.CreateTask(e.ctx(), &pb.CreateTaskRequest{
		ProjectId: projectID, Title: title, Prompt: "do " + title, Status: "ready",
	})
	if err != nil {
		e.t.Fatalf("CreateTask: %v", err)
	}
	return t.TaskNumber
}

func (e *e2e) waitFor(what string, timeout time.Duration, cond func() bool) {
	e.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	logData, _ := os.ReadFile(e.agentLog)
	var daemonLogs strings.Builder
	_ = filepath.Walk(filepath.Join(e.home, ".watchfire"), func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(path, ".log") && !strings.Contains(path, "notifications") {
			data, _ := os.ReadFile(path)
			fmt.Fprintf(&daemonLogs, "\n--- %s ---\n%s", filepath.Base(path), data)
		}
		return nil
	})
	// What every still-running agent has on its terminal.
	if list, err := e.sessions.ListSessions(context.Background(), &pb.ListSessionsRequest{}); err == nil {
		for _, sess := range list.Sessions {
			if !sess.IsRunning {
				fmt.Fprintf(&daemonLogs, "\n--- waiting: task %d state=%s ---", sess.TaskNumber, sess.State)
				continue
			}
			sb, _ := e.agents.GetScrollback(context.Background(), &pb.ScrollbackRequest{
				ProjectId: sess.ProjectId, SessionId: sess.SessionId, Limit: 100,
			})
			fmt.Fprintf(&daemonLogs, "\n--- terminal of task %d (session %q, mode %s) ---\n%s",
				sess.TaskNumber, sess.SessionId, sess.Mode, strings.Join(sb.GetLines(), "\n"))
		}
	}
	e.t.Fatalf("timed out waiting for %s\n--- fake agent log ---\n%s%s", what, logData, daemonLogs.String())
}

func (e *e2e) sessionsOf(projectID string) []*pb.Session {
	e.t.Helper()
	list, err := e.sessions.ListSessions(e.ctx(), &pb.ListSessionsRequest{ProjectId: projectID})
	if err != nil {
		e.t.Fatalf("ListSessions: %v", err)
	}
	return list.Sessions
}

func (e *e2e) running(projectID string) []*pb.Session {
	var out []*pb.Session
	for _, s := range e.sessionsOf(projectID) {
		if s.IsRunning {
			out = append(out, s)
		}
	}
	return out
}

func (e *e2e) task(projectID string, n int32) *pb.Task {
	e.t.Helper()
	t, err := e.tasks.GetTask(e.ctx(), &pb.TaskId{ProjectId: projectID, TaskNumber: n})
	if err != nil {
		e.t.Fatalf("GetTask #%d: %v", n, err)
	}
	return t
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// --- the tests -------------------------------------------------------------

// A project that sets no v11 option must behave exactly as in v10.3 when
// driven by a v10-shaped request: worktree under .watchfire/worktrees/<n>
// on watchfire/<n>, merged into the checkout, branch and worktree removed.
func TestE2ELegacyProjectBehavesLikeV10(t *testing.T) {
	e := newE2E(t)
	id, dir := e.project("legacy", nil, false)
	n := e.readyTask(id, "Legacy task")

	// Exactly what a v10 client sends: project, mode, task number.
	st, err := e.agents.StartAgent(e.ctx(), &pb.StartAgentRequest{ProjectId: id, Mode: "task", TaskNumber: n})
	if err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	if !st.IsRunning || st.SessionId != "" || st.Mode != "task" {
		t.Fatalf("status = %+v, want the primary agent in task mode", st)
	}
	wt := filepath.Join(dir, ".watchfire", "worktrees", "0001")
	if !fileExists(wt) {
		t.Fatalf("v10 worktree location not used: %s missing", wt)
	}
	if got := e.git(wt, "rev-parse", "--abbrev-ref", "HEAD"); got != "watchfire/0001" {
		t.Fatalf("worktree branch = %q, want watchfire/0001", got)
	}

	e.waitFor("legacy task to merge", 45*time.Second, func() bool {
		s, _ := e.agents.GetAgentStatus(e.ctx(), &pb.ProjectId{ProjectId: id})
		return s != nil && !s.IsRunning && fileExists(filepath.Join(dir, "task-0001.txt"))
	})
	if fileExists(wt) {
		t.Errorf("worktree not removed after merge")
	}
	if out := e.git(dir, "branch", "--list", "watchfire/*"); out != "" {
		t.Errorf("branch not deleted after merge: %q", out)
	}
	if msg := e.git(dir, "log", "-1", "--format=%s"); msg != "Merge watchfire/0001" {
		t.Errorf("merge commit subject = %q", msg)
	}
	got := e.task(id, n)
	if got.Status != "done" || got.Branch != "" || got.WorktreePath != "" || got.FinishState != "" || got.ResolvedFinish != "" {
		t.Errorf("legacy task carries v11 fields: %+v", got)
	}
	// And the task file on disk has no v11 keys.
	raw, _ := os.ReadFile(config.TaskFile(dir, int(n)))
	for _, key := range []string{"branch:", "worktree_path:", "finish_state:", "kind:"} {
		if strings.Contains(string(raw), key) {
			t.Errorf("legacy task file gained %q:\n%s", key, raw)
		}
	}
}

func TestE2EDaemonReportsVersionAndAPILevel(t *testing.T) {
	e := newE2E(t)
	// GetStatus reads daemon.yaml, which the daemon binary writes at boot.
	if err := config.SaveDaemonInfo(models.NewDaemonInfo("localhost", e.srv.Port(), os.Getpid())); err != nil {
		t.Fatal(err)
	}
	st, err := e.daemon.GetStatus(e.ctx(), &emptypb.Empty{})
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}
	if st.ApiLevel != APILevel || st.ApiLevel < 11 {
		t.Errorf("api_level = %d, want %d", st.ApiLevel, APILevel)
	}
	if st.Version == "" {
		t.Errorf("version is empty")
	}
}

// Parallel run-all: several lanes work through one queue, every task runs
// exactly once, lanes overlap in time, and with a non-merge finish action
// the user's checkout is never touched.
func TestE2EParallelRunAllKeepsBranchesAndNeverTouchesCheckout(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "3")
	e := newE2E(t)
	wtRoot := filepath.Join(e.home, "worktrees")
	id, dir := e.project("parallel", &pb.ProjectWorkflow{
		FinishAction: models.FinishKeepBranch, WorktreeRoot: wtRoot, MaxParallel: 3,
	}, true)

	// Uncommitted work in the user's checkout must survive untouched.
	scratch := filepath.Join(dir, "my-uncommitted-notes.txt")
	if err := os.WriteFile(scratch, []byte("do not commit me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	headBefore := e.git(dir, "rev-parse", "HEAD")

	const total = 5
	for i := 1; i <= total; i++ {
		e.readyTask(id, fmt.Sprintf("Queue task %d", i))
	}

	// parallel=0 → the project's max_parallel (3).
	if _, err := e.agents.StartAgent(e.ctx(), &pb.StartAgentRequest{ProjectId: id, Mode: "start-all"}); err != nil {
		t.Fatalf("StartAgent(start-all): %v", err)
	}

	e.waitFor("three lanes running", 20*time.Second, func() bool { return len(e.running(id)) == 3 })
	run := e.running(id)
	slots, tasks, primaries := map[int32]bool{}, map[int32]bool{}, 0
	for _, s := range run {
		slots[s.Slot] = true
		tasks[s.TaskNumber] = true
		if s.SessionId == "" {
			primaries++
		}
		if s.Mode != "start-all" || !strings.HasPrefix(s.WorktreePath, wtRoot) {
			t.Errorf("lane = %+v", s)
		}
	}
	if len(slots) != 3 || len(tasks) != 3 || primaries != 1 {
		t.Fatalf("lanes must have distinct slots and tasks and one primary: slots=%v tasks=%v primaries=%d", slots, tasks, primaries)
	}

	e.waitFor("the whole queue to finish", 90*time.Second, func() bool {
		if len(e.running(id)) != 0 {
			return false
		}
		for i := int32(1); i <= total; i++ {
			if e.task(id, i).FinishState != models.FinishStateFinished {
				return false
			}
		}
		return true
	})

	logData, _ := os.ReadFile(e.agentLog)
	logText := string(logData)
	for i := 1; i <= total; i++ {
		if c := strings.Count(logText, fmt.Sprintf("start %04d ", i)); c != 1 {
			t.Errorf("task %d started %d times, want exactly once\n%s", i, c, logText)
		}
	}
	// Overlap: at some point more than one task was between start and end.
	depth, maxDepth := 0, 0
	for _, line := range strings.Split(logText, "\n") {
		switch {
		case strings.HasPrefix(line, "start "):
			depth++
		case strings.HasPrefix(line, "end "):
			depth--
		}
		if depth > maxDepth {
			maxDepth = depth
		}
	}
	if maxDepth < 2 {
		t.Errorf("tasks never overlapped (max concurrency %d) — lanes ran sequentially\n%s", maxDepth, logText)
	}
	if maxDepth > 3 {
		t.Errorf("max concurrency %d exceeds the 3 lanes asked for", maxDepth)
	}

	// The checkout: same HEAD, no merge, the uncommitted file still there
	// and still uncommitted, nothing tracked changed.
	if got := e.git(dir, "rev-parse", "HEAD"); got != headBefore {
		t.Errorf("HEAD moved %s → %s: something was committed or merged into the user's checkout", headBefore, got)
	}
	if data, _ := os.ReadFile(scratch); string(data) != "do not commit me\n" {
		t.Errorf("the user's uncommitted file was altered")
	}
	if status := e.git(dir, "status", "--porcelain"); status != "?? my-uncommitted-notes.txt" {
		t.Errorf("git status = %q, want only the user's untracked file", status)
	}
	if fileExists(filepath.Join(dir, ".gitignore")) {
		t.Errorf("init with git_exclude created a .gitignore")
	}

	// Five kept branches, each with its task's commit; worktrees removed.
	for i := int32(1); i <= total; i++ {
		tk := e.task(id, i)
		if tk.Branch == "" || tk.FinishedWith != models.FinishKeepBranch {
			t.Errorf("task %d = %+v", i, tk)
			continue
		}
		if files := e.git(dir, "ls-tree", "--name-only", tk.Branch); !strings.Contains(files, fmt.Sprintf("task-%04d.txt", i)) {
			t.Errorf("branch %s lacks its work:\n%s", tk.Branch, files)
		}
		if fileExists(tk.WorktreePath) {
			t.Errorf("worktree %s not removed", tk.WorktreePath)
		}
	}
}

// A hand-started session runs next to the project's primary agent, takes
// input on its own PTY, waits for a finish choice when stopped, and can be
// resumed and finished.
func TestE2EHandStartedSessionLifecycle(t *testing.T) {
	e := newE2E(t)
	id, dir := e.project("sessions", nil, false)

	// The primary agent in chat mode — what the TUI/GUI start on open.
	if _, err := e.agents.StartAgent(e.ctx(), &pb.StartAgentRequest{ProjectId: id, Mode: "chat"}); err != nil {
		t.Fatalf("StartAgent(chat): %v", err)
	}

	sess, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, Prompt: "Explore the parser\nand report back"})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if sess.SessionId == "" || !sess.IsRunning || sess.Kind != models.TaskKindSession || sess.Mode != "session" {
		t.Fatalf("session = %+v", sess)
	}
	if sess.Title != "Explore the parser" {
		t.Errorf("title = %q, want the prompt's first line", sess.Title)
	}
	if sess.FinishAction != models.FinishAsk {
		t.Errorf("finish action = %q, want ask for a hand-started session", sess.FinishAction)
	}
	if sess.Branch == "" || !fileExists(sess.WorktreePath) {
		t.Fatalf("session has no workspace: %+v", sess)
	}

	// Chat is still the primary agent; starting the session displaced nothing.
	primary, _ := e.agents.GetAgentStatus(e.ctx(), &pb.ProjectId{ProjectId: id})
	if !primary.IsRunning || primary.Mode != "chat" || primary.SessionId != "" {
		t.Fatalf("primary agent = %+v, want chat still running", primary)
	}
	bySession, _ := e.agents.GetAgentStatus(e.ctx(), &pb.ProjectId{ProjectId: id, SessionId: sess.SessionId})
	if !bySession.IsRunning || bySession.Mode != "session" || bySession.TaskNumber != sess.TaskNumber {
		t.Fatalf("status by session id = %+v", bySession)
	}
	if primary.Slot == bySession.Slot {
		t.Errorf("primary and session share slot %d", primary.Slot)
	}

	// Input goes to the session's PTY, not to chat.
	e.waitFor("session to commit", 20*time.Second, func() bool {
		data, _ := os.ReadFile(e.agentLog)
		return strings.Contains(string(data), "session 0001")
	})
	if _, stepErr := e.agents.SendInput(e.ctx(), &pb.SendInputRequest{ProjectId: id, SessionId: sess.SessionId, Data: []byte("hello-session\n")}); stepErr != nil {
		t.Fatalf("SendInput: %v", stepErr)
	}
	e.waitFor("input to reach the session", 15*time.Second, func() bool {
		data, _ := os.ReadFile(e.agentLog)
		return strings.Contains(string(data), "input 0001 hello-session")
	})
	e.waitFor("the session's own scrollback", 15*time.Second, func() bool {
		sb, stepErr := e.agents.GetScrollback(e.ctx(), &pb.ScrollbackRequest{ProjectId: id, SessionId: sess.SessionId, Limit: 200})
		return stepErr == nil && strings.Contains(strings.Join(sb.Lines, "\n"), "SESSION-READY")
	})
	chatSB, _ := e.agents.GetScrollback(e.ctx(), &pb.ScrollbackRequest{ProjectId: id, Limit: 200})
	if strings.Contains(strings.Join(chatSB.GetLines(), "\n"), "SESSION-READY") {
		t.Errorf("the primary agent's scrollback contains the session's output")
	}

	// A session task is not queue work: run-all must not pick it up.
	if _, stepErr := e.agents.StartAgent(e.ctx(), &pb.StartAgentRequest{ProjectId: id, Mode: "start-all"}); stepErr == nil ||
		!strings.Contains(stepErr.Error(), "no ready tasks") {
		t.Errorf("run-all treated the session as queue work: err=%v", stepErr)
	}
	if _, stepErr := e.agents.StartAgent(e.ctx(), &pb.StartAgentRequest{ProjectId: id, Mode: "task", TaskNumber: sess.TaskNumber}); stepErr == nil {
		t.Errorf("running a session through task mode was allowed")
	}

	// Stop: the work is kept and the session waits for a finish choice.
	if _, stepErr := e.sessions.StopSession(e.ctx(), &pb.SessionRef{ProjectId: id, SessionId: sess.SessionId}); stepErr != nil {
		t.Fatalf("StopSession: %v", stepErr)
	}
	e.waitFor("session to be ready to finish", 20*time.Second, func() bool {
		for _, s := range e.sessionsOf(id) {
			if s.TaskNumber == sess.TaskNumber && s.State == SessionStateReadyToFinish && !s.IsRunning {
				return true
			}
		}
		return false
	})
	if !fileExists(sess.WorktreePath) {
		t.Fatalf("stopping the session removed its worktree")
	}
	if fileExists(filepath.Join(dir, "session-0001.txt")) {
		t.Fatalf("session work reached the checkout before any finish action")
	}

	// Resume it, then finish while it is running: finish stops it first.
	resumed, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, TaskNumber: sess.TaskNumber})
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if resumed.TaskNumber != sess.TaskNumber || resumed.Branch != sess.Branch || resumed.WorktreePath != sess.WorktreePath {
		t.Errorf("resume changed the workspace: %+v vs %+v", resumed, sess)
	}
	done, err := e.sessions.FinishSession(e.ctx(), &pb.FinishSessionRequest{ProjectId: id, TaskNumber: sess.TaskNumber, Action: models.FinishMerge})
	if err != nil {
		t.Fatalf("FinishSession: %v", err)
	}
	if done.Status != "done" || done.FinishState != models.FinishStateFinished || done.FinishedWith != models.FinishMerge {
		t.Errorf("finished task = %+v", done)
	}
	if !fileExists(filepath.Join(dir, "session-0001.txt")) {
		t.Errorf("merge did not land the session's work")
	}
	if fileExists(sess.WorktreePath) {
		t.Errorf("worktree not removed after merge")
	}
	for _, s := range e.sessionsOf(id) {
		if s.TaskNumber == sess.TaskNumber {
			t.Errorf("finished session still listed: %+v", s)
		}
	}
	// Chat was never disturbed by any of it.
	primary, _ = e.agents.GetAgentStatus(e.ctx(), &pb.ProjectId{ProjectId: id})
	if !primary.IsRunning || primary.Mode != "chat" {
		t.Errorf("primary agent after the session lifecycle = %+v", primary)
	}
}

// "ask" on a queue task: the run continues, the work waits, and the user
// can then pick any action — here discard for one and keep for another.
func TestE2EAskThenChoose(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "1")
	e := newE2E(t)
	id, dir := e.project("ask", &pb.ProjectWorkflow{FinishAction: models.FinishAsk}, false)
	a := e.readyTask(id, "First")
	b := e.readyTask(id, "Second")

	if _, err := e.agents.StartAgent(e.ctx(), &pb.StartAgentRequest{ProjectId: id, Mode: "start-all", Parallel: 1}); err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	e.waitFor("both tasks to be waiting for a finish choice", 60*time.Second, func() bool {
		n := 0
		for _, s := range e.sessionsOf(id) {
			if s.State == SessionStateReadyToFinish {
				n++
			}
		}
		return n == 2 && len(e.running(id)) == 0
	})
	head := e.git(dir, "rev-parse", "HEAD")

	// A finish action is required to be a real choice.
	if _, err := e.sessions.FinishSession(e.ctx(), &pb.FinishSessionRequest{ProjectId: id, TaskNumber: a, Action: "ask"}); err == nil {
		t.Errorf("finishing with \"ask\" was accepted")
	}

	ta := e.task(id, a)
	if _, err := e.sessions.FinishSession(e.ctx(), &pb.FinishSessionRequest{ProjectId: id, TaskNumber: a, Action: models.FinishDiscard}); err != nil {
		t.Fatalf("discard: %v", err)
	}
	if fileExists(ta.WorktreePath) || e.git(dir, "branch", "--list", ta.Branch) != "" {
		t.Errorf("discard left the branch or worktree behind")
	}
	tb := e.task(id, b)
	if _, err := e.sessions.FinishSession(e.ctx(), &pb.FinishSessionRequest{ProjectId: id, TaskNumber: b, Action: models.FinishKeepWorktree}); err != nil {
		t.Fatalf("keep_worktree: %v", err)
	}
	if !fileExists(tb.WorktreePath) {
		t.Errorf("keep_worktree removed the worktree")
	}
	if e.git(dir, "rev-parse", "HEAD") != head {
		t.Errorf("checkout moved although neither action merges")
	}
	if n := len(e.sessionsOf(id)); n != 0 {
		t.Errorf("%d sessions still listed after both were finished", n)
	}
}

// One task can never run in two sessions, and a plain stop ends a whole
// parallel run.
func TestE2ETaskExclusivityAndStopRun(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "30")
	e := newE2E(t)
	id, _ := e.project("exclusive", &pb.ProjectWorkflow{FinishAction: models.FinishKeepBranch}, false)
	a := e.readyTask(id, "Long one")
	e.readyTask(id, "Long two")
	e.readyTask(id, "Long three")

	if _, err := e.agents.StartAgent(e.ctx(), &pb.StartAgentRequest{ProjectId: id, Mode: "task", TaskNumber: a}); err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	// Same task again, alongside: refused.
	if _, err := e.agents.StartAgent(e.ctx(), &pb.StartAgentRequest{ProjectId: id, Mode: "task", TaskNumber: a, NewSession: true}); err == nil ||
		!strings.Contains(err.Error(), "already running") {
		t.Fatalf("running one task in two sessions: err=%v", err)
	}
	// A different task alongside: allowed, in its own session.
	second, err := e.agents.StartAgent(e.ctx(), &pb.StartAgentRequest{ProjectId: id, Mode: "task", TaskNumber: a + 1, NewSession: true})
	if err != nil {
		t.Fatalf("StartAgent(new_session): %v", err)
	}
	if second.SessionId == "" {
		t.Fatalf("new_session did not get a session id: %+v", second)
	}
	if len(e.running(id)) != 2 {
		t.Fatalf("want 2 running, got %d", len(e.running(id)))
	}

	// Stop just the additional session…
	if _, err := e.agents.StopAgent(e.ctx(), &pb.ProjectId{ProjectId: id, SessionId: second.SessionId}); err != nil {
		t.Fatalf("StopAgent(session): %v", err)
	}
	e.waitFor("the additional session to stop", 20*time.Second, func() bool { return len(e.running(id)) == 1 })
	primary, _ := e.agents.GetAgentStatus(e.ctx(), &pb.ProjectId{ProjectId: id})
	if !primary.IsRunning || primary.TaskNumber != a {
		t.Fatalf("stopping a session disturbed the primary agent: %+v", primary)
	}
	if _, err := e.agents.StopAgent(e.ctx(), &pb.ProjectId{ProjectId: id}); err != nil {
		t.Fatalf("StopAgent: %v", err)
	}
	e.waitFor("the primary agent to stop", 20*time.Second, func() bool { return len(e.running(id)) == 0 })

	// …and a plain stop ends every lane of a parallel run without chaining.
	if _, err := e.agents.StartAgent(e.ctx(), &pb.StartAgentRequest{ProjectId: id, Mode: "start-all", Parallel: 3}); err != nil {
		t.Fatalf("StartAgent(start-all): %v", err)
	}
	e.waitFor("three lanes", 20*time.Second, func() bool { return len(e.running(id)) == 3 })
	if _, err := e.agents.StopAgent(e.ctx(), &pb.ProjectId{ProjectId: id}); err != nil {
		t.Fatalf("StopAgent(run): %v", err)
	}
	e.waitFor("all lanes to stop", 30*time.Second, func() bool { return len(e.running(id)) == 0 })
	time.Sleep(time.Second) // a chained restart would show up here
	if n := len(e.running(id)); n != 0 {
		t.Errorf("%d lanes restarted after a user stop", n)
	}
}

// Issue import end to end through the RPCs, with the GitHub calls stubbed.
func TestE2EIssueImport(t *testing.T) {
	e := newE2E(t)
	id, dir := e.project("issues", &pb.ProjectWorkflow{
		FinishAction: models.FinishPR, PrBaseRepo: "elastic/kibana", BranchTemplate: "fix/{issue}-{slug}",
	}, true)

	issues := map[int]gitpkg.Issue{
		101: {Number: 101, Title: "Crash on empty input", URL: "https://github.com/elastic/kibana/issues/101", State: "open", Body: "Steps to reproduce…", Labels: []string{"bug"}},
		102: {Number: 102, Title: "Add dark mode", URL: "https://github.com/elastic/kibana/issues/102", State: "open", Body: "Please."},
	}
	var listedRepo string
	prevList, prevGet := listIssuesFn, getIssueFn
	listIssuesFn = func(_ context.Context, _ string, opts gitpkg.ListIssuesOptions) ([]gitpkg.Issue, error) {
		listedRepo = opts.Repo
		return []gitpkg.Issue{issues[101], issues[102]}, nil
	}
	getIssueFn = func(_ context.Context, _, _ string, n int, withComments bool, _ string) (*gitpkg.Issue, error) {
		is, ok := issues[n]
		if !ok {
			return nil, fmt.Errorf("issue #%d not found", n)
		}
		if withComments {
			is.Comments = []gitpkg.IssueComment{{Author: "alice", Body: "Also on Linux."}}
		}
		return &is, nil
	}
	t.Cleanup(func() { listIssuesFn, getIssueFn = prevList, prevGet })

	list, err := e.tasks.ListGitHubIssues(e.ctx(), &pb.ListGitHubIssuesRequest{ProjectId: id, Labels: []string{"bug"}})
	if err != nil {
		t.Fatalf("ListGitHubIssues: %v", err)
	}
	if list.Repo != "elastic/kibana" || listedRepo != "elastic/kibana" {
		t.Errorf("issues read from %q, want the PR base repo elastic/kibana", list.Repo)
	}
	if len(list.Issues) != 2 || list.Issues[0].ImportedTaskNumber != 0 {
		t.Fatalf("list = %+v", list.Issues)
	}

	resp, err := e.tasks.ImportGitHubIssues(e.ctx(), &pb.ImportGitHubIssuesRequest{
		ProjectId: id, Numbers: []int32{101, 102, 101}, IncludeComments: true,
	})
	if err != nil {
		t.Fatalf("ImportGitHubIssues: %v", err)
	}
	if len(resp.Tasks) != 2 || len(resp.Skipped) != 0 {
		t.Fatalf("imported %d, skipped %v", len(resp.Tasks), resp.Skipped)
	}
	first := resp.Tasks[0]
	if first.Status != "draft" {
		t.Errorf("imported task status = %q, want draft by default", first.Status)
	}
	if first.Title != "Crash on empty input" || first.Source == nil || first.Source.Number != 101 || first.Source.Repo != "elastic/kibana" {
		t.Errorf("imported task = %+v", first)
	}
	for _, want := range []string{"Steps to reproduce…", "elastic/kibana#101", "**@alice:**", "Also on Linux."} {
		if !strings.Contains(first.Prompt, want) {
			t.Errorf("prompt missing %q:\n%s", want, first.Prompt)
		}
	}
	if first.ResolvedFinish != models.FinishPR {
		t.Errorf("resolved finish = %q", first.ResolvedFinish)
	}

	// Re-import: nothing new, both reported as skipped; the list now links them.
	again, err := e.tasks.ImportGitHubIssues(e.ctx(), &pb.ImportGitHubIssuesRequest{ProjectId: id, Numbers: []int32{101, 102}})
	if err != nil {
		t.Fatalf("re-import: %v", err)
	}
	if len(again.Tasks) != 0 || len(again.Skipped) != 2 {
		t.Errorf("re-import created %d tasks, skipped %v", len(again.Tasks), again.Skipped)
	}
	list, _ = e.tasks.ListGitHubIssues(e.ctx(), &pb.ListGitHubIssuesRequest{ProjectId: id})
	if list.Issues[0].ImportedTaskNumber != first.TaskNumber {
		t.Errorf("list does not link issue 101 to task %d: %+v", first.TaskNumber, list.Issues[0])
	}

	// An unknown issue fails without creating anything.
	if _, err := e.tasks.ImportGitHubIssues(e.ctx(), &pb.ImportGitHubIssuesRequest{ProjectId: id, Numbers: []int32{999}}); err == nil {
		t.Errorf("unknown issue imported")
	}
	if _, err := e.tasks.ImportGitHubIssues(e.ctx(), &pb.ImportGitHubIssuesRequest{ProjectId: id, Numbers: []int32{101}, Status: "done"}); err == nil {
		t.Errorf("import with status=done accepted")
	}

	// Running an imported task uses the issue number in its branch name.
	ready := "ready"
	if _, err := e.tasks.UpdateTask(e.ctx(), &pb.UpdateTaskRequest{ProjectId: id, TaskNumber: first.TaskNumber, Status: &ready}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.agents.StartAgent(e.ctx(), &pb.StartAgentRequest{ProjectId: id, Mode: "task", TaskNumber: first.TaskNumber}); err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	if got := e.task(id, first.TaskNumber).Branch; got != "fix/101-crash-on-empty-input" {
		t.Errorf("branch = %q, want fix/101-crash-on-empty-input", got)
	}
	_, _ = e.agents.StopAgent(e.ctx(), &pb.ProjectId{ProjectId: id})
	_ = dir
}

// Pull request tracking and follow-up sessions, end to end: a task is
// pushed, its PR's state is tracked (GitHub stubbed), failing checks raise
// attention, a follow-up session works on the same branch and pushes to it,
// and a merge removes the local branch — but never while a follow-up is
// still using it.
func TestE2EPullRequestTrackingAndFollowUp(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "1")
	prevRefresh := prRefreshAfterPush
	prRefreshAfterPush = 50 * time.Millisecond
	t.Cleanup(func() { prRefreshAfterPush = prevRefresh })

	e := newE2E(t)
	id, dir := e.project("prs", &pb.ProjectWorkflow{FinishAction: models.FinishPush, BranchTemplate: "fix/{number}-{slug}"}, true)
	remote := filepath.Join(e.home, "remote.git")
	e.git(dir, "init", "-q", "--bare", remote)
	e.git(dir, "remote", "add", "origin", remote)

	n := e.readyTask(id, "Crash on empty input")
	if _, err := e.agents.StartAgent(e.ctx(), &pb.StartAgentRequest{ProjectId: id, Mode: "task", TaskNumber: n}); err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	e.waitFor("the task to be pushed", 45*time.Second, func() bool {
		return e.task(id, n).FinishState == models.FinishStateFinished
	})
	branch := e.task(id, n).Branch
	firstTip := e.git(remote, "rev-parse", "refs/heads/"+branch)

	// The "pr" finish action would have recorded this; stand in for it.
	tk, _ := config.LoadTask(dir, int(n))
	tk.PRURL = "https://github.com/acme/app/pull/77"
	if err := config.SaveTask(dir, tk); err != nil {
		t.Fatal(err)
	}

	status := &gitpkg.PRStatus{State: gitpkg.PRStateOpen, Checks: gitpkg.PRChecksPending, HeadBranch: branch}
	var asked []gitpkg.PRRef
	prevStatus, prevNotes := getPRStatusFn, getPRReviewNotesFn
	getPRStatusFn = func(_ context.Context, _ string, ref gitpkg.PRRef) (*gitpkg.PRStatus, error) {
		asked = append(asked, ref)
		cp := *status
		return &cp, nil
	}
	getPRReviewNotesFn = func(context.Context, string, gitpkg.PRRef) ([]gitpkg.ReviewNote, error) {
		return []gitpkg.ReviewNote{{Author: "alice", Path: "src/a.go", Line: 12, Body: "This can be nil."}}, nil
	}
	t.Cleanup(func() { getPRStatusFn, getPRReviewNotesFn = prevStatus, prevNotes })

	refresh := func() *pb.Task {
		t.Helper()
		list, err := e.sessions.RefreshPullRequests(e.ctx(), &pb.ProjectId{ProjectId: id})
		if err != nil {
			t.Fatalf("RefreshPullRequests: %v", err)
		}
		for _, x := range list.Tasks {
			if x.TaskNumber == n {
				return x
			}
		}
		t.Fatalf("task %d missing from the PR list: %+v", n, list.Tasks)
		return nil
	}

	got := refresh()
	if got.PrState != "open" || got.PrChecks != "pending" || got.PrNumber != 77 || got.PrNeedsAttention || got.PrCheckedAt == nil {
		t.Fatalf("after first refresh: %+v", got)
	}
	if len(asked) != 1 || asked[0].Repo != "acme/app" || asked[0].Number != 77 {
		t.Errorf("gh asked about %+v", asked)
	}

	// Checks fail and a reviewer asks for changes → needs attention.
	status = &gitpkg.PRStatus{
		State: gitpkg.PRStateOpen, Checks: gitpkg.PRChecksFailing, Review: gitpkg.PRReviewChangesRequested, HeadBranch: branch,
		FailedChecks: []gitpkg.FailedCheck{{Name: "unit tests", Summary: "3 tests failed", URL: "https://ci/1"}},
		Reviews:      []gitpkg.ReviewNote{{Author: "alice", State: "changes_requested", Body: "Please add a test."}},
	}
	got = refresh()
	if got.PrChecks != "failing" || got.PrReview != "changes_requested" || !got.PrNeedsAttention {
		t.Fatalf("failing PR not flagged: %+v", got)
	}

	// Follow up on it.
	fu, err := e.sessions.StartFollowUp(e.ctx(), &pb.StartFollowUpRequest{ProjectId: id, TaskNumber: n, Prompt: "Keep the API stable."})
	if err != nil {
		t.Fatalf("StartFollowUp: %v", err)
	}
	if fu.Branch != branch || fu.Kind != models.TaskKindSession || fu.FinishAction != models.FinishPush || !fu.IsRunning {
		t.Fatalf("follow-up session = %+v", fu)
	}
	fuTask := e.task(id, fu.TaskNumber)
	if fuTask.FollowUpOf != n || fuTask.PrUrl != "" {
		t.Errorf("follow-up task = follow_up_of %d, pr_url %q", fuTask.FollowUpOf, fuTask.PrUrl)
	}
	for _, want := range []string{"Keep the API stable.", "unit tests: 3 tests failed", "Please add a test.", "`src/a.go:12`", "This can be nil."} {
		if !strings.Contains(fuTask.Prompt, want) {
			t.Errorf("follow-up prompt missing %q:\n%s", want, fuTask.Prompt)
		}
	}
	if got := e.git(fu.WorktreePath, "rev-parse", "--abbrev-ref", "HEAD"); got != branch {
		t.Fatalf("follow-up works on %q, want the PR branch %q", got, branch)
	}
	// A second follow-up on the same PR is refused while this one is open.
	if _, err := e.sessions.StartFollowUp(e.ctx(), &pb.StartFollowUpRequest{ProjectId: id, TaskNumber: n}); err == nil ||
		!strings.Contains(err.Error(), "already has a follow-up") {
		t.Errorf("second follow-up: err=%v", err)
	}

	e.waitFor("the follow-up to commit", 20*time.Second, func() bool {
		return e.git(dir, "rev-parse", branch) != firstTip
	})

	// The PR merges while the follow-up is still open: the branch must stay.
	status = &gitpkg.PRStatus{State: gitpkg.PRStateMerged, HeadBranch: branch}
	if got = refresh(); got.PrState != "merged" {
		t.Fatalf("merged not recorded: %+v", got)
	}
	if e.git(dir, "branch", "--list", branch) == "" || !fileExists(fu.WorktreePath) {
		t.Fatalf("the merge cleanup removed a branch a follow-up session is still using")
	}

	// Reopen the scenario as "still open" and finish the follow-up with a
	// push: the remote branch (the PR) gets the new commit.
	tk, _ = config.LoadTask(dir, int(n))
	tk.PRState = "open"
	if err := config.SaveTask(dir, tk); err != nil {
		t.Fatal(err)
	}
	status = &gitpkg.PRStatus{State: gitpkg.PRStateOpen, Checks: gitpkg.PRChecksPending, HeadBranch: branch}
	if _, err := e.sessions.FinishSession(e.ctx(), &pb.FinishSessionRequest{ProjectId: id, TaskNumber: fu.TaskNumber, Action: models.FinishPush}); err != nil {
		t.Fatalf("finish follow-up: %v", err)
	}
	newTip := e.git(remote, "rev-parse", "refs/heads/"+branch)
	if newTip == firstTip {
		t.Fatalf("the follow-up's commit was not pushed to the PR branch")
	}
	if files := e.git(remote, "ls-tree", "--name-only", branch); !strings.Contains(files, fmt.Sprintf("session-%04d.txt", fu.TaskNumber)) {
		t.Errorf("pushed branch lacks the follow-up's work:\n%s", files)
	}
	// The push triggers a re-read, so the stale "failing" clears on its own.
	e.waitFor("the PR to be re-read after the push", 10*time.Second, func() bool {
		return e.task(id, n).PrChecks == "pending"
	})

	// Now the PR merges with nothing in flight: the kept local branch goes.
	status = &gitpkg.PRStatus{State: gitpkg.PRStateMerged, HeadBranch: branch}
	if got = refresh(); got.PrState != "merged" || got.PrNeedsAttention {
		t.Fatalf("after merge: %+v", got)
	}
	if out := e.git(dir, "branch", "--list", branch); out != "" {
		t.Errorf("local branch %q not removed after the PR merged", branch)
	}
	// A merged PR is no longer polled, and cannot be followed up.
	before := len(asked)
	refresh()
	if len(asked) != before {
		t.Errorf("a merged PR was polled again")
	}
	if _, err := e.sessions.StartFollowUp(e.ctx(), &pb.StartFollowUpRequest{ProjectId: id, TaskNumber: n}); err == nil {
		t.Errorf("follow-up on a merged PR was allowed")
	}
	// A task without a PR cannot be followed up either.
	other := e.readyTask(id, "No PR here")
	if _, err := e.sessions.StartFollowUp(e.ctx(), &pb.StartFollowUpRequest{ProjectId: id, TaskNumber: other}); err == nil ||
		!strings.Contains(err.Error(), "no pull request") {
		t.Errorf("follow-up without a PR: err=%v", err)
	}
}

// A session started with workspace "main" works in the project's own
// checkout: no task, no branch, no worktree. It runs next to the primary
// agent, is reported as an interactive session in the main workspace, and
// leaves nothing waiting for a finish action when stopped.
func TestE2EMainCheckoutSession(t *testing.T) {
	e := newE2E(t)
	id, dir := e.project("main-session", nil, false)

	if _, err := e.agents.StartAgent(e.ctx(), &pb.StartAgentRequest{ProjectId: id, Mode: "chat"}); err != nil {
		t.Fatalf("StartAgent(chat): %v", err)
	}

	if _, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, Workspace: "main", Finish: models.FinishPR}); err == nil {
		t.Errorf("a main-checkout session accepted a finish action")
	}
	if _, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, Workspace: "elsewhere"}); err == nil {
		t.Errorf("an unknown workspace was accepted")
	}

	sess, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, Workspace: "main", Prompt: "Tidy the readme"})
	if err != nil {
		t.Fatalf("StartSession(main): %v", err)
	}
	if sess.SessionId == "" || !sess.IsRunning || sess.Mode != "session" {
		t.Fatalf("session = %+v", sess)
	}
	if sess.Workspace != SessionWorkspaceMain || !sess.Interactive {
		t.Errorf("workspace = %q interactive = %v, want main / true", sess.Workspace, sess.Interactive)
	}
	if sess.TaskNumber != 0 || sess.Branch != "" || sess.WorktreePath != "" || sess.FinishAction != "" {
		t.Errorf("a main-checkout session got a task or workspace: %+v", sess)
	}
	if sess.Title != "Tidy the readme" {
		t.Errorf("title = %q, want the prompt's first line", sess.Title)
	}

	// It works in the project directory itself, with the prompt as its
	// first message.
	e.waitFor("the session to work in the checkout", 20*time.Second, func() bool {
		return fileExists(filepath.Join(dir, "session-0000.txt"))
	})
	data, _ := os.ReadFile(filepath.Join(dir, "session-0000.txt"))
	if !strings.Contains(string(data), "Tidy the readme") {
		t.Errorf("session did not receive its prompt: %q", data)
	}

	// The primary chat was not displaced, and both are listed with their
	// workspace and type.
	primary, _ := e.agents.GetAgentStatus(e.ctx(), &pb.ProjectId{ProjectId: id})
	if !primary.IsRunning || primary.Mode != "chat" {
		t.Fatalf("primary agent = %+v, want chat still running", primary)
	}
	var sawChat, sawSession bool
	for _, s := range e.sessionsOf(id) {
		switch s.SessionId {
		case "":
			sawChat = s.Workspace == SessionWorkspaceMain && s.Interactive
		case sess.SessionId:
			sawSession = s.Workspace == SessionWorkspaceMain && s.Interactive
		}
	}
	if !sawChat || !sawSession {
		t.Errorf("listing: chat ok=%v session ok=%v, want both interactive in main", sawChat, sawSession)
	}

	// The Telegram seam sees the same list, and refuses to stop the
	// project's main agent through /session stop.
	tg := &telegramSessionController{svc: e.srv.sessions}
	infos, err := tg.ListSessions(id)
	if err != nil || len(infos) != 2 {
		t.Fatalf("telegram ListSessions = %+v, %v; want 2 sessions", infos, err)
	}
	for _, info := range infos {
		if !info.Interactive || info.Workspace != SessionWorkspaceMain || !info.Running {
			t.Errorf("telegram session info = %+v, want a running interactive session in main", info)
		}
	}
	if _, err := tg.StopSession(id, int(primary.Slot)); err == nil || !strings.Contains(err.Error(), "/stop") {
		t.Errorf("stopping the main agent's slot through the session seam: err = %v", err)
	}
	if _, err := tg.StopSession(id, 15); err == nil {
		t.Errorf("stopping an empty slot succeeded")
	}

	// No task was recorded, so nothing waits for a finish action afterwards.
	if tasks, _ := config.LoadActiveTasks(dir); len(tasks) != 0 {
		t.Errorf("a main-checkout session recorded %d task(s)", len(tasks))
	}
	if stopped, err := tg.StopSession(id, int(sess.Slot)); err != nil || stopped.SessionID != sess.SessionId {
		t.Fatalf("telegram StopSession = %+v, %v", stopped, err)
	}
	e.waitFor("the session to be gone", 20*time.Second, func() bool {
		for _, s := range e.sessionsOf(id) {
			if s.SessionId == sess.SessionId || s.State == SessionStateReadyToFinish {
				return false
			}
		}
		return true
	})
}
