package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/models"
)

// legacyDone is a finished task in a project that sets no workflow option,
// with the merge and the cleanup done for real.
func legacyDone(t *testing.T, change func(*models.Task)) (dir string, ws config.Workspace, fns taskDoneFns) {
	t.Helper()
	dir, p := newRepo(t, nil)
	task := newTask(t, dir, 1, "Add login", nil)
	ws, _, err := PrepareWorkspace(dir, p, task)
	if err != nil {
		t.Fatal(err)
	}
	commitIn(t, ws.Path, "login.go", "package login\n")
	task = markDone(t, dir, task)
	if change != nil {
		change(task)
		if err := config.SaveTask(dir, task); err != nil {
			t.Fatal(err)
		}
	}
	fns = (&recorder{}).fns()
	fns.MergeWorktree, fns.RemoveWorktree = MergeWorktree, RemoveWorktree
	return dir, ws, fns
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMergeKeepsUncommittedEditsInTheCheckout(t *testing.T) {
	dir, ws, fns := legacyDone(t, nil)
	readme := filepath.Join(dir, "README.md")
	write(t, readme, "my unsaved thought\n")

	if res := handleTaskDoneWith(fns, dir, 1, ws.Path, nil); res.Outcome != TaskDoneOK {
		t.Fatalf("merge failed: %s", res.Reason)
	}
	if !exists(filepath.Join(dir, "login.go")) {
		t.Error("the task's work did not land")
	}
	if got := read(t, readme); got != "my unsaved thought\n" {
		t.Errorf("the user's edit is gone: %q", got)
	}
}

func TestMergeThatWouldOverwriteAnEditIsRefused(t *testing.T) {
	dir, ws, fns := legacyDone(t, nil)
	commitIn(t, ws.Path, "README.md", "the agent's version\n")
	readme := filepath.Join(dir, "README.md")
	write(t, readme, "my unsaved thought\n")

	if res := handleTaskDoneWith(fns, dir, 1, ws.Path, nil); res.Outcome != TaskDoneMergeFailed {
		t.Fatalf("outcome = %v, want a failed merge", res.Outcome)
	}
	if got := read(t, readme); got != "my unsaved thought\n" {
		t.Errorf("the user's edit is gone: %q", got)
	}
	if !branchExists(dir, ws.Branch) || !exists(ws.Path) {
		t.Error("the task's work was not kept")
	}
}

func TestMergeLeavesTheUsersOwnMergeAlone(t *testing.T) {
	dir, ws, fns := legacyDone(t, nil)
	git(t, dir, "checkout", "-q", "-b", "mine")
	commitIn(t, dir, "mine.txt", "x\n")
	git(t, dir, "checkout", "-q", "main")
	git(t, dir, "merge", "-q", "--no-ff", "--no-commit", "mine")

	if res := handleTaskDoneWith(fns, dir, 1, ws.Path, nil); res.Outcome != TaskDoneMergeFailed {
		t.Fatalf("outcome = %v, want a failed merge", res.Outcome)
	}
	git(t, dir, "rev-parse", "--verify", "MERGE_HEAD")
	if !exists(filepath.Join(dir, "mine.txt")) {
		t.Error("the user's merge was aborted")
	}
}

func giveUp(reason string) func(*models.Task) {
	return func(t *models.Task) {
		no := false
		t.Success, t.FailureReason = &no, reason
	}
}

func TestFailedTaskIsKeptAndNotMerged(t *testing.T) {
	for _, reason := range []string{"no API key", ""} {
		dir, ws, fns := legacyDone(t, giveUp(reason))
		write(t, filepath.Join(ws.Path, "half.go"), "package half\n") // never committed
		head := git(t, dir, "rev-parse", "HEAD")

		if res := handleTaskDoneWith(fns, dir, 1, ws.Path, nil); !res.ShouldContinueChain() {
			t.Fatalf("the run stops: %+v", res)
		}
		if git(t, dir, "rev-parse", "HEAD") != head {
			t.Error("failed work was merged")
		}
		got, _ := config.LoadTask(dir, 1)
		if got.VerifyState != models.VerifyFailed || got.FinishState != models.FinishStatePending ||
			!strings.HasPrefix(got.FinishError, "the agent reported failure") || got.FailureReason == "" || got.FailureReason == got.FinishError {
			t.Errorf("task = %+v", got)
		}
		if !taskIsParked(dir, 1) || git(t, ws.Path, "status", "--porcelain") != "" {
			t.Error("the work is not parked, or not committed")
		}

		// The user can still take it as it is.
		if _, err := finishTaskWith(fns, dir, 1, models.FinishMerge, nil); err != nil {
			t.Fatal(err)
		}
		if !exists(filepath.Join(dir, "login.go")) || !exists(filepath.Join(dir, "half.go")) {
			t.Error("merging it anyway did not land the work")
		}
	}
}

func TestFailedTaskIsNotPublished(t *testing.T) {
	for _, action := range []string{models.FinishMerge, models.FinishPR, models.FinishPush} {
		dir, _, task, ws := prepared(t, action, nil)
		giveUp("no API key")(task)
		if err := config.SaveTask(dir, task); err != nil {
			t.Fatal(err)
		}
		handleTaskDoneWith((&recorder{}).fns(), dir, 1, ws.Path, nil)
		if got, _ := config.LoadTask(dir, 1); got.FinishState != models.FinishStatePending || !exists(ws.Path) {
			t.Errorf("%s: finish_state = %q", action, got.FinishState)
		}
	}
}

func TestFailedTaskWithoutWorkLeavesNothingBehind(t *testing.T) {
	dir, ws, fns := legacyDone(t, giveUp("impossible"))
	git(t, ws.Path, "reset", "-q", "--hard", "main")
	handleTaskDoneWith(fns, dir, 1, ws.Path, nil)
	if got, _ := config.LoadTask(dir, 1); got.FinishState != "" || exists(ws.Path) || branchExists(dir, ws.Branch) {
		t.Errorf("finish_state = %q, worktree kept = %v", got.FinishState, exists(ws.Path))
	}
}
