package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	gitpkg "github.com/watchfire-io/watchfire/internal/daemon/git"
	"github.com/watchfire-io/watchfire/internal/daemon/notify"
	"github.com/watchfire-io/watchfire/internal/models"
)

// --- real-git fixtures -----------------------------------------------------

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRepo creates a git repository with one commit on main and a
// .watchfire project in it. HOME is isolated so nothing touches the real
// ~/.watchfire.
func newRepo(t *testing.T, mutate func(p *models.Project)) (string, *models.Project) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "config", "user.name", "t")
	git(t, dir, "config", "user.email", "t@example.com")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".watchfire/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "init")

	p := models.NewProject("proj-1", "demo", dir)
	if mutate != nil {
		mutate(p)
	}
	if err := config.EnsureProjectDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveProject(dir, p); err != nil {
		t.Fatal(err)
	}
	return dir, p
}

func newTask(t *testing.T, dir string, n int, title string, mutate func(*models.Task)) *models.Task {
	t.Helper()
	task := models.NewTask("abcd1234", n, title, "do the thing")
	task.Status = models.TaskStatusReady
	if mutate != nil {
		mutate(task)
	}
	if err := config.SaveTask(dir, task); err != nil {
		t.Fatal(err)
	}
	return task
}

// commitIn writes a file in a worktree and commits it.
func commitIn(t *testing.T, wt, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(wt, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, wt, "add", "-A")
	git(t, wt, "commit", "-q", "-m", "work: "+name)
}

func markDone(t *testing.T, dir string, task *models.Task) *models.Task {
	t.Helper()
	fresh, err := config.LoadTask(dir, task.TaskNumber)
	if err != nil || fresh == nil {
		t.Fatalf("reload task: %v", err)
	}
	fresh.MarkDone(true, "")
	if err := config.SaveTask(dir, fresh); err != nil {
		t.Fatal(err)
	}
	return fresh
}

// testFns is the production function table with the network-facing calls
// replaced: OpenPR is recorded, notifications are collected.
type recorder struct {
	prOpts   []gitpkg.OpenPROptions
	prErr    error
	notified []notify.Notification
}

func (r *recorder) fns() taskDoneFns {
	f := defaultTaskDoneFns
	f.OpenPR = func(_ context.Context, opts gitpkg.OpenPROptions) (*gitpkg.PRResult, error) {
		r.prOpts = append(r.prOpts, opts)
		if r.prErr != nil {
			return nil, r.prErr
		}
		return &gitpkg.PRResult{URL: "https://github.com/acme/app/pull/7", Number: 7, Branch: opts.Branch}, nil
	}
	f.EmitNotification = func(_ *notify.Bus, n notify.Notification) error {
		r.notified = append(r.notified, n)
		return nil
	}
	f.LoadIntegrations = func() (*models.IntegrationsConfig, error) { return &models.IntegrationsConfig{}, nil }
	f.RecordCodeStats = nil
	f.ComputeCodeStats = nil
	return f
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// --- workspace planning ----------------------------------------------------

func TestLegacyProjectKeepsV10Layout(t *testing.T) {
	dir, p := newRepo(t, nil)
	task := newTask(t, dir, 1, "Add login", nil)

	ws, created, err := PrepareWorkspace(dir, p, task)
	if err != nil {
		t.Fatalf("PrepareWorkspace: %v", err)
	}
	if !created || ws.Managed {
		t.Fatalf("created=%v managed=%v, want created and not managed", created, ws.Managed)
	}
	if ws.Branch != "watchfire/0001" {
		t.Errorf("branch = %q, want watchfire/0001", ws.Branch)
	}
	if want := filepath.Join(dir, ".watchfire", "worktrees", "0001"); ws.Path != want {
		t.Errorf("path = %q, want %q", ws.Path, want)
	}
	// Nothing is recorded on a legacy task: the file stays a v10 file.
	fresh, _ := config.LoadTask(dir, 1)
	if fresh.Branch != "" || fresh.WorktreePath != "" {
		t.Errorf("legacy task gained workspace fields: %+v", fresh)
	}
}

func TestManagedWorkspaceIsRecordedAndStable(t *testing.T) {
	dir, p := newRepo(t, func(p *models.Project) { p.FinishAction = models.FinishKeepBranch })
	task := newTask(t, dir, 7, "Fix the login redirect!", nil)

	ws, created, err := PrepareWorkspace(dir, p, task)
	if err != nil {
		t.Fatalf("PrepareWorkspace: %v", err)
	}
	if !created || !ws.Managed {
		t.Fatalf("created=%v managed=%v", created, ws.Managed)
	}
	if ws.Branch != "watchfire/0007-fix-the-login-redirect" {
		t.Errorf("branch = %q", ws.Branch)
	}
	fresh, _ := config.LoadTask(dir, 7)
	if fresh.Branch != ws.Branch || fresh.WorktreePath != ws.Path {
		t.Fatalf("workspace not recorded on task: %+v", fresh)
	}

	// Renaming the task later must not move its branch.
	fresh.Title = "Something else entirely"
	if stepErr := config.SaveTask(dir, fresh); stepErr != nil {
		t.Fatal(stepErr)
	}
	again, created2, err := PrepareWorkspace(dir, p, fresh)
	if err != nil || created2 {
		t.Fatalf("second prepare: created=%v err=%v", created2, err)
	}
	if again != ws {
		t.Errorf("workspace changed after rename: %+v vs %+v", again, ws)
	}
}

func TestManagedWorkspaceNeverTakesOverAnExistingBranch(t *testing.T) {
	dir, p := newRepo(t, func(p *models.Project) { p.FinishAction = models.FinishKeepBranch })
	// A branch somebody kept from an earlier task with the same number/title.
	git(t, dir, "branch", "watchfire/0001-add-login")
	kept := git(t, dir, "rev-parse", "watchfire/0001-add-login")

	task := newTask(t, dir, 1, "Add login", nil)
	ws, _, err := PrepareWorkspace(dir, p, task)
	if err != nil {
		t.Fatalf("PrepareWorkspace: %v", err)
	}
	if ws.Branch != "watchfire/0001-add-login-2" {
		t.Errorf("branch = %q, want a -2 suffix", ws.Branch)
	}
	if got := git(t, dir, "rev-parse", "watchfire/0001-add-login"); got != kept {
		t.Errorf("the kept branch moved: %s → %s", kept, got)
	}
}

func TestBranchTemplateAndIssueNumber(t *testing.T) {
	dir, p := newRepo(t, func(p *models.Project) { p.BranchTemplate = "fix/{issue}-{slug}" })
	task := newTask(t, dir, 3, "Crash on empty input", func(tk *models.Task) {
		tk.Source = &models.TaskSource{Kind: models.TaskSourceGitHubIssue, Repo: "acme/app", Number: 412}
	})
	ws, _, err := PrepareWorkspace(dir, p, task)
	if err != nil {
		t.Fatalf("PrepareWorkspace: %v", err)
	}
	if ws.Branch != "fix/412-crash-on-empty-input" {
		t.Errorf("branch = %q", ws.Branch)
	}
	if got := git(t, ws.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != ws.Branch {
		t.Errorf("worktree is on %q", got)
	}
}

func TestWorktreeRootOutsideRepository(t *testing.T) {
	root := filepath.Join(t.TempDir(), "wt-root")
	dir, p := newRepo(t, func(p *models.Project) { p.WorktreeRoot = root })
	task := newTask(t, dir, 2, "Tidy imports", nil)

	ws, _, err := PrepareWorkspace(dir, p, task)
	if err != nil {
		t.Fatalf("PrepareWorkspace: %v", err)
	}
	want := filepath.Join(root, "proj-1", "0002-tidy-imports")
	if ws.Path != want {
		t.Errorf("path = %q, want %q", ws.Path, want)
	}
	if config.IsInside(dir, ws.Path) {
		t.Errorf("worktree %q is inside the repository %q", ws.Path, dir)
	}
	if !exists(filepath.Join(ws.Path, "README.md")) {
		t.Errorf("worktree has no checkout")
	}
	// The prompt must point at the task file by absolute path.
	pw := PromptWorkspace(dir, p, task, ws)
	if pw.TaskFile != config.TaskFile(dir, 2) || pw.WorktreeDir != ws.Path {
		t.Errorf("prompt workspace = %+v", pw)
	}
}

func TestBaseRefBranchesFromFetchedRemote(t *testing.T) {
	dir, p := newRepo(t, nil)

	// "upstream" is ahead of the local checkout by one commit.
	upstream := filepath.Join(t.TempDir(), "upstream.git")
	git(t, dir, "clone", "-q", "--bare", dir, upstream)
	scratch := filepath.Join(t.TempDir(), "scratch")
	git(t, dir, "clone", "-q", upstream, scratch)
	git(t, scratch, "config", "user.name", "t")
	git(t, scratch, "config", "user.email", "t@example.com")
	commitIn(t, scratch, "upstream-only.txt", "x\n")
	git(t, scratch, "push", "-q", "origin", "HEAD:main")
	upstreamTip := git(t, scratch, "rev-parse", "HEAD")

	git(t, dir, "remote", "add", "upstream", upstream)
	p.BaseRef = "upstream/main"
	if err := config.SaveProject(dir, p); err != nil {
		t.Fatal(err)
	}
	localTip := git(t, dir, "rev-parse", "HEAD")
	if localTip == upstreamTip {
		t.Fatal("fixture error: upstream is not ahead")
	}

	task := newTask(t, dir, 1, "Use the upstream base", nil)
	ws, _, err := PrepareWorkspace(dir, p, task)
	if err != nil {
		t.Fatalf("PrepareWorkspace: %v", err)
	}
	// The branch starts at the freshly fetched upstream tip, not local HEAD,
	// and the local checkout did not move.
	if got := git(t, ws.Path, "rev-parse", "HEAD"); got != upstreamTip {
		t.Errorf("worktree HEAD = %s, want upstream tip %s", got, upstreamTip)
	}
	if got := git(t, dir, "rev-parse", "HEAD"); got != localTip {
		t.Errorf("local checkout moved to %s", got)
	}
	if PRBaseBranch(dir, p) != "main" {
		t.Errorf("PRBaseBranch = %q, want main", PRBaseBranch(dir, p))
	}
}

func TestUnknownBaseRefIsAnError(t *testing.T) {
	dir, p := newRepo(t, func(p *models.Project) { p.BaseRef = "nope/main" })
	task := newTask(t, dir, 1, "x", nil)
	if _, _, err := PrepareWorkspace(dir, p, task); err == nil || !strings.Contains(err.Error(), "base ref") {
		t.Fatalf("err = %v, want a base-ref error", err)
	}
}

// --- finish actions --------------------------------------------------------

func prepared(t *testing.T, finish string, mutate func(p *models.Project)) (dir string, p *models.Project, task *models.Task, ws config.Workspace) {
	t.Helper()
	dir, p = newRepo(t, func(p *models.Project) {
		p.FinishAction = finish
		if mutate != nil {
			mutate(p)
		}
	})
	task = newTask(t, dir, 1, "Add login", nil)
	var err error
	ws, _, err = PrepareWorkspace(dir, p, task)
	if err != nil {
		t.Fatalf("PrepareWorkspace: %v", err)
	}
	commitIn(t, ws.Path, "login.go", "package login\n")
	task = markDone(t, dir, task)
	return dir, p, task, ws
}

func TestFinishAskKeepsEverythingAndWaits(t *testing.T) {
	dir, _, _, ws := prepared(t, models.FinishAsk, nil)
	rec := &recorder{}
	mainBefore := git(t, dir, "rev-parse", "main")

	res := handleTaskDoneWith(rec.fns(), dir, 1, ws.Path, nil)
	if res.Outcome != TaskDoneOK {
		t.Fatalf("outcome = %v", res.Outcome)
	}
	got, _ := config.LoadTask(dir, 1)
	if got.FinishState != models.FinishStatePending {
		t.Errorf("finish_state = %q, want pending", got.FinishState)
	}
	if !exists(ws.Path) || !branchExists(dir, ws.Branch) {
		t.Errorf("ask must keep worktree and branch")
	}
	if git(t, dir, "rev-parse", "main") != mainBefore {
		t.Errorf("main moved")
	}
	if len(rec.prOpts) != 0 {
		t.Errorf("ask opened a PR")
	}
}

func TestFinishMergeLandsOnCheckedOutBranch(t *testing.T) {
	dir, _, _, ws := prepared(t, models.FinishMerge, nil)
	res := handleTaskDoneWith((&recorder{}).fns(), dir, 1, ws.Path, nil)
	if res.Outcome != TaskDoneOK {
		t.Fatalf("outcome = %v (%s)", res.Outcome, res.Reason)
	}
	if !exists(filepath.Join(dir, "login.go")) {
		t.Errorf("merged file missing from the main checkout")
	}
	if exists(ws.Path) || branchExists(dir, ws.Branch) {
		t.Errorf("merge must remove worktree and branch")
	}
	got, _ := config.LoadTask(dir, 1)
	if got.FinishState != models.FinishStateFinished || got.FinishedWith != models.FinishMerge {
		t.Errorf("task = state %q with %q", got.FinishState, got.FinishedWith)
	}
}

func TestFinishKeepBranchRemovesOnlyTheWorktree(t *testing.T) {
	dir, _, _, ws := prepared(t, models.FinishKeepBranch, nil)
	mainBefore := git(t, dir, "rev-parse", "main")
	res := handleTaskDoneWith((&recorder{}).fns(), dir, 1, ws.Path, nil)
	if res.Outcome != TaskDoneOK {
		t.Fatalf("outcome = %v", res.Outcome)
	}
	if exists(ws.Path) {
		t.Errorf("worktree still there")
	}
	if !branchExists(dir, ws.Branch) {
		t.Errorf("branch was deleted")
	}
	if git(t, dir, "rev-parse", "main") != mainBefore {
		t.Errorf("main moved")
	}
}

func TestFinishKeepWorktreeLeavesEverything(t *testing.T) {
	dir, _, _, ws := prepared(t, models.FinishKeepWorktree, nil)
	handleTaskDoneWith((&recorder{}).fns(), dir, 1, ws.Path, nil)
	if !exists(ws.Path) || !branchExists(dir, ws.Branch) {
		t.Errorf("keep_worktree removed something")
	}
	got, _ := config.LoadTask(dir, 1)
	if got.FinishState != models.FinishStateFinished {
		t.Errorf("finish_state = %q", got.FinishState)
	}
}

func TestFinishCommitsUncommittedWorkFirst(t *testing.T) {
	dir, _, _, ws := prepared(t, models.FinishKeepBranch, nil)
	// The agent left an edit uncommitted.
	if err := os.WriteFile(filepath.Join(ws.Path, "forgot.txt"), []byte("oops\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	handleTaskDoneWith((&recorder{}).fns(), dir, 1, ws.Path, nil)
	if out := git(t, dir, "ls-tree", "-r", "--name-only", ws.Branch); !strings.Contains(out, "forgot.txt") {
		t.Errorf("uncommitted file was lost; branch has:\n%s", out)
	}
}

func TestFinishPushPushesToConfiguredRemote(t *testing.T) {
	dir, p, _, ws := prepared(t, models.FinishPush, nil)
	fork := filepath.Join(t.TempDir(), "fork.git")
	git(t, dir, "init", "-q", "--bare", fork)
	git(t, dir, "remote", "add", "fork", fork)
	p.PushRemote = "fork"
	if err := config.SaveProject(dir, p); err != nil {
		t.Fatal(err)
	}

	res := handleTaskDoneWith((&recorder{}).fns(), dir, 1, ws.Path, nil)
	if res.Outcome != TaskDoneOK {
		t.Fatalf("outcome = %v", res.Outcome)
	}
	if got := git(t, fork, "rev-parse", "refs/heads/"+ws.Branch); got != git(t, dir, "rev-parse", ws.Branch) {
		t.Errorf("fork does not have the branch tip")
	}
	if exists(ws.Path) || !branchExists(dir, ws.Branch) {
		t.Errorf("push must remove the worktree and keep the local branch")
	}
}

func TestFinishPRUsesForkAndUpstreamSettings(t *testing.T) {
	dir, _, _, ws := prepared(t, models.FinishPR, func(p *models.Project) {
		p.PushRemote = "fork"
		p.PRBaseRepo = "elastic/kibana"
		p.PRBaseBranch = "main"
		p.PRDraft = true
	})
	// Give the task an issue source so the PR closes it.
	task, _ := config.LoadTask(dir, 1)
	task.Source = &models.TaskSource{Kind: models.TaskSourceGitHubIssue, Repo: "elastic/kibana", Number: 99}
	if err := config.SaveTask(dir, task); err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}

	res := handleTaskDoneWith(rec.fns(), dir, 1, ws.Path, nil)
	if res.Outcome != TaskDoneOK {
		t.Fatalf("outcome = %v", res.Outcome)
	}
	if len(rec.prOpts) != 1 {
		t.Fatalf("OpenPR called %d times", len(rec.prOpts))
	}
	o := rec.prOpts[0]
	if o.Branch != ws.Branch || o.PushRemote != "fork" || o.BaseRepo != "elastic/kibana" || o.BaseBranch != "main" {
		t.Errorf("PR options = %+v", o)
	}
	if !o.DraftDefault {
		t.Errorf("pr_draft not honored")
	}
	if o.Title != "Add login" {
		t.Errorf("title = %q, want the plain task title", o.Title)
	}
	if o.ClosesIssue != "elastic/kibana#99" {
		t.Errorf("ClosesIssue = %q", o.ClosesIssue)
	}
	got, _ := config.LoadTask(dir, 1)
	if got.PRURL == "" || got.FinishedWith != models.FinishPR || got.FinishState != models.FinishStateFinished {
		t.Errorf("task after PR = %+v", got)
	}
	// Local branch is kept for follow-ups; the checkout is gone.
	if exists(ws.Path) || !branchExists(dir, ws.Branch) {
		t.Errorf("pr must remove the worktree and keep the local branch")
	}
}

// The central safety property on a repository the user does not own: a PR
// that cannot be opened must never turn into a local merge.
func TestFailedPRNeverFallsBackToLocalMerge(t *testing.T) {
	dir, _, _, ws := prepared(t, models.FinishPR, nil)
	mainBefore := git(t, dir, "rev-parse", "main")
	rec := &recorder{prErr: gitpkg.ErrGHUnavailable}

	res := handleTaskDoneWith(rec.fns(), dir, 1, ws.Path, nil)
	if res.Outcome != TaskDoneOK {
		t.Fatalf("outcome = %v — a failed PR must not halt the queue", res.Outcome)
	}
	if git(t, dir, "rev-parse", "main") != mainBefore {
		t.Fatalf("main moved: the failed PR was merged locally")
	}
	if exists(filepath.Join(dir, "login.go")) {
		t.Fatalf("work appeared in the main checkout")
	}
	if !exists(ws.Path) || !branchExists(dir, ws.Branch) {
		t.Errorf("work was not kept")
	}
	got, _ := config.LoadTask(dir, 1)
	if got.FinishState != models.FinishStatePending || got.FinishError == "" {
		t.Errorf("task = state %q error %q, want pending with a reason", got.FinishState, got.FinishError)
	}
	if len(rec.notified) != 1 || rec.notified[0].Kind != notify.KindTaskFailed {
		t.Errorf("notifications = %+v, want one task-failed", rec.notified)
	}
}

func TestFinishPRWithNoCommitsPublishesNothing(t *testing.T) {
	dir, p := newRepo(t, func(p *models.Project) { p.FinishAction = models.FinishPR })
	task := newTask(t, dir, 1, "Nothing to do", nil)
	ws, _, err := PrepareWorkspace(dir, p, task)
	if err != nil {
		t.Fatal(err)
	}
	markDone(t, dir, task)
	rec := &recorder{}
	handleTaskDoneWith(rec.fns(), dir, 1, ws.Path, nil)
	if len(rec.prOpts) != 0 {
		t.Errorf("opened a PR for an empty branch")
	}
	got, _ := config.LoadTask(dir, 1)
	if got.FinishState != models.FinishStateFinished || got.FinishError == "" {
		t.Errorf("task = %+v", got)
	}
}

func TestPerTaskFinishOverridesProject(t *testing.T) {
	dir, p := newRepo(t, func(p *models.Project) { p.FinishAction = models.FinishMerge })
	task := newTask(t, dir, 1, "Override", func(tk *models.Task) { tk.Finish = models.FinishKeepBranch })
	ws, _, err := PrepareWorkspace(dir, p, task)
	if err != nil {
		t.Fatal(err)
	}
	commitIn(t, ws.Path, "a.txt", "a\n")
	markDone(t, dir, task)
	mainBefore := git(t, dir, "rev-parse", "main")
	handleTaskDoneWith((&recorder{}).fns(), dir, 1, ws.Path, nil)
	if git(t, dir, "rev-parse", "main") != mainBefore {
		t.Errorf("task override ignored: project merge ran")
	}
	if !branchExists(dir, ws.Branch) {
		t.Errorf("branch not kept")
	}
}

// --- explicit finish (FinishTask) -----------------------------------------

func TestFinishTaskAppliesChosenActionToPendingWork(t *testing.T) {
	dir, _, _, ws := prepared(t, models.FinishAsk, nil)
	rec := &recorder{}
	handleTaskDoneWith(rec.fns(), dir, 1, ws.Path, nil) // → pending

	got, err := finishTaskWith(rec.fns(), dir, 1, models.FinishMerge, nil)
	if err != nil {
		t.Fatalf("FinishTask: %v", err)
	}
	if got.FinishState != models.FinishStateFinished || got.FinishedWith != models.FinishMerge {
		t.Errorf("task = %+v", got)
	}
	if !exists(filepath.Join(dir, "login.go")) {
		t.Errorf("merge did not land")
	}
	// A second finish is refused instead of acting twice.
	if _, err := finishTaskWith(rec.fns(), dir, 1, models.FinishMerge, nil); err == nil {
		t.Errorf("finishing twice was allowed")
	}
}

func TestFinishTaskDiscardRemovesBranchAndWorktree(t *testing.T) {
	dir, _, _, ws := prepared(t, models.FinishAsk, nil)
	rec := &recorder{}
	handleTaskDoneWith(rec.fns(), dir, 1, ws.Path, nil)
	if _, err := finishTaskWith(rec.fns(), dir, 1, models.FinishDiscard, nil); err != nil {
		t.Fatalf("discard: %v", err)
	}
	if exists(ws.Path) || branchExists(dir, ws.Branch) {
		t.Errorf("discard left something behind")
	}
}

func TestFinishTaskMarksAnUnfinishedSessionDone(t *testing.T) {
	dir, p := newRepo(t, nil)
	task := newTask(t, dir, 1, "Poke at the parser", func(tk *models.Task) { tk.Kind = models.TaskKindSession })
	ws, _, err := PrepareWorkspace(dir, p, task)
	if err != nil {
		t.Fatal(err)
	}
	if !ws.Managed {
		t.Fatalf("a session must use a managed workspace")
	}
	commitIn(t, ws.Path, "p.txt", "p\n")

	// Agent exit on a session that is not done: nothing happens to the work.
	res := handleTaskDoneWith((&recorder{}).fns(), dir, 1, ws.Path, nil)
	if res.Outcome != TaskDoneOK || !exists(ws.Path) {
		t.Fatalf("session work was touched on agent exit")
	}

	got, err := finishTaskWith((&recorder{}).fns(), dir, 1, models.FinishKeepBranch, nil)
	if err != nil {
		t.Fatalf("FinishTask: %v", err)
	}
	if got.Status != models.TaskStatusDone || got.Success == nil || !*got.Success {
		t.Errorf("session not marked done: %+v", got)
	}
}

func TestFinishTaskRejectsBadInput(t *testing.T) {
	dir, _, _, ws := prepared(t, models.FinishAsk, nil)
	rec := &recorder{}
	handleTaskDoneWith(rec.fns(), dir, 1, ws.Path, nil)
	for _, action := range []string{"", models.FinishAsk, "yolo"} {
		if _, err := finishTaskWith(rec.fns(), dir, 1, action, nil); err == nil {
			t.Errorf("action %q accepted", action)
		}
	}
	if _, err := finishTaskWith(rec.fns(), dir, 99, models.FinishMerge, nil); err == nil {
		t.Errorf("missing task accepted")
	}
}

func TestFinishTaskSurfacesPRFailureAndStaysPending(t *testing.T) {
	dir, _, _, ws := prepared(t, models.FinishAsk, nil)
	rec := &recorder{}
	handleTaskDoneWith(rec.fns(), dir, 1, ws.Path, nil)
	rec.prErr = errors.New("HTTP 422")
	_, err := finishTaskWith(rec.fns(), dir, 1, models.FinishPR, nil)
	if err == nil || !strings.Contains(err.Error(), "422") {
		t.Fatalf("err = %v, want the PR failure", err)
	}
	got, _ := config.LoadTask(dir, 1)
	if got.FinishState != models.FinishStatePending {
		t.Errorf("finish_state = %q, want pending so another action can be chosen", got.FinishState)
	}
	// And another action still works afterwards.
	if _, err := finishTaskWith(rec.fns(), dir, 1, models.FinishKeepBranch, nil); err != nil {
		t.Errorf("follow-up finish failed: %v", err)
	}
}

// --- retry after the worktree was removed ----------------------------------

func TestPrepareWorkspaceReattachesKeptBranch(t *testing.T) {
	dir, p, _, ws := prepared(t, models.FinishKeepBranch, nil)
	handleTaskDoneWith((&recorder{}).fns(), dir, 1, ws.Path, nil) // worktree gone, branch kept
	tip := git(t, dir, "rev-parse", ws.Branch)

	task, _ := config.LoadTask(dir, 1)
	again, created, err := PrepareWorkspace(dir, p, task)
	if err != nil || !created {
		t.Fatalf("re-prepare: created=%v err=%v", created, err)
	}
	if again.Branch != ws.Branch {
		t.Errorf("branch changed to %q", again.Branch)
	}
	if got := git(t, again.Path, "rev-parse", "HEAD"); got != tip {
		t.Errorf("re-attached worktree lost commits: %s vs %s", got, tip)
	}
}

// --- setup command wrapper --------------------------------------------------

func TestSetupWrapperRunsOnceThenExecsAgent(t *testing.T) {
	dir, p := newRepo(t, func(p *models.Project) { p.FinishAction = models.FinishAsk })
	task := newTask(t, dir, 1, "Setup", nil)
	ws, _, err := PrepareWorkspace(dir, p, task)
	if err != nil {
		t.Fatal(err)
	}
	counter := filepath.Join(t.TempDir(), "count")
	setup := "echo run >> " + counter

	run := func() string {
		bin, args := wrapWithSetup(setup, ws.Path, "/bin/echo", []string{"agent-started"})
		cmd := exec.Command(bin, args...)
		cmd.Dir = ws.Path
		out, runErr := cmd.CombinedOutput()
		if runErr != nil {
			t.Fatalf("wrapper: %v\n%s", runErr, out)
		}
		return string(out)
	}
	if out := run(); !strings.Contains(out, "agent-started") {
		t.Fatalf("agent not exec'd: %q", out)
	}
	run()
	data, _ := os.ReadFile(counter)
	if n := strings.Count(string(data), "run"); n != 1 {
		t.Errorf("setup ran %d times, want once", n)
	}

	// A failing setup must not start the agent, and must retry next time.
	task2 := newTask(t, dir, 2, "Setup fails", nil)
	ws2, _, err := PrepareWorkspace(dir, p, task2)
	if err != nil {
		t.Fatal(err)
	}
	bin, args := wrapWithSetup("exit 3", ws2.Path, "/bin/echo", []string{"agent-started"})
	cmd := exec.Command(bin, args...)
	cmd.Dir = ws2.Path
	out, runErr := cmd.CombinedOutput()
	if runErr == nil || strings.Contains(string(out), "agent-started") {
		t.Errorf("agent started after a failed setup: err=%v out=%q", runErr, out)
	}
}

// --- concurrency -------------------------------------------------------------

// Two sessions finishing together must not interleave their merges in one
// checkout. Run under -race.
func TestConcurrentMergesAreSerialised(t *testing.T) {
	dir, p := newRepo(t, func(p *models.Project) { p.FinishAction = models.FinishMerge })
	const n = 4
	paths := make([]string, n)
	for i := 1; i <= n; i++ {
		task := newTask(t, dir, i, "Parallel "+string(rune('a'+i)), nil)
		ws, _, err := PrepareWorkspace(dir, p, task)
		if err != nil {
			t.Fatal(err)
		}
		commitIn(t, ws.Path, "file"+string(rune('a'+i))+".txt", "x\n")
		markDone(t, dir, task)
		paths[i-1] = ws.Path
	}
	done := make(chan TaskDoneResult, n)
	for i := 1; i <= n; i++ {
		go func(i int) { done <- HandleTaskDone(dir, i, paths[i-1], nil) }(i)
	}
	deadline := time.After(60 * time.Second)
	for i := 0; i < n; i++ {
		select {
		case res := <-done:
			if res.Outcome != TaskDoneOK {
				t.Errorf("merge failed: %s", res.Reason)
			}
		case <-deadline:
			t.Fatal("timed out")
		}
	}
	for i := 1; i <= n; i++ {
		if !exists(filepath.Join(dir, "file"+string(rune('a'+i))+".txt")) {
			t.Errorf("merge %d did not land", i)
		}
	}
	if out := git(t, dir, "status", "--porcelain"); out != "" {
		t.Errorf("checkout left dirty:\n%s", out)
	}
}

// A merge chosen while the user has uncommitted edits in the checkout must
// be refused, not carried out: the merge path ends in `git reset --hard`.
func TestFinishMergeRefusesToClobberUncommittedCheckoutEdits(t *testing.T) {
	dir, _, _, ws := prepared(t, models.FinishAsk, nil)
	rec := &recorder{}
	handleTaskDoneWith(rec.fns(), dir, 1, ws.Path, nil) // → pending

	// The user edits a tracked file in their checkout and leaves it uncommitted.
	readme := filepath.Join(dir, "README.md")
	if err := os.WriteFile(readme, []byte("hello\nmy unsaved thought\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	head := git(t, dir, "rev-parse", "HEAD")

	_, err := finishTaskWith(rec.fns(), dir, 1, models.FinishMerge, nil)
	if err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
		t.Fatalf("err = %v, want a refusal naming the uncommitted changes", err)
	}
	if data, _ := os.ReadFile(readme); string(data) != "hello\nmy unsaved thought\n" {
		t.Fatalf("the user's uncommitted edit was destroyed: %q", data)
	}
	if git(t, dir, "rev-parse", "HEAD") != head {
		t.Errorf("a merge happened despite the refusal")
	}
	got, _ := config.LoadTask(dir, 1)
	if got.FinishState != models.FinishStatePending {
		t.Errorf("finish_state = %q, want pending", got.FinishState)
	}

	// Once the checkout is clean the same action goes through. Untracked
	// files do not block it and are left alone.
	git(t, dir, "commit", "-q", "-am", "my thought")
	if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := finishTaskWith(rec.fns(), dir, 1, models.FinishMerge, nil); err != nil {
		t.Fatalf("merge on a clean checkout: %v", err)
	}
	if !exists(filepath.Join(dir, "login.go")) || !exists(filepath.Join(dir, "untracked.txt")) {
		t.Errorf("merge did not land, or the untracked file was removed")
	}
}

// An agent that rewrites its task file from scratch drops the daemon's
// bookkeeping. The daemon restores it before finishing, so the work is
// still found on its recorded branch.
func TestRestoreTaskBookkeepingAfterAgentRewritesTaskFile(t *testing.T) {
	dir, p := newRepo(t, func(p *models.Project) { p.FinishAction = models.FinishKeepBranch })
	task := newTask(t, dir, 1, "Imported thing", func(tk *models.Task) {
		tk.Finish = models.FinishKeepBranch
		tk.Source = &models.TaskSource{Kind: models.TaskSourceGitHubIssue, Repo: "a/b", Number: 9}
	})
	ws, _, err := PrepareWorkspace(dir, p, task)
	if err != nil {
		t.Fatal(err)
	}
	commitIn(t, ws.Path, "x.txt", "x\n")
	guard, _ := config.LoadTask(dir, 1)

	// The agent "marks the task done" by writing a fresh minimal file.
	minimal := "version: 1\ntask_id: abcd1234\ntask_number: 1\ntitle: Imported thing\nprompt: do the thing\nstatus: done\nsuccess: true\nposition: 0\nagent_sessions: 1\n"
	if err := os.WriteFile(config.TaskFile(dir, 1), []byte(minimal), 0o644); err != nil {
		t.Fatal(err)
	}
	lost, _ := config.LoadTask(dir, 1)
	if lost.Branch != "" || lost.Source != nil {
		t.Fatal("fixture error: the rewrite should have dropped the fields")
	}

	if !RestoreTaskBookkeeping(dir, guard) {
		t.Fatal("nothing restored")
	}
	got, _ := config.LoadTask(dir, 1)
	if got.Branch != ws.Branch || got.WorktreePath != ws.Path || got.Finish != models.FinishKeepBranch ||
		got.Source == nil || got.Source.Number != 9 {
		t.Fatalf("not restored: %+v", got)
	}
	if got.Status != models.TaskStatusDone || got.Success == nil || !*got.Success {
		t.Fatalf("the agent's own result was lost: %+v", got)
	}
	// A second call has nothing to do, and a finish now finds the work.
	if RestoreTaskBookkeeping(dir, guard) {
		t.Errorf("restore is not idempotent")
	}
	res := handleTaskDoneWith((&recorder{}).fns(), dir, 1, ws.Path, nil)
	if res.Outcome != TaskDoneOK || exists(ws.Path) || !branchExists(dir, ws.Branch) {
		t.Errorf("finish after restore went wrong: outcome=%v", res.Outcome)
	}

	// A finish action a person changed during the run is not reverted.
	got, _ = config.LoadTask(dir, 1)
	got.Finish = models.FinishMerge
	_ = config.SaveTask(dir, got)
	RestoreTaskBookkeeping(dir, guard)
	if again, _ := config.LoadTask(dir, 1); again.Finish != models.FinishMerge {
		t.Errorf("a changed finish action was reverted to %q", again.Finish)
	}
	if RestoreTaskBookkeeping(dir, nil) {
		t.Errorf("nil guard restored something")
	}
}

// A pending task whose branch and worktree were deleted outside the finish
// flow (the Worktrees tab) must still be closable: Discard closes it, and
// every other action explains why it cannot run.
func TestFinishTaskWithDeletedWorkspaceCanBeDiscarded(t *testing.T) {
	dir, _, _, ws := prepared(t, models.FinishAsk, nil)
	rec := &recorder{}
	handleTaskDoneWith(rec.fns(), dir, 1, ws.Path, nil) // → pending
	if err := RemoveWorkspace(dir, ws.Branch, ws.Path, BranchDeleteForce); err != nil {
		t.Fatal(err)
	}

	if _, err := finishTaskWith(rec.fns(), dir, 1, models.FinishMerge, nil); err == nil ||
		!strings.Contains(err.Error(), "Discard") {
		t.Errorf("merge on a deleted workspace: err = %v, want a pointer to Discard", err)
	}
	got, err := finishTaskWith(rec.fns(), dir, 1, models.FinishDiscard, nil)
	if err != nil {
		t.Fatalf("discard: %v", err)
	}
	if got.FinishState != models.FinishStateFinished || got.FinishedWith != models.FinishDiscard ||
		got.Status != models.TaskStatusDone {
		t.Errorf("task not closed: %+v", got)
	}
}

func TestSettleRemovedWorkspaceClosesAnUnfinishedSession(t *testing.T) {
	dir, p := newRepo(t, nil)
	task := newTask(t, dir, 1, "Poke at the parser", func(tk *models.Task) { tk.Kind = models.TaskKindSession })
	ws, _, err := PrepareWorkspace(dir, p, task)
	if err != nil {
		t.Fatal(err)
	}
	commitIn(t, ws.Path, "p.txt", "p\n")

	// Only the worktree gone: the branch still holds work, nothing changes.
	if err := RemoveWorkspace(dir, ws.Branch, ws.Path, BranchKeep); err != nil {
		t.Fatal(err)
	}
	SettleRemovedWorkspace(dir, 1)
	if got, _ := config.LoadTask(dir, 1); got.FinishState == models.FinishStateFinished {
		t.Fatalf("closed a task whose branch still exists")
	}

	if err := RemoveWorkspace(dir, ws.Branch, ws.Path, BranchDeleteForce); err != nil {
		t.Fatal(err)
	}
	SettleRemovedWorkspace(dir, 1)
	got, _ := config.LoadTask(dir, 1)
	if got.FinishState != models.FinishStateFinished || got.Status != models.TaskStatusDone {
		t.Errorf("session not closed after its workspace was deleted: %+v", got)
	}
}
