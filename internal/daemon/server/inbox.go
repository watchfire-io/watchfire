package server

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent"
	"github.com/watchfire-io/watchfire/internal/daemon/task"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

// The Inbox (v12): everything that waits for the user, across projects.

// Kinds of inbox item. All but review need the user before work can go on.
const (
	InboxAgent        = "agent"
	InboxChecksFailed = "checks_failed"
	InboxMergeFailed  = "merge_failed"
	InboxTaskFailed   = "task_failed"
	InboxFinish       = "finish"
	InboxPullRequest  = "pull_request"
	InboxReview       = "review"
	InboxRecent       = "recent" // dealt with, listed for reference
)

// inboxState is ~/.watchfire/inbox.yaml. Results from before Since are not
// put up for review: whoever upgrades would find years of them.
type inboxState struct {
	Since time.Time `yaml:"since"`
}

// inboxSince returns when the Inbox started, starting it if need be.
func inboxSince() time.Time {
	dir, err := config.GlobalDir()
	if err != nil {
		return time.Time{}
	}
	path := filepath.Join(dir, "inbox.yaml")
	var st inboxState
	if config.FileExists(path) && config.LoadYAML(path, &st) == nil && !st.Since.IsZero() {
		return st.Since
	}
	st.Since = time.Now().UTC()
	_ = config.SaveYAML(path, &st)
	return st.Since
}

// taskCache keeps parsed task files. The Inbox is read every few seconds for
// every project, and nearly all of those files never change again.
type taskCache struct {
	mu    sync.Mutex
	files map[string]cachedTask
}

type cachedTask struct {
	mtime time.Time
	size  int64
	task  *models.Task
}

// load returns the project's tasks that are not deleted. Callers must not
// change them.
func (c *taskCache) load(projectPath string) []*models.Task {
	dir := config.ProjectTasksDir(projectPath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.files == nil {
		c.files = map[string]cachedTask{}
	}
	seen := make(map[string]bool, len(entries))
	var out []*models.Task //nolint:prealloc // most entries may be metrics or deleted
	for _, e := range entries {
		n, err := strconv.Atoi(strings.TrimSuffix(e.Name(), ".yaml"))
		if err != nil {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(dir, e.Name())
		seen[path] = true
		got, ok := c.files[path]
		if !ok || !got.mtime.Equal(info.ModTime()) || got.size != info.Size() {
			t, err := config.LoadTask(projectPath, n)
			if err != nil {
				t = nil
			}
			got = cachedTask{mtime: info.ModTime(), size: info.Size(), task: t}
			c.files[path] = got
		}
		if got.task != nil && got.task.DeletedAt == nil {
			out = append(out, got.task)
		}
	}
	for path := range c.files {
		if filepath.Dir(path) == dir && !seen[path] {
			delete(c.files, path)
		}
	}
	return out
}

// inboxKind classifies a task no agent is working on; "" keeps it out.
func inboxKind(t *models.Task, since time.Time) (kind, detail string) {
	done := t.Status == models.TaskStatusDone
	switch {
	case t.VerifyState == models.VerifyChecking || t.VerifyState == models.VerifyFixing:
		return "", ""
	case done && t.VerifyState == models.VerifyFailed && t.FinishState == models.FinishStatePending:
		return InboxChecksFailed, t.FinishError
	case t.MergeFailureReason != "" && done:
		return InboxMergeFailed, t.MergeFailureReason
	case awaitingFinish(t):
		return InboxFinish, t.FinishError
	case t.PRNeedsAttention():
		if t.PRChecks == "failing" {
			return InboxPullRequest, "Checks are failing on the pull request"
		}
		return InboxPullRequest, "Changes were requested on the pull request"
	}
	// A task that never had an agent was marked done by hand.
	if !done || t.ReviewedAt != nil || t.StartedAt == nil || !completedAfter(t, since) {
		return "", ""
	}
	if t.Success != nil && !*t.Success {
		return InboxTaskFailed, t.FailureReason
	}
	if t.IsSession() {
		return "", "" // the user was there, and chose how it ended
	}
	return InboxReview, ""
}

func completedAt(t *models.Task) time.Time {
	if t.CompletedAt != nil {
		return *t.CompletedAt
	}
	return t.UpdatedAt
}

func completedAfter(t *models.Task, since time.Time) bool { return completedAt(t).After(since) }

// firstLine shortens a reason to what fits a list row.
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimRight(s[:i], ": ")
	}
	if r := []rune(s); len(r) > 240 {
		s = string(r[:239]) + "…"
	}
	return s
}

const (
	recentFor = 7 * 24 * time.Hour
	maxRecent = 20
)

// projectInbox is one project's part of the Inbox.
type projectInbox struct {
	items, recent []*pb.InboxItem
	project       *pb.InboxProject
}

// inbox lists what waits for the user in one project, what was dealt with
// lately, and where the project stands. nil when it cannot be read.
func (s *reviewService) inbox(projectID, projectPath string, since, now time.Time) *projectInbox {
	proj, _ := config.LoadProject(projectPath)
	if proj == nil {
		return nil
	}
	item := func(kind string) *pb.InboxItem {
		return &pb.InboxItem{
			Kind: kind, NeedsYou: kind != InboxReview && kind != InboxRecent,
			ProjectId: projectID, ProjectName: proj.Name, ProjectColor: proj.Color,
		}
	}
	tasks := s.cache.load(projectPath)
	byNumber := make(map[int]*models.Task, len(tasks))
	for _, t := range tasks {
		byNumber[t.TaskNumber] = t
	}

	out := &projectInbox{project: &pb.InboxProject{
		ProjectId: projectID, Name: proj.Name, Color: proj.Color, Tasks: int32(len(tasks)),
		HasChecks: proj.Required(), HasDefinition: strings.TrimSpace(proj.Definition) != "",
	}}
	busy := map[int]bool{}
	for _, ra := range s.sessions.manager.ListProjectAgents(projectID) {
		busy[ra.TaskNumber] = true
		title := ra.TaskTitle
		if title == "" {
			title = modeTitle(ra.Mode)
		}
		issue := ra.Process.GetIssue()
		if issue == nil {
			// The project's chat is open whether or not anything happens in it,
			// and work whose agent is done is listed below as being checked.
			if ra.Mode != agent.ModeChat && !agent.IsVerifying(projectPath, ra.TaskNumber) {
				out.project.Running = append(out.project.Running, &pb.InboxRun{
					SessionId: ra.SessionID, Mode: string(ra.Mode), TaskNumber: int32(ra.TaskNumber),
					Title: title, StartedAt: timestamppb.New(ra.StartedAt),
				})
			}
			continue
		}
		it := item(InboxAgent)
		it.SessionId, it.Title = ra.SessionID, title
		it.Detail = issueDetail(string(issue.Type), issue.Message, issue.CooldownUntil)
		it.At = timestamppb.New(issue.DetectedAt)
		if t := byNumber[ra.TaskNumber]; t != nil {
			it.Task = modelToProtoTask(t, projectID)
		}
		out.items = append(out.items, it)
	}
	for _, t := range tasks {
		if t.TaskNumber > 0 && agent.IsVerifying(projectPath, t.TaskNumber) {
			out.project.Running = append(out.project.Running, &pb.InboxRun{
				Mode: string(agent.ModeTask), TaskNumber: int32(t.TaskNumber), Title: t.Title, Checking: true,
			})
			continue
		}
		if !busy[t.TaskNumber] {
			countOpen(out.project, projectPath, t)
		}
		if busy[t.TaskNumber] {
			continue
		}
		kind, detail := inboxKind(t, since)
		if kind == "" {
			if !dealtWith(t, now) {
				continue
			}
			kind = InboxRecent
		}
		it := item(kind)
		it.Task, it.Title, it.Detail = modelToProtoTask(t, projectID), t.Title, firstLine(detail)
		it.At = timestamppb.New(completedAt(t))
		if m, err := config.ReadMetrics(projectPath, t.TaskNumber); err == nil && m != nil {
			it.Additions, it.Deletions, it.Files = int32(m.LinesAdded), int32(m.LinesRemoved), int32(m.FilesChanged)
		}
		if kind == InboxRecent {
			out.recent = append(out.recent, it)
		} else {
			out.items = append(out.items, it)
		}
	}
	return out
}

// countOpen adds a task nobody works on to the project's open tasks.
func countOpen(p *pb.InboxProject, projectPath string, t *models.Task) {
	switch t.Status {
	case models.TaskStatusDraft:
		p.Drafts++
	case models.TaskStatusReady:
		p.Ready++
		if len(task.Blockers(projectPath, t)) > 0 {
			p.Blocked++
		}
	}
}

// dealtWith reports whether a task is a result of the last days that needs
// nothing more. One that never had an agent was marked done by hand.
func dealtWith(t *models.Task, now time.Time) bool {
	return t.Status == models.TaskStatusDone && t.StartedAt != nil &&
		t.VerifyState != models.VerifyChecking && t.VerifyState != models.VerifyFixing &&
		completedAfter(t, now.Add(-recentFor))
}

func issueDetail(kind, message string, until *time.Time) string {
	switch kind {
	case "auth_required":
		return "The agent has to log in again"
	case "rate_limited":
		if until != nil {
			return "Out of quota; it continues at " + until.Local().Format("15:04")
		}
		return "Out of quota"
	case "input_required", "trust_dialog":
		// The context and the question; the options follow an empty line.
		question, _, _ := strings.Cut(strings.TrimSpace(message), "\n\n")
		if m := strings.Join(strings.Fields(question), " "); m != "" {
			return "Asks: " + m
		}
		return "The agent has a question"
	}
	if m := firstLine(message); m != "" {
		return m
	}
	return fmt.Sprintf("The agent stopped (%s)", kind)
}

func sortInbox(items []*pb.InboxItem) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].NeedsYou != items[j].NeedsYou {
			return items[i].NeedsYou
		}
		return items[i].At.AsTime().After(items[j].At.AsTime())
	})
}
