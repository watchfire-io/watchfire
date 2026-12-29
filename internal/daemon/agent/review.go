package agent

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/diff"
	"github.com/watchfire-io/watchfire/internal/models"
)

// Review (v12): what the user does with finished work after looking at it.

// MarkReviewed records that the user has (or has not) seen the results of
// the given tasks, and returns them. Unfinished tasks are left alone.
func MarkReviewed(projectPath string, taskNumbers []int, reviewed bool) ([]*models.Task, error) {
	unlock := lockProject(projectPath)
	defer unlock()
	now := time.Now().UTC()
	var out []*models.Task //nolint:prealloc // missing tasks are skipped
	for _, n := range taskNumbers {
		t, err := config.LoadTask(projectPath, n)
		if err != nil {
			return out, err
		}
		if t == nil {
			return out, fmt.Errorf("task not found: %d", n)
		}
		if reviewed && t.Status != models.TaskStatusDone {
			return out, fmt.Errorf("task #%04d is not finished yet", n)
		}
		if reviewed != (t.ReviewedAt != nil) {
			t.ReviewedAt = nil
			if reviewed {
				t.ReviewedAt = &now
			}
			t.UpdatedAt = now
			if err := config.SaveTask(projectPath, t); err != nil {
				return out, err
			}
		}
		out = append(out, t)
	}
	return out, nil
}

// MergeCommit returns the commit that brought the task's work onto the
// checked-out branch, or "" when there is none.
func MergeCommit(projectPath string, t *models.Task) string {
	if t.Status != models.TaskStatusDone || t.FinishState == models.FinishStatePending || t.MergeFailureReason != "" {
		return ""
	}
	return diff.FindMerge(projectPath, config.WorkspaceOf(projectPath, t).Branch, t.CreatedAt)
}

// UndoBlocked says why the task's merge cannot be undone; "" means it can.
func UndoBlocked(projectPath string, t *models.Task, mergeCommit string) string {
	switch {
	case t.UndoneCommit != "":
		return "the merge was already undone"
	case mergeCommit == "":
		return "this work was not merged into the branch that is checked out in the project"
	case gitRun(projectPath, "rev-parse", "--verify", "--quiet", "MERGE_HEAD") == nil,
		gitRun(projectPath, "rev-parse", "--verify", "--quiet", "REVERT_HEAD") == nil,
		gitRun(projectPath, "rev-parse", "--verify", "--quiet", "CHERRY_PICK_HEAD") == nil:
		return "the project checkout has a merge or revert in progress"
	}
	if dirty := trackedChanges(projectPath); dirty != "" {
		return "the project checkout has uncommitted changes — commit or stash them first:\n" + dirty
	}
	ws := config.WorkspaceOf(projectPath, t)
	if config.FileExists(ws.Path) && trackedChanges(ws.Path) != "" {
		return "the task's worktree has uncommitted changes"
	}
	return ""
}

// UndoMerge reverts the merge of the task's work with a new commit; nothing
// is rewritten, so it is safe on a branch that was pushed.
func UndoMerge(projectPath string, taskNumber int) (*models.Task, error) {
	unlock := lockProject(projectPath)
	defer unlock()
	t, err := config.LoadTask(projectPath, taskNumber)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, fmt.Errorf("task not found: %d", taskNumber)
	}
	commit := MergeCommit(projectPath, t)
	if why := UndoBlocked(projectPath, t, commit); why != "" {
		return nil, errors.New(why)
	}
	// The user's commit hooks judge new work; this only takes some away.
	if out, revertErr := gitCombined(projectPath, "-c", "core.hooksPath=/dev/null",
		"revert", "--no-edit", "-m", "1", commit); revertErr != nil {
		conflicts := unmergedFiles(projectPath)
		_ = gitRun(projectPath, "revert", "--abort")
		if len(conflicts) > 0 {
			return nil, fmt.Errorf("later work builds on this one, so it cannot be undone by itself. Conflicting files: %s", strings.Join(conflicts, ", "))
		}
		return nil, fmt.Errorf("git revert failed: %s", out)
	}
	// Git takes a merged branch as already in the history, so work continued
	// on it could never bring the undone changes back. Start afresh instead.
	ws := config.WorkspaceOf(projectPath, t)
	if err := RemoveWorkspace(projectPath, ws.Branch, ws.Path, BranchDeleteSafe); err != nil {
		config.ProjectLogf(projectIDOf(projectPath), "[review] Task #%04d: could not remove the old branch: %v", taskNumber, err)
	}
	now := time.Now().UTC()
	t.UndoneCommit, t.ReviewedAt, t.UpdatedAt = commit, &now, now
	if err := config.SaveTask(projectPath, t); err != nil {
		return nil, err
	}
	config.ProjectLogf(projectIDOf(projectPath), "[review] The merge of task #%04d (%s) was undone", taskNumber, commit)
	return t, nil
}

func projectIDOf(projectPath string) string {
	if p, err := config.LoadProject(projectPath); err == nil && p != nil {
		return p.ProjectID
	}
	return ""
}

// publishedUntracked reports whether the work was pushed and an agent sent
// back to it would overwrite that or land it past its pull request: the local
// branch is gone, or it belongs to an auto-PR, which the task does not record.
func publishedUntracked(projectPath string, t *models.Task) bool {
	branch := config.WorkspaceOf(projectPath, t).Branch
	if gitRun(projectPath, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+branch) != nil {
		return false
	}
	if !branchExists(projectPath, branch) {
		return true
	}
	proj, _ := config.LoadProject(projectPath)
	ic, _ := config.LoadIntegrations()
	return proj != nil && ic != nil && t.PRURL == "" && models.ResolveFinishAction(proj, t) == "" && ic.GitHub.AutoPRApplies(proj.ProjectID)
}

// ReworkTask sends a finished task that has not landed (or was undone) back
// to the queue, on its own branch, with what the user wants changed.
func ReworkTask(projectPath string, taskNumber int, request string) (*models.Task, error) {
	unlock := lockProject(projectPath)
	defer unlock()
	t, err := config.LoadTask(projectPath, taskNumber)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, fmt.Errorf("task not found: %d", taskNumber)
	}
	if t.Status != models.TaskStatusDone {
		return nil, fmt.Errorf("task #%04d is not finished yet", taskNumber)
	}
	undone := t.UndoneCommit != ""
	if !undone && publishedUntracked(projectPath, t) {
		return nil, fmt.Errorf("the work of task #%04d is on GitHub as %s, in a pull request Watchfire does not follow, so an agent cannot continue it here. Create a new task for the changes, or make them in the pull request", taskNumber, config.TaskBranch(projectPath, taskNumber))
	}
	t.Reopen()
	if undone {
		request = t.ChangeRequest + "\n\n" + request
	}
	t.ChangeRequest = request
	t.Status = models.TaskStatusReady
	t.UpdatedAt = time.Now().UTC()
	return t, config.SaveTask(projectPath, t)
}
