package agent

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent/prompts"
	"github.com/watchfire-io/watchfire/internal/models"
)

// PlanWorkspace returns the branch and worktree a task will use, assigning
// and persisting them first when the task is on the managed (v11) rules and
// has none yet. Legacy tasks get the v10 names and nothing is written.
//
// It is safe to call before the worktree exists — the task prompt is
// composed from its result — and idempotent afterwards.
func PlanWorkspace(projectPath string, proj *models.Project, t *models.Task) (config.Workspace, error) {
	if t == nil {
		return config.Workspace{}, fmt.Errorf("plan workspace: nil task")
	}
	if !models.UsesManagedWorkspace(proj, t) {
		return config.Workspace{
			Branch: config.LegacyBranch(t.TaskNumber),
			Path:   config.LegacyWorktreePath(projectPath, t.TaskNumber),
		}, nil
	}
	if t.Branch != "" && t.WorktreePath != "" {
		return config.Workspace{Branch: t.Branch, Path: t.WorktreePath, Managed: true}, nil
	}

	template := ""
	if proj != nil {
		template = proj.BranchTemplate
	}
	if t.Branch == "" {
		t.Branch = uniqueBranch(projectPath, config.RenderBranchName(template, t))
	}
	if t.WorktreePath == "" {
		base := config.WorktreeBaseDir(projectPath, proj)
		t.WorktreePath = uniqueDir(filepath.Join(base, config.WorktreeDirName(t)))
	}
	t.UpdatedAt = time.Now().UTC()
	if err := config.SaveTask(projectPath, t); err != nil {
		return config.Workspace{}, fmt.Errorf("record workspace on task #%04d: %w", t.TaskNumber, err)
	}
	return config.Workspace{Branch: t.Branch, Path: t.WorktreePath, Managed: true}, nil
}

// PrepareWorkspace makes sure the task's worktree exists and reports whether
// this call created it (callers run the project's setup command only then).
func PrepareWorkspace(projectPath string, proj *models.Project, t *models.Task) (ws config.Workspace, created bool, err error) {
	ws, err = PlanWorkspace(projectPath, proj, t)
	if err != nil {
		return ws, false, err
	}
	if info, statErr := os.Stat(ws.Path); statErr == nil && info.IsDir() {
		return ws, false, nil
	}
	repair := t.VerifyState == models.VerifyFixing || t.VerifyState == models.VerifyFailed || t.ChangeRequest != ""
	if !ws.Managed && repair && branchExists(projectPath, ws.Branch) {
		// v12: the branch holds work that is to be repaired or changed, not a
		// leftover.
		if stepErr := ensureCheckout(projectPath, ws); stepErr != nil {
			return ws, false, stepErr
		}
		return ws, true, nil
	}
	if !ws.Managed {
		// v10 path, untouched: stale watchfire/<n> branch is deleted and
		// recreated from HEAD.
		if _, stepErr := EnsureWorktree(projectPath, t.TaskNumber); stepErr != nil {
			return ws, false, stepErr
		}
		return ws, true, nil
	}

	if stepErr := os.MkdirAll(filepath.Dir(ws.Path), 0o755); stepErr != nil {
		return ws, false, fmt.Errorf("failed to create worktrees directory: %w", stepErr)
	}
	_ = gitRun(projectPath, "worktree", "prune")

	// The branch is ours (its name is recorded on the task). If it already
	// exists — a retry after the worktree was removed — check it out again
	// rather than recreating it, so no committed work is lost.
	if branchExists(projectPath, ws.Branch) {
		if out, addErr := gitCombined(projectPath, "worktree", "add", ws.Path, ws.Branch); addErr != nil {
			return ws, false, fmt.Errorf("failed to re-attach worktree for %s: %s: %w", ws.Branch, out, addErr)
		}
		return ws, true, nil
	}

	base, err := resolveBaseRef(projectPath, taskBaseRef(proj, t))
	if err != nil {
		return ws, false, err
	}
	args := []string{"worktree", "add", "--no-track", "-b", ws.Branch, ws.Path}
	if base != "" {
		args = append(args, base)
	}
	if out, addErr := gitCombined(projectPath, args...); addErr != nil {
		return ws, false, fmt.Errorf("failed to create worktree: %s: %w", out, addErr)
	}
	return ws, true, nil
}

// CheckBaseRef reports whether ref can be the start of a new branch, with
// an error a person can act on when it cannot.
func CheckBaseRef(projectPath, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	if strings.HasPrefix(ref, "-") {
		return fmt.Errorf("invalid base ref %q", ref)
	}
	if err := gitRun(projectPath, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err != nil {
		return fmt.Errorf("base ref %q does not exist in this repository", ref)
	}
	return nil
}

// taskBaseRef is the ref a task's branch starts from: the task's own choice
// (a session started "from" a branch), else the project's base_ref, else ""
// (whatever is checked out).
func taskBaseRef(proj *models.Project, t *models.Task) string {
	if t != nil && strings.TrimSpace(t.BaseRef) != "" {
		return strings.TrimSpace(t.BaseRef)
	}
	if proj != nil {
		return strings.TrimSpace(proj.BaseRef)
	}
	return ""
}

// resolveBaseRef returns the ref new branches start from, fetching it first
// when it names a remote branch ("upstream/main"). An empty result means
// "whatever is checked out", the v10 behavior.
func resolveBaseRef(projectPath, base string) (string, error) {
	if base == "" {
		return "", nil
	}
	if remote, branch, ok := splitRemoteRef(projectPath, base); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "git", "fetch", "--no-tags", remote, branch)
		cmd.Dir = projectPath
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			// Offline or auth trouble: fall back to the last fetched copy.
			log.Printf("[worktree] fetch %s %s failed (using local copy): %s", remote, branch, strings.TrimSpace(string(out)))
		}
	}
	if err := gitRun(projectPath, "rev-parse", "--verify", "--quiet", base+"^{commit}"); err != nil {
		return "", fmt.Errorf("base ref %q does not exist in this repository", base)
	}
	return base, nil
}

// splitRemoteRef splits "remote/branch" when the first segment is one of
// the repository's remotes.
func splitRemoteRef(projectPath, ref string) (remote, branch string, ok bool) {
	i := strings.IndexByte(ref, '/')
	if i <= 0 || i == len(ref)-1 {
		return "", "", false
	}
	out, err := gitOutputErr(projectPath, "remote")
	if err != nil {
		return "", "", false
	}
	for _, r := range strings.Fields(out) {
		if r == ref[:i] {
			return ref[:i], ref[i+1:], true
		}
	}
	return "", "", false
}

func branchExists(projectPath, branch string) bool {
	return gitRun(projectPath, "show-ref", "--verify", "--quiet", "refs/heads/"+branch) == nil
}

// uniqueBranch returns name, or name-2, name-3, … — the first that is not
// an existing local branch. Managed workspaces never take over a branch
// they did not create.
func uniqueBranch(projectPath, name string) string {
	candidate := name
	for i := 2; branchExists(projectPath, candidate) && i < 1000; i++ {
		candidate = fmt.Sprintf("%s-%d", name, i)
	}
	return candidate
}

func uniqueDir(path string) string {
	candidate := path
	for i := 2; i < 1000; i++ {
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", path, i)
	}
	return candidate
}

func gitRun(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	return cmd.Run()
}

func gitCombined(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func gitOutputErr(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// setupMarkerName is the file, inside the worktree's private git directory,
// that records a successful run of the project's setup command.
const setupMarkerName = "watchfire-setup-done"

// wrapWithSetup returns a shell invocation that runs the project's setup
// command once per worktree and then execs the agent. It runs inside the
// PTY (and the sandbox), so a slow bootstrap is visible in the session's
// terminal and never holds a daemon lock. A failing setup exits non-zero
// before the agent starts; the worktree is kept so the next start retries.
func wrapWithSetup(setupCommand, worktreePath, agentPath string, agentArgs []string) (shell string, shellArgs []string) {
	gitDir, err := gitOutputErr(worktreePath, "rev-parse", "--absolute-git-dir")
	if err != nil || gitDir == "" {
		gitDir = worktreePath
	}
	marker := filepath.Join(gitDir, setupMarkerName)
	script := `marker="$1"; setup="$2"; shift 2
if [ ! -f "$marker" ]; then
  printf '\033[2m[watchfire] running setup: %s\033[0m\n' "$setup"
  if sh -c "$setup"; then
    : > "$marker"
  else
    code=$?
    printf '\033[31m[watchfire] setup command failed (exit %s) — agent not started\033[0m\n' "$code"
    exit "$code"
  fi
fi
exec "$@"`
	args := append([]string{"-c", script, "watchfire-setup", marker, setupCommand, agentPath}, agentArgs...)
	return "/bin/sh", args
}

// finishNoteFor is the rule the task prompt carries about publishing, for
// finish actions where Watchfire — not the agent — pushes or opens the PR.
func finishNoteFor(action string) string {
	switch action {
	case models.FinishPR:
		return "Commit your work on this branch but do NOT push or open a pull request — Watchfire pushes the branch and opens the PR when the task is done."
	case models.FinishPush:
		return "Commit your work on this branch but do NOT push — Watchfire pushes the branch when the task is done."
	case models.FinishAsk, models.FinishKeepBranch, models.FinishKeepWorktree:
		return "Commit your work on this branch. Do NOT push, merge, or open a pull request — the user decides what happens to the branch."
	}
	return ""
}

// PromptWorkspace converts a task's workspace into what the prompt
// templates need. Legacy workspaces return the zero value so the v10
// wording is rendered unchanged.
func PromptWorkspace(projectPath string, proj *models.Project, t *models.Task, ws config.Workspace) prompts.Workspace {
	if !ws.Managed {
		return prompts.Workspace{}
	}
	return prompts.Workspace{
		WorktreeDir: ws.Path,
		Branch:      ws.Branch,
		TaskFile:    config.TaskFile(projectPath, t.TaskNumber),
		FinishNote:  finishNoteFor(models.ResolveFinishAction(proj, t)),
	}
}

// ComposeTaskPrompts returns the positional and system prompts for running
// a queue task, assigning the task's branch and worktree first when the
// project uses managed workspaces. A planning failure falls back to the
// v10 wording; StartAgent then reports the underlying error when it tries
// to create the worktree.
func ComposeTaskPrompts(projectPath string, proj *models.Project, t *models.Task) (userPrompt, systemPrompt string) {
	userPrompt = prompts.ComposeTaskUserPrompt(t.TaskNumber, t.Title)
	notes := checksNote(proj)
	if t.ChangeRequest != "" {
		notes += changeNote(t)
		userPrompt = fmt.Sprintf("Rework Task #%04d: %s — the user looked at the result and asked for changes; your instructions list them", t.TaskNumber, t.Title)
	}
	if fix := fixNote(projectPath, t); fix != "" {
		notes += fix
		userPrompt = fmt.Sprintf("Repair Task #%04d: %s — it did not pass verification; your instructions say why", t.TaskNumber, t.Title)
	}
	ws, err := PlanWorkspace(projectPath, proj, t)
	if err != nil {
		return userPrompt, prompts.ComposeTaskSystemPrompt(proj, t.TaskNumber, t.Title, t.Prompt, t.AcceptanceCriteria) + notes
	}
	return userPrompt, prompts.ComposeTaskSystemPromptIn(proj, t.TaskNumber, t.Title, t.Prompt, t.AcceptanceCriteria,
		PromptWorkspace(projectPath, proj, t, ws)) + notes
}

// RestoreTaskBookkeeping puts back the daemon-owned fields of a task file
// when the agent's edit lost them, and reports whether it changed anything.
//
// Agents mark a task done by editing its YAML. They are told to change only
// the status lines, but an agent that rewrites the file from the schema it
// was shown drops everything else — including the branch and worktree the
// work lives in, without which the finish action would look for the v10
// default names and find nothing. guard is the task as it stood when the
// agent started; fields nobody but the daemon sets are restored from it
// unconditionally, and the per-task finish action only when it went empty
// (a person may legitimately change it while the agent runs).
func RestoreTaskBookkeeping(projectPath string, guard *models.Task) bool {
	if guard == nil {
		return false
	}
	t, err := config.LoadTask(projectPath, guard.TaskNumber)
	if err != nil || t == nil {
		return false
	}
	changed := false
	restore := func(cur *string, want string) {
		if *cur != want {
			*cur = want
			changed = true
		}
	}
	restore(&t.Kind, guard.Kind)
	restore(&t.Branch, guard.Branch)
	restore(&t.WorktreePath, guard.WorktreePath)
	restore(&t.VerifyState, guard.VerifyState)
	restore(&t.UndoneCommit, guard.UndoneCommit)
	restore(&t.ChangeRequest, guard.ChangeRequest)
	if (t.ReviewedAt == nil) != (guard.ReviewedAt == nil) {
		t.ReviewedAt = guard.ReviewedAt // only the user marks work reviewed
		changed = true
	}
	if t.VerifyAttempts != guard.VerifyAttempts {
		t.VerifyAttempts = guard.VerifyAttempts
		changed = true
	}
	if len(t.DependsOn) == 0 && len(guard.DependsOn) > 0 {
		t.DependsOn = guard.DependsOn
		changed = true
	}
	if t.FollowUpOf != guard.FollowUpOf {
		t.FollowUpOf = guard.FollowUpOf
		changed = true
	}
	if t.Source == nil && guard.Source != nil {
		src := *guard.Source
		t.Source = &src
		changed = true
	}
	if t.Finish == "" && guard.Finish != "" {
		t.Finish = guard.Finish
		changed = true
	}
	if t.TaskID == "" && guard.TaskID != "" {
		t.TaskID = guard.TaskID
		changed = true
	}
	if !changed {
		return false
	}
	if err := config.SaveTask(projectPath, t); err != nil {
		log.Printf("[agent] could not restore bookkeeping on task #%04d: %v", guard.TaskNumber, err)
		return false
	}
	return true
}
