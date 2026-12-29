// Package review holds what the terminal clients (TUI and CLI) say about a
// piece of finished work and offer to do with it. The app has the same rules
// in gui/src/renderer/src/lib/review.ts; keep the two in step.
package review

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	pb "github.com/watchfire-io/watchfire/proto"
)

// Action is something the user can do with a task's work.
type Action string

// The actions.
const (
	Reviewed    Action = "reviewed"
	Dismiss     Action = "dismiss" // Reviewed, for work that failed
	Unreview    Action = "unreview"
	Retry       Action = "retry"
	Changes     Action = "changes"
	Undo        Action = "undo"
	Merge       Action = "merge"
	MergeAnyway Action = "merge_anyway"
	Finish      Action = "finish" // the other finish actions
	Discard     Action = "discard"
)

// Tone is how a state is coloured.
type Tone int

// The tones.
const (
	Plain Tone = iota
	Good
	Warn
	Bad
	Busy
)

// State is where a task's work stands. The first action is the suggested one.
type State struct {
	Headline string
	Problem  string // why it is not simply done; "" when it is
	Tone     Tone
	Actions  []Action
}

// Has reports whether the action is offered.
func (s State) Has(a Action) bool {
	for _, x := range s.Actions {
		if x == a {
			return true
		}
	}
	return false
}

var finishedHeadlines = map[string]string{
	"push":          "Pushed",
	"keep_branch":   "Kept on its branch",
	"keep_worktree": "Kept in its worktree",
	"discard":       "Discarded",
}

// StateOf says where the work under review stands.
func StateOf(r *pb.Review) State {
	t := r.GetTask()
	target := r.GetTargetBranch()
	if target == "" {
		target = "the checked-out branch"
	}
	pending := t.GetFinishState() == "pending"
	switch {
	case t.GetVerifyState() == "checking":
		return State{Headline: "Being checked", Tone: Busy}
	case r.GetActive():
		return State{Headline: "Still being worked on", Tone: Busy}
	case t.GetStatus() != "done" && pending:
		return State{Headline: "Finished", Actions: []Action{Merge, Finish, Discard}}
	case t.GetStatus() != "done" && t.GetVerifyState() == "fixing":
		return State{Headline: "Queued for another try"}
	case t.GetStatus() != "done":
		return State{Headline: "Not finished yet"}
	case t.GetUndoneCommit() != "":
		return State{Headline: "Merge undone on " + target, Actions: []Action{Changes, Retry}}
	case t.GetVerifyState() == "failed":
		s := State{Headline: "Did not pass its checks", Problem: Sentence(t.GetFinishError()), Tone: Bad,
			Actions: []Action{Retry, Changes, MergeAnyway, Finish, Discard}}
		if AgentGaveUp(t) {
			s.Headline, s.Problem = "The agent reported a failure", t.GetFailureReason()
		}
		return s
	case t.GetMergeFailureReason() != "":
		return State{Headline: "Could not be merged", Problem: t.GetMergeFailureReason(), Tone: Bad,
			Actions: []Action{Merge, Retry, Changes, Finish, Discard}}
	case pending:
		s := State{Headline: "Finished; choose what happens to it", Problem: Sentence(t.GetFinishError()), Tone: Warn,
			Actions: []Action{Merge, Changes, Finish, Discard}}
		if s.Problem != "" {
			s.Tone = Bad
		}
		return s
	}

	seen := Reviewed
	if t.GetReviewedAt() != nil {
		seen = Unreview
	}
	switch {
	case t.Success != nil && !t.GetSuccess():
		if seen == Reviewed {
			seen = Dismiss
		}
		return State{Headline: "The agent reported a failure", Problem: t.GetFailureReason(), Tone: Bad,
			Actions: []Action{Retry, Changes, seen}}
	case r.GetMergeCommit() != "":
		return State{Headline: "Merged into " + target, Tone: Good, Actions: []Action{seen, Changes, Undo}}
	case t.GetPrUrl() != "":
		s := State{Headline: "Pull request open", Tone: Good, Actions: []Action{seen, Changes}}
		if t.GetPrNeedsAttention() {
			s.Tone = Warn
		}
		if t.GetPrState() == "merged" || t.GetPrState() == "closed" {
			s.Headline, s.Actions = "Pull request "+t.GetPrState(), []Action{seen}
		}
		return s
	}
	headline := finishedHeadlines[t.GetFinishedWith()]
	if headline == "" {
		headline = "Finished"
	}
	return State{Headline: headline, Tone: Good, Actions: []Action{seen, Changes}}
}

// AgentGaveUp tells work whose agent reported a failure from work that did
// not pass its checks: the daemon records that as the failure reason too.
func AgentGaveUp(t *pb.Task) bool {
	r := t.GetFailureReason()
	return r != "" && r != t.GetFinishError()
}

// ChangesHint says what happens to a request for changes.
func ChangesHint(r *pb.Review) string {
	t := r.GetTask()
	switch {
	case t.GetPrState() == "open" || t.GetPrState() == "draft":
		return "A follow-up session starts on the pull request's branch."
	case t.GetUndoneCommit() != "":
		return "The task is queued again, starting from the current branch."
	case r.GetMergeCommit() != "":
		return "This work is merged, so a new task is queued for the changes."
	}
	return "The task is queued again and continues on its own branch."
}

// SentText confirms a request for changes.
func SentText(resp *pb.RequestChangesResponse) string {
	name := fmt.Sprintf("#%04d", resp.GetTask().GetTaskNumber())
	switch resp.GetHow() {
	case "new_task":
		return "Queued as " + name
	case "follow_up":
		return "Follow-up " + name + " started"
	}
	return name + " is back in the queue"
}

// ItemText says in one line why an item is in the Inbox.
func ItemText(it *pb.InboxItem) string {
	if s := it.GetTask().GetFailureReason(); s != "" {
		return Sentence(OneLine(s))
	}
	if it.GetKind() == "review" {
		return fmt.Sprintf("+%d -%d", it.GetAdditions(), it.GetDeletions())
	}
	if d := OneLine(it.GetDetail()); d != "" {
		return Sentence(d)
	}
	switch it.GetKind() {
	case "agent":
		return "The agent is waiting"
	case "checks_failed":
		return "Checks failed"
	case "merge_failed":
		return "Merge failed"
	case "task_failed":
		return "Task failed"
	case "pull_request":
		return "Pull request needs you"
	}
	return "Finished"
}

// ProjectLine says where a project stands, e.g. "1 at work, 3 ready to run".
func ProjectLine(p *pb.InboxProject) string {
	working, checking := 0, 0
	for _, r := range p.GetRunning() {
		if r.Checking {
			checking++
		} else {
			working++
		}
	}
	var parts []string
	add := func(n int, text string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, text))
		}
	}
	add(working, "at work")
	add(checking, "being checked")
	add(int(p.GetReady()-p.GetBlocked()), "ready to run")
	add(int(p.GetBlocked()), "waiting for another task")
	if p.GetDrafts() == 1 {
		parts = append(parts, "1 draft")
	} else {
		add(int(p.GetDrafts()), "drafts")
	}
	switch {
	case len(parts) > 0:
		return strings.Join(parts, ", ")
	case p.GetTasks() == 0:
		return "no tasks yet"
	}
	return "all tasks done"
}

// CanTick reports whether an Inbox item goes away by marking it reviewed.
func CanTick(it *pb.InboxItem) bool {
	return it.GetTask() != nil && (it.GetKind() == "review" || it.GetKind() == "task_failed")
}

// Sentence gives daemon errors, lower case as Go errors are, a capital.
func Sentence(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// OneLine folds text onto one line.
func OneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
