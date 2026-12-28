package agent

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	gitpkg "github.com/watchfire-io/watchfire/internal/daemon/git"
	"github.com/watchfire-io/watchfire/internal/daemon/metrics"
	"github.com/watchfire-io/watchfire/internal/daemon/notify"
	"github.com/watchfire-io/watchfire/internal/models"
)

// projectLocks serializes completion work (merge, push, PR, worktree
// removal) per project. v10 never needed it — one agent per project meant
// one completion at a time. With several sessions per project two can
// finish together, and two concurrent `git merge` runs in one checkout
// corrupt each other.
var projectLocks sync.Map

func lockProject(projectPath string) func() {
	v, _ := projectLocks.LoadOrStore(projectPath, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// pushBranchFn is swapped by tests so the "push" finish action can run
// without a remote.
var pushBranchFn = gitpkg.PushBranch

// runFinishAction carries out a configured (v11) finish action for a task
// whose agent has finished. It never falls back to a local merge: when a
// PR or push cannot be completed the work is kept exactly as it is, the
// task is left "pending" with the reason recorded, and a notification is
// raised — the safe outcome on a repository the user does not own.
//
// The returned error is non-nil only when the action could not be carried
// out; callers that act for a person (FinishTask) surface it, the
// automatic path only records it.
func runFinishAction(fns taskDoneFns, proj *models.Project, t *models.Task, projectPath, action string, bus *notify.Bus) (TaskDoneResult, error) {
	ws := config.WorkspaceOf(projectPath, t)
	n := t.TaskNumber
	config.ProjectLogf(proj.ProjectID, "[finish] Task #%04d: action=%s branch=%s", n, action, ws.Branch)

	// Never lose uncommitted edits, whatever happens next.
	autoCommitUncommittedChanges(ws.Path, ws.Branch)

	var codeStats metrics.CodeStats
	if fns.ComputeCodeStats != nil {
		codeStats = fns.ComputeCodeStats(projectPath, proj.ProjectID, n)
	}

	save := func() {
		t.UpdatedAt = time.Now().UTC()
		if fns.SaveTask != nil {
			if err := fns.SaveTask(projectPath, t); err != nil {
				config.ProjectLogf(proj.ProjectID, "[finish] Failed to save task #%04d: %v", n, err)
			}
		}
	}
	finished := func() {
		t.FinishState = models.FinishStateFinished
		t.FinishedWith = action
		t.FinishError = ""
		t.MergeFailureReason = ""
		if t.VerifyState == models.VerifyFailed && action != models.FinishDiscard {
			// Parked by verification and taken as it is: that is the user
			// accepting the work.
			accepted := true
			t.VerifyState, t.Success, t.FailureReason = models.VerifyOverridden, &accepted, ""
		}
		save()
	}
	keepPending := func(reason string) (TaskDoneResult, error) {
		t.FinishState = models.FinishStatePending
		t.FinishError = reason
		save()
		config.ProjectLogf(proj.ProjectID, "[finish] Task #%04d: %s failed (%s) — work kept on %s", n, action, reason, ws.Branch)
		emitFinishFailed(fns, bus, proj, n, action, reason)
		// The work is safe and nothing on the default branch changed, so a
		// run-all chain may carry on with the next task.
		return TaskDoneResult{Outcome: TaskDoneOK}, fmt.Errorf("%s", reason)
	}
	remove := func(mode BranchDeleteMode) {
		if err := RemoveWorkspace(projectPath, ws.Branch, ws.Path, mode); err != nil {
			config.ProjectLogf(proj.ProjectID, "[finish] Failed to remove worktree for task #%04d: %v", n, err)
		}
	}

	switch action {
	case models.FinishAsk:
		t.FinishState = models.FinishStatePending
		t.FinishError = ""
		save()
		recordCodeStats(fns, proj, t, projectPath, false, "", codeStats)
		return TaskDoneResult{Outcome: TaskDoneOK}, nil

	case models.FinishPR, models.FinishPush:
		if !branchHasWork(projectPath, taskBaseRef(proj, t), ws.Branch) {
			// Nothing was committed: there is no PR to open and no reason
			// to publish an empty branch.
			remove(BranchDeleteSafe)
			finished()
			t.FinishError = "no changes to publish"
			save()
			return TaskDoneResult{Outcome: TaskDoneOK}, nil
		}
		integrations, _ := fns.LoadIntegrations()
		if action == models.FinishPush {
			if err := pushBranchFn(context.Background(), projectPath, proj.PushRemote, ws.Branch); err != nil {
				return keepPending(fmt.Sprintf("git push failed: %v", err))
			}
			recordCodeStats(fns, proj, t, projectPath, false, "", codeStats)
			remove(BranchKeep)
			finished()
			return TaskDoneResult{Outcome: TaskDoneOK}, nil
		}
		res, err := fns.OpenPR(context.Background(), managedPROptions(proj, t, projectPath, ws, integrations))
		if err != nil {
			return keepPending(fmt.Sprintf("could not open PR: %v", err))
		}
		t.PRURL = res.URL
		// Tracking starts from what was just created; the daemon's PR
		// tracker fills in checks and reviews from here on.
		t.PRState = "open"
		if proj.PRDraft {
			t.PRState = "draft"
		}
		t.PRChecks, t.PRReview = "", ""
		config.ProjectLogf(proj.ProjectID, "[finish] Task #%04d PR opened: %s", n, res.URL)
		emitPROpenedNotification(fns, bus, proj, n, res.URL)
		recordCodeStats(fns, proj, t, projectPath, false, models.MergeKindAutoPR, codeStats)
		// The branch stays so review feedback can be addressed in a follow-up
		// session; only the (potentially large) checkout goes.
		remove(BranchKeep)
		finished()
		return TaskDoneResult{Outcome: TaskDoneOK}, nil

	case models.FinishMerge:
		// MergeBranch ends with `git reset --hard`, which would silently
		// destroy uncommitted edits to tracked files in the user's
		// checkout. The legacy path commits a dirty checkout before the
		// run starts; a merge chosen later (or after the user kept working
		// during the run) has no such guarantee, so refuse instead.
		if dirty := trackedChanges(projectPath); dirty != "" {
			return keepPending("the project checkout has uncommitted changes — commit or stash them, then finish again:\n" + dirty)
		}
		merged, err := MergeBranch(projectPath, ws.Branch, ws.Path)
		if err != nil {
			t.MergeFailureReason = err.Error()
			t.FinishState = models.FinishStatePending
			t.FinishError = err.Error()
			save()
			config.ProjectLogf(proj.ProjectID, "[finish] Merge failed for task #%04d: %v", n, err)
			return TaskDoneResult{Outcome: TaskDoneMergeFailed, Reason: err.Error()}, err
		}
		recordCodeStats(fns, proj, t, projectPath, merged, models.MergeKindSilent, codeStats)
		if merged {
			remove(BranchDeleteForce)
		} else {
			remove(BranchDeleteSafe)
		}
		finished()
		return TaskDoneResult{Outcome: TaskDoneOK}, nil

	case models.FinishKeepBranch:
		recordCodeStats(fns, proj, t, projectPath, false, "", codeStats)
		remove(BranchKeep)
		finished()
		return TaskDoneResult{Outcome: TaskDoneOK}, nil

	case models.FinishKeepWorktree:
		recordCodeStats(fns, proj, t, projectPath, false, "", codeStats)
		finished()
		return TaskDoneResult{Outcome: TaskDoneOK}, nil

	case models.FinishDiscard:
		remove(BranchDeleteForce)
		finished()
		return TaskDoneResult{Outcome: TaskDoneOK}, nil
	}

	return keepPending(fmt.Sprintf("unknown finish action %q", action))
}

// trackedChanges returns `git status --porcelain` for tracked files in the
// project checkout ("" when clean or when git cannot tell). Untracked files
// are ignored: a merge never touches them.
func trackedChanges(projectPath string) string {
	out, err := gitOutputErr(projectPath, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return ""
	}
	return out
}

// branchHasWork reports whether branch has commits its base does not.
// Unknown (git error) counts as "has work" so nothing is ever dropped on a
// guess.
func branchHasWork(projectPath, base, branch string) bool {
	if base == "" {
		base = "HEAD"
	}
	out, err := gitOutputErr(projectPath, "rev-list", "--count", base+".."+branch)
	if err != nil {
		return true
	}
	return out != "0"
}

// managedPROptions builds the PR request for a managed workspace: the
// recorded branch, the project's push remote and PR target, a plain title,
// and a closing reference when the task came from a GitHub issue.
func managedPROptions(proj *models.Project, t *models.Task, projectPath string, ws config.Workspace, integrations *models.IntegrationsConfig) gitpkg.OpenPROptions {
	opts := gitpkg.OpenPROptions{
		ProjectPath:        projectPath,
		ProjectID:          proj.ProjectID,
		TaskNumber:         t.TaskNumber,
		TaskTitle:          t.Title,
		TaskPrompt:         t.Prompt,
		AcceptanceCriteria: t.AcceptanceCriteria,
		Agent:              resolveAgentNameForPR(proj, t),
		DraftDefault:       proj.PRDraft,
		CompletedAt:        completedAtOrNow(t),
		GitHubHostname:     enterpriseHostnameFor(integrations),
		Branch:             ws.Branch,
		PushRemote:         proj.PushRemote,
		BaseRepo:           proj.PRBaseRepo,
		BaseBranch:         taskPRBaseBranch(projectPath, proj, t),
		Title:              t.Title,
	}
	if t.Source != nil && t.Source.Kind == models.TaskSourceGitHubIssue && t.Source.Number > 0 {
		if t.Source.Repo != "" {
			opts.ClosesIssue = fmt.Sprintf("%s#%d", t.Source.Repo, t.Source.Number)
		} else {
			opts.ClosesIssue = fmt.Sprintf("#%d", t.Source.Number)
		}
	}
	return opts
}

// PRBaseBranch returns the branch PRs target: the explicit pr_base_branch,
// else the branch part of a "remote/branch" base_ref, else "" (the remote's
// default branch).
func PRBaseBranch(projectPath string, proj *models.Project) string {
	if proj == nil {
		return ""
	}
	if b := strings.TrimSpace(proj.PRBaseBranch); b != "" {
		return b
	}
	if _, branch, ok := splitRemoteRef(projectPath, strings.TrimSpace(proj.BaseRef)); ok {
		return branch
	}
	return ""
}

// taskPRBaseBranch is PRBaseBranch for one task. A task started from a
// branch of its own choosing opens its PR against that branch — the remote
// branch for "origin/develop", the same-named branch for a local "develop" —
// unless the project pins pr_base_branch. A base that is not a branch (a
// tag, a commit) falls back to the project rule.
func taskPRBaseBranch(projectPath string, proj *models.Project, t *models.Task) string {
	if proj != nil && strings.TrimSpace(proj.PRBaseBranch) != "" {
		return strings.TrimSpace(proj.PRBaseBranch)
	}
	// With a separate PR base repository (a fork workflow) the task's branch
	// names something in the fork, not in the repository the PR targets.
	if t != nil && (proj == nil || strings.TrimSpace(proj.PRBaseRepo) == "") {
		if base := strings.TrimSpace(t.BaseRef); base != "" {
			if _, branch, ok := splitRemoteRef(projectPath, base); ok {
				return branch
			}
			if branchExists(projectPath, base) {
				return base
			}
		}
	}
	return PRBaseBranch(projectPath, proj)
}

// emitFinishFailed raises a TASK_FAILED-shaped notification when a finish
// action could not be carried out, so a kept branch is never a silent
// outcome. Gated on the same preferences as other task failures.
func emitFinishFailed(fns taskDoneFns, bus *notify.Bus, proj *models.Project, taskNumber int, action, reason string) {
	if fns.EmitNotification == nil {
		return
	}
	settings, _ := config.LoadSettings()
	cfg := models.DefaultNotifications()
	if settings != nil {
		cfg = settings.Defaults.Notifications
	}
	if !models.ShouldNotify(models.NotificationTaskFailed, cfg, proj.Notifications, time.Now().Local()) {
		return
	}
	emittedAt := time.Now().UTC()
	title := fmt.Sprintf("%s — could not finish task #%04d (%s)", proj.Name, taskNumber, action)
	if proj.Name == "" {
		title = fmt.Sprintf("Could not finish task #%04d (%s)", taskNumber, action)
	}
	n := notify.Notification{
		ID:         notify.MakeID(notify.KindTaskFailed, proj.ProjectID, int32(taskNumber), emittedAt),
		Kind:       notify.KindTaskFailed,
		ProjectID:  proj.ProjectID,
		TaskNumber: int32(taskNumber),
		Title:      title,
		Body:       reason + " — the branch was kept; choose another finish action.",
		EmittedAt:  emittedAt,
	}
	if err := fns.EmitNotification(bus, n); err != nil {
		config.ProjectLogf(proj.ProjectID, "[finish] failed to record notification for task #%04d: %v", taskNumber, err)
	}
}

// closeWorkspaceGone marks a task whose branch and worktree no longer
// exist as done and finished with "discard" — what happened to its work.
func closeWorkspaceGone(fns taskDoneFns, projectPath string, t *models.Task) {
	if t.Status != models.TaskStatusDone {
		t.MarkDone(true, "")
	}
	t.FinishState = models.FinishStateFinished
	t.FinishedWith = models.FinishDiscard
	t.FinishError = ""
	t.MergeFailureReason = ""
	t.UpdatedAt = time.Now().UTC()
	if fns.SaveTask != nil {
		if err := fns.SaveTask(projectPath, t); err != nil {
			log.Printf("[finish] Failed to save task #%04d: %v", t.TaskNumber, err)
		}
	}
}

// SettleRemovedWorkspace closes a task that was waiting for a finish
// choice once its branch and worktree have both been removed outside the
// finish flow (the Worktrees tab). Without it the session would sit in
// "waiting for your finish choice" with nothing left to finish. A task
// that still has either is left alone.
func SettleRemovedWorkspace(projectPath string, taskNumber int) {
	if taskNumber <= 0 {
		return
	}
	fns := defaultTaskDoneFns
	unlock := lockProject(projectPath)
	defer unlock()
	t, err := fns.LoadTask(projectPath, taskNumber)
	if err != nil || t == nil || t.FinishState == models.FinishStateFinished {
		return
	}
	if t.FinishState != models.FinishStatePending && !(t.IsSession() && t.Status != models.TaskStatusDone) {
		return
	}
	ws := config.WorkspaceOf(projectPath, t)
	if _, statErr := os.Stat(ws.Path); statErr == nil || branchExists(projectPath, ws.Branch) {
		return
	}
	closeWorkspaceGone(fns, projectPath, t)
}

// FinishTask applies a finish action a person chose for a task whose work
// is waiting (finish action "ask", a hand-started session, or an earlier
// finish that fell back). It marks an unfinished session done first.
// The caller must make sure no agent is still running on the task.
func FinishTask(projectPath string, taskNumber int, action string, bus *notify.Bus) (*models.Task, error) {
	return finishTaskWith(defaultTaskDoneFns, projectPath, taskNumber, action, bus)
}

func finishTaskWith(fns taskDoneFns, projectPath string, taskNumber int, action string, bus *notify.Bus) (*models.Task, error) {
	if err := models.ValidateExplicitFinishAction(action); err != nil {
		return nil, err
	}
	unlock := lockProject(projectPath)
	defer unlock()

	proj, err := fns.LoadProject(projectPath)
	if err != nil || proj == nil {
		return nil, fmt.Errorf("load project: %v", err)
	}
	t, err := fns.LoadTask(projectPath, taskNumber)
	if err != nil {
		return nil, fmt.Errorf("load task: %w", err)
	}
	if t == nil {
		return nil, fmt.Errorf("task #%04d not found", taskNumber)
	}
	if t.FinishState == models.FinishStateFinished {
		return nil, fmt.Errorf("task #%04d was already finished (%s)", taskNumber, t.FinishedWith)
	}
	ws := config.WorkspaceOf(projectPath, t)
	if _, statErr := os.Stat(ws.Path); statErr != nil && !branchExists(projectPath, ws.Branch) {
		// The work was removed outside the finish flow (the Worktrees tab,
		// `git branch -D`, …). Nothing is left to publish or merge, but the
		// task must still be closable: Discard is always a way out.
		if action != models.FinishDiscard {
			return nil, fmt.Errorf("task #%04d has no branch or worktree left (it was deleted) — choose Discard to close it", taskNumber)
		}
		closeWorkspaceGone(fns, projectPath, t)
		return t, nil
	}

	if t.Status != models.TaskStatusDone {
		t.MarkDone(true, "")
		if fns.SaveTask != nil {
			if err := fns.SaveTask(projectPath, t); err != nil {
				return nil, fmt.Errorf("mark task done: %w", err)
			}
		}
	}

	_, finishErr := runFinishAction(fns, proj, t, projectPath, action, bus)
	return t, finishErr
}
