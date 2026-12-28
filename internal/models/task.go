package models

import (
	"fmt"
	"time"

	"gopkg.in/yaml.v3"
)

// TaskStatus represents the status of a task.
type TaskStatus string

// Task statuses.
const (
	TaskStatusDraft TaskStatus = "draft"
	TaskStatusReady TaskStatus = "ready"
	TaskStatusDone  TaskStatus = "done"
)

// Task represents a task definition.
// This corresponds to task YAML files in .watchfire/tasks/ directory.
type Task struct {
	Version            int        `yaml:"version"`
	TaskID             string     `yaml:"task_id"`     // 8-char alphanumeric, internal only
	TaskNumber         int        `yaml:"task_number"` // Sequential within project, user-facing
	Title              string     `yaml:"title"`
	Prompt             string     `yaml:"prompt"`
	AcceptanceCriteria string     `yaml:"acceptance_criteria,omitempty"`
	Agent              string     `yaml:"agent,omitempty"`                // Backend name override; empty = use project default
	Status             TaskStatus `yaml:"status"`                         // draft | ready | done
	Success            *bool      `yaml:"success,omitempty"`              // Only when status=done
	FailureReason      string     `yaml:"failure_reason,omitempty"`       // Only when success=false (agent reported)
	MergeFailureReason string     `yaml:"merge_failure_reason,omitempty"` // v5.0 — populated when the post-task auto-merge fails (success can stay true; the agent's work is fine but main is dirty / conflicted)
	Position           int        `yaml:"position"`                       // Display/work ordering
	AgentSessions      int        `yaml:"agent_sessions"`
	CreatedAt          time.Time  `yaml:"created_at"`
	StartedAt          *time.Time `yaml:"started_at,omitempty"`   // When agent first started
	CompletedAt        *time.Time `yaml:"completed_at,omitempty"` // When status changed to done
	UpdatedAt          time.Time  `yaml:"updated_at"`
	DeletedAt          *time.Time `yaml:"deleted_at,omitempty"`        // Soft delete timestamp
	RetrofitArchived   bool       `yaml:"retrofit_archived,omitempty"` // v10 Torch — soft-deleted by the definition-retrofit archive (still counted in insights)

	// v11 — sessions, finish actions and issue import. Every field below is
	// optional and omitted when empty, so a v10 task file round-trips
	// byte-for-byte and a v10 daemon reading a v11 file ignores them.
	Kind         string      `yaml:"kind,omitempty"`          // "" (queue task) | "session" (started by hand, lives outside the queue)
	Finish       string      `yaml:"finish,omitempty"`        // Per-task finish-action override; empty = project default
	Source       *TaskSource `yaml:"source,omitempty"`        // Where the task was imported from (GitHub issue)
	Branch       string      `yaml:"branch,omitempty"`        // Branch created for this task. Set once, never recomputed
	WorktreePath string      `yaml:"worktree_path,omitempty"` // Absolute worktree path. Set once with Branch
	BaseRef      string      `yaml:"base_ref,omitempty"`      // Ref this task's branch starts from; empty = the project's base_ref, else the current HEAD
	FinishState  string      `yaml:"finish_state,omitempty"`  // "" | "pending" (work kept, waiting for a finish choice) | "finished"
	FinishedWith string      `yaml:"finished_with,omitempty"` // Finish action that actually ran
	PRURL        string      `yaml:"pr_url,omitempty"`        // PR opened by the finish action, if any
	FinishError  string      `yaml:"finish_error,omitempty"`  // Why the last finish attempt fell back or failed

	// v11 — pull request tracking. Refreshed by the daemon through the gh
	// CLI while the PR is open; read-only towards GitHub.
	PRState     string     `yaml:"pr_state,omitempty"`      // open | draft | merged | closed
	PRChecks    string     `yaml:"pr_checks,omitempty"`     // "" | pending | passing | failing
	PRReview    string     `yaml:"pr_review,omitempty"`     // "" | approved | changes_requested
	PRCheckedAt *time.Time `yaml:"pr_checked_at,omitempty"` // Last successful refresh
	FollowUpOf  int        `yaml:"follow_up_of,omitempty"`  // Task whose PR this session follows up on

	// v12 — dependencies and verification (see models/checks.go). The verify
	// fields belong to the daemon.
	DependsOn      []int  `yaml:"depends_on,omitempty"`      // Tasks whose work must land before this one starts
	VerifyState    string `yaml:"verify_state,omitempty"`    // "" | checking | fixing | passed | failed | overridden
	VerifyAttempts int    `yaml:"verify_attempts,omitempty"` // Fix attempts used

	// v12 — review (see daemon/agent/review.go).
	ReviewedAt    *time.Time `yaml:"reviewed_at,omitempty"`    // When the user marked the result reviewed
	UndoneCommit  string     `yaml:"undone_commit,omitempty"`  // Merge commit the user undid
	ChangeRequest string     `yaml:"change_request,omitempty"` // What the user asked to be changed; part of the next agent's instructions
}

// PR states that end tracking.
const (
	PRStateMerged = "merged"
	PRStateClosed = "closed"
)

// HasOpenPR reports whether the task has a pull request the daemon should
// keep an eye on.
func (t *Task) HasOpenPR() bool {
	return t.PRURL != "" && t.PRState != PRStateMerged && t.PRState != PRStateClosed
}

// PRNeedsAttention reports whether the task's open PR is waiting on the
// user: a failing check or a reviewer asking for changes.
func (t *Task) PRNeedsAttention() bool {
	return t.HasOpenPR() && (t.PRChecks == "failing" || t.PRReview == "changes_requested")
}

// Task kinds.
const (
	TaskKindQueue   = ""        // Ordinary queue task
	TaskKindSession = "session" // Started by hand; excluded from run-all / wildfire
)

// Finish states.
const (
	FinishStatePending  = "pending"
	FinishStateFinished = "finished"
)

// Task source kinds.
const (
	TaskSourceGitHubIssue = "github_issue"
)

// TaskSource records where an imported task came from so a re-import can
// skip it and the PR can close the issue.
type TaskSource struct {
	Kind   string `yaml:"kind"`             // "github_issue"
	Repo   string `yaml:"repo,omitempty"`   // owner/name
	Number int    `yaml:"number,omitempty"` // Issue number
	URL    string `yaml:"url,omitempty"`
}

// IsSession reports whether the task was started by hand as a session.
func (t *Task) IsSession() bool {
	return t.Kind == TaskKindSession
}

// NewTask creates a new task with default values. Position is left at the
// zero value — the task manager owns work-queue ordering and fills it in.
func NewTask(id string, taskNumber int, title, prompt string) *Task {
	now := time.Now().UTC()
	return &Task{
		Version:       1,
		TaskID:        id,
		TaskNumber:    taskNumber,
		Title:         title,
		Prompt:        prompt,
		Status:        TaskStatusDraft,
		AgentSessions: 0,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
}

// IsDeleted returns true if the task has been soft deleted.
func (t *Task) IsDeleted() bool {
	return t.DeletedAt != nil
}

// Delete soft deletes the task.
func (t *Task) Delete() {
	now := time.Now().UTC()
	t.DeletedAt = &now
	t.UpdatedAt = now
}

// Restore restores a soft deleted task.
func (t *Task) Restore() {
	t.DeletedAt = nil
	t.RetrofitArchived = false
	if t.VerifyState == VerifyChecking { // cancelled by the deletion
		t.VerifyState, t.FinishState = "", FinishStatePending
	}
	t.UpdatedAt = time.Now().UTC()
}

// HiddenFromInsights reports whether insights/metrics rollups should skip
// this task. Ordinary trashed tasks are excluded (pre-v10 behavior), but
// tasks archived by the definition-retrofit flow keep counting — archiving
// folded work is bookkeeping, not a retraction of shipped output.
func (t *Task) HiddenFromInsights() bool {
	return t.IsDeleted() && !t.RetrofitArchived
}

// MarkDone marks the task as done.
func (t *Task) MarkDone(success bool, failureReason string) {
	now := time.Now().UTC()
	t.Status = TaskStatusDone
	t.Success = &success
	if !success {
		t.FailureReason = failureReason
	}
	t.CompletedAt = &now
	t.UpdatedAt = now
}

// Reopen clears the outcome of the previous run, for a task that goes back
// to draft or ready. Without it the next run's work is treated as already
// finished and never merged, pushed or proposed.
func (t *Task) Reopen() {
	switch {
	case t.UndoneCommit != "":
		t.ChangeRequest = fmt.Sprintf("An earlier version of this work was merged as %s and then undone. `git show -m --first-parent %s` shows it.", t.UndoneCommit, t.UndoneCommit)
	case t.Landed():
		t.ChangeRequest = ""
	}
	t.UndoneCommit = ""
	t.ReviewedAt = nil
	t.Success = nil
	t.FailureReason = ""
	t.MergeFailureReason = ""
	t.CompletedAt = nil
	t.FinishState = ""
	t.FinishedWith = ""
	t.FinishError = ""
	// A parked task that is tried again starts from what went wrong, with a
	// fresh set of attempts.
	if t.VerifyState == VerifyFailed {
		t.VerifyState = VerifyFixing
	} else {
		t.VerifyState = ""
	}
	t.VerifyAttempts = 0
}

// Landed reports whether tasks that depend on this one can start: it is done,
// not reported as failed, and not waiting for the user.
func (t *Task) Landed() bool {
	return t.Status == TaskStatusDone && (t.Success == nil || *t.Success) &&
		t.MergeFailureReason == "" && t.UndoneCommit == "" && t.FinishState != FinishStatePending &&
		t.VerifyState != VerifyChecking && t.VerifyState != VerifyFixing && t.VerifyState != VerifyFailed
}

// Start marks the task as started by an agent.
func (t *Task) Start() {
	now := time.Now().UTC()
	// Also covers a task reopened by editing its file, which bypasses the
	// task manager. Pending work is left alone: nothing has finished it yet.
	if t.Status != TaskStatusDone && (t.FinishState == FinishStateFinished || t.CompletedAt != nil) {
		t.Reopen()
	}
	if t.StartedAt == nil {
		t.StartedAt = &now
	}
	t.AgentSessions++
	t.UpdatedAt = now
}

// taskTimeFields are the YAML keys whose value type is time.Time or
// *time.Time. Some agents emit `started_at: ""` (literal empty string) when
// generating new task files; gopkg.in/yaml.v3 rejects that with a parse
// error which used to poison the entire LoadAllTasks call and silently halt
// wildfire chaining (v7.2.0 fix).
var taskTimeFields = map[string]struct{}{
	"pr_checked_at": {},
	"created_at":    {},
	"started_at":    {},
	"completed_at":  {},
	"updated_at":    {},
	"deleted_at":    {},
}

// UnmarshalYAML treats empty-string scalars on time-typed fields as null so a
// stray `started_at: ""` (or any other timestamp written as `""`) decodes to
// the zero time / nil pointer instead of erroring out. Everything else falls
// through to the default decoder.
func (t *Task) UnmarshalYAML(node *yaml.Node) error {
	if node != nil && node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i]
			val := node.Content[i+1]
			if key == nil || val == nil {
				continue
			}
			if key.Kind != yaml.ScalarNode || val.Kind != yaml.ScalarNode {
				continue
			}
			if _, ok := taskTimeFields[key.Value]; !ok {
				continue
			}
			if val.Value == "" {
				val.Tag = "!!null"
			}
		}
	}
	type rawTask Task
	return node.Decode((*rawTask)(t))
}
