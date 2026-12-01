package models

import (
	"fmt"
	"strings"
)

// Finish actions (v11). A finish action is what Watchfire does with a
// session's branch and worktree once the work is done. It resolves like the
// agent does: task override → project setting. When neither is set the
// project is on the v10 "legacy" completion path (auto_merge /
// auto_delete_branch / the global github auto-PR switch) and none of the
// code below is consulted.
const (
	FinishAsk          = "ask"           // Keep everything and wait for a choice
	FinishPR           = "pr"            // Commit, push, open a pull request
	FinishPush         = "push"          // Commit and push the branch, no PR
	FinishMerge        = "merge"         // git merge --no-ff into the checked-out branch
	FinishKeepBranch   = "keep_branch"   // Commit, remove the worktree, keep the branch
	FinishKeepWorktree = "keep_worktree" // Commit, leave branch and worktree in place
	FinishDiscard      = "discard"       // Remove worktree and branch. Only ever chosen explicitly
)

// FinishActions lists the actions that may be configured as a default, in
// the order UIs present them. Discard is deliberately absent.
func FinishActions() []string {
	return []string{FinishAsk, FinishPR, FinishPush, FinishMerge, FinishKeepBranch, FinishKeepWorktree}
}

// ValidateFinishAction checks a configurable finish action. allowEmpty
// accepts "" (meaning "inherit" / "legacy").
func ValidateFinishAction(action string, allowEmpty bool) error {
	if action == "" {
		if allowEmpty {
			return nil
		}
		return fmt.Errorf("finish action is required")
	}
	for _, a := range FinishActions() {
		if a == action {
			return nil
		}
	}
	return fmt.Errorf("invalid finish action %q; valid options: %s", action, strings.Join(FinishActions(), ", "))
}

// ValidateExplicitFinishAction checks an action a person picked for a
// session that is waiting to be finished: any concrete action, including
// discard, but not "ask" (that is the state being left).
func ValidateExplicitFinishAction(action string) error {
	if action == FinishDiscard {
		return nil
	}
	if action == FinishAsk || action == "" {
		return fmt.Errorf("choose a finish action: %s, %s",
			strings.Join(FinishActions()[1:], ", "), FinishDiscard)
	}
	return ValidateFinishAction(action, false)
}

// ResolveFinishAction returns the finish action for a task: the task's own
// override, else the project's setting, else — for a hand-started session —
// "ask". An empty result means the legacy v10 completion path applies.
func ResolveFinishAction(p *Project, t *Task) string {
	if t != nil && t.Finish != "" {
		return t.Finish
	}
	if p != nil && p.FinishAction != "" {
		return p.FinishAction
	}
	if t != nil && t.IsSession() {
		return FinishAsk
	}
	return ""
}

// UsesManagedWorkspace reports whether a task's branch and worktree are
// named and stored by the v11 rules (recorded on the task, never derived
// from the task number again). False means the v10 layout:
// .watchfire/worktrees/<n> on branch watchfire/<n>.
func UsesManagedWorkspace(p *Project, t *Task) bool {
	if t != nil && (t.Branch != "" || t.WorktreePath != "" || t.IsSession() || t.Finish != "") {
		return true
	}
	if p == nil {
		return false
	}
	return p.FinishAction != "" || p.BranchTemplate != "" || p.WorktreeRoot != "" || p.BaseRef != ""
}
