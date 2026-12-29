//go:build !windows

package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

func (e *e2e) inbox(projectID string) []*pb.InboxItem {
	e.t.Helper()
	got, err := e.review.ListInbox(e.ctx(), &pb.ListInboxRequest{ProjectId: projectID})
	if err != nil {
		e.t.Fatal(err)
	}
	return got.Items
}

func (e *e2e) inboxHas(projectID, kind string, n int32) bool {
	for _, it := range e.inbox(projectID) {
		if it.Kind == kind && it.GetTask().GetTaskNumber() == n {
			return true
		}
	}
	return false
}

func (e *e2e) runTask(projectID string, n int32) {
	e.startMode(projectID, "task", n)
	e.waitFor("the task to finish", 60*time.Second, func() bool {
		t := e.task(projectID, n)
		return t.Status == "done" && len(e.running(projectID)) == 0
	})
}

func TestE2EReviewUndoAndRework(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("review", nil, false)
	e.checks(id, check("true"))
	n := e.readyTask(id, "one")
	// Finished before the Inbox existed: not put up for review.
	old := time.Now().Add(-48 * time.Hour).UTC()
	yes := true
	if err := config.SaveTask(dir, &models.Task{Version: 1, TaskID: "oldoldol", TaskNumber: 50, Title: "old", Prompt: "p",
		Status: models.TaskStatusDone, Success: &yes, CreatedAt: old, StartedAt: &old, CompletedAt: &old, UpdatedAt: old}); err != nil {
		t.Fatal(err)
	}
	e.runTask(id, n)
	e.waitFor("the result in the inbox", 20*time.Second, func() bool { return e.inboxHas(id, InboxReview, n) })
	if items := e.inbox(""); len(items) != 1 || items[0].NeedsYou {
		t.Fatalf("inbox = %+v", items)
	}
	ref := &pb.TaskId{ProjectId: id, TaskNumber: n}
	rv, err := e.review.GetReview(e.ctx(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if rv.MergeCommit == "" || rv.UndoBlocked != "" || rv.TargetBranch == "" || rv.Verify.GetStatus() != "passed" {
		t.Fatalf("review = %+v", rv)
	}

	for _, reviewed := range []bool{true, false} {
		if _, stepErr := e.review.SetReviewed(e.ctx(), &pb.SetReviewedRequest{ProjectId: id, TaskNumbers: []int32{n}, Reviewed: reviewed}); stepErr != nil {
			t.Fatal(stepErr)
		}
		if e.inboxHas(id, InboxReview, n) == reviewed {
			t.Errorf("reviewed=%v did not show in the inbox", reviewed)
		}
	}

	// Uncommitted work stops the undo, and survives it being tried.
	readme := filepath.Join(dir, "README.md")
	before, _ := os.ReadFile(readme)
	if stepErr := os.WriteFile(readme, []byte("mine\n"), 0o644); stepErr != nil {
		t.Fatal(stepErr)
	}
	if _, stepErr := e.review.UndoMerge(e.ctx(), ref); stepErr == nil || !strings.Contains(stepErr.Error(), "uncommitted") {
		t.Fatalf("undo with a dirty checkout: %v", stepErr)
	}
	if data, _ := os.ReadFile(readme); string(data) != "mine\n" {
		t.Fatal("the user's edit was lost")
	}
	if stepErr := os.WriteFile(readme, before, 0o644); stepErr != nil {
		t.Fatal(stepErr)
	}

	undone, err := e.review.UndoMerge(e.ctx(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if undone.UndoneCommit != rv.MergeCommit || onMain(e, dir, "task-0001.txt") || e.inboxHas(id, InboxReview, n) {
		t.Fatalf("not undone: %+v", undone)
	}
	if _, stepErr := e.review.UndoMerge(e.ctx(), ref); stepErr == nil {
		t.Error("undone twice")
	}

	// Sent back, the task lands again although git saw its first version merged.
	e.script(".hook", `printf '%s' "$system" > "$log.system"`)
	resp, err := e.review.RequestChanges(e.ctx(), &pb.RequestChangesRequest{ProjectId: id, TaskNumber: n, Message: "use a better name",
		Comments: []*pb.LineComment{{Path: "task-0001.txt", Line: 1, Code: "work", Text: "say what it is"}}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.How != "retry" || resp.Task.Status != "ready" || resp.Task.UndoneCommit != "" {
		t.Fatalf("response = %+v", resp)
	}
	e.runTask(id, n)
	e.waitFor("the second version on main", 20*time.Second, func() bool { return onMain(e, dir, "task-0001.txt") })
	system, _ := os.ReadFile(e.agentLog + ".system")
	for _, want := range []string{"use a better name", "task-0001.txt, line 1", "> work", "say what it is", rv.MergeCommit} {
		if !strings.Contains(string(system), want) {
			t.Errorf("the agent was not told %q", want)
		}
	}

	// Merged work that needs changes becomes a new task.
	resp, err = e.review.RequestChanges(e.ctx(), &pb.RequestChangesRequest{ProjectId: id, TaskNumber: n, Message: "also this"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.How != "new_task" || resp.Task.TaskNumber == n || !strings.Contains(resp.Task.Prompt, "also this") {
		t.Errorf("response = %+v", resp)
	}
	if e.inboxHas(id, InboxReview, n) {
		t.Error("asking for changes did not count as reviewing")
	}
	if _, err := e.review.RequestChanges(e.ctx(), &pb.RequestChangesRequest{ProjectId: id, TaskNumber: n}); err == nil {
		t.Error("an empty request was accepted")
	}
}

func TestE2EUndoRefusesWhenLaterWorkBuildsOnIt(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("undoconflict", nil, false)
	n := e.readyTask(id, "one")
	e.runTask(id, n)
	e.waitFor("the work on main", 20*time.Second, func() bool { return onMain(e, dir, "task-0001.txt") })
	if err := os.WriteFile(filepath.Join(dir, "task-0001.txt"), []byte("changed since\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.git(dir, "commit", "-qam", "later work")
	head := e.git(dir, "rev-parse", "HEAD")
	_, err := e.review.UndoMerge(e.ctx(), &pb.TaskId{ProjectId: id, TaskNumber: n})
	if err == nil || !strings.Contains(err.Error(), "task-0001.txt") {
		t.Fatalf("err = %v", err)
	}
	if e.git(dir, "rev-parse", "HEAD") != head || strings.TrimSpace(e.git(dir, "status", "--porcelain", "-uno")) != "" {
		t.Error("the refused undo left something behind")
	}
}

func TestE2EParkedTaskIsInTheInboxAndRuns(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, dir := e.project("parkedreview", nil, false)
	c := check("false")
	c.RunCommand = `echo "ready on http://0.0.0.0:$PORT/x."; pwd; exec sleep 300`
	e.checks(id, c)
	n := e.readyTask(id, "one")
	e.startMode(id, "start-all", 0)
	e.waitFor("the parked task in the inbox", 90*time.Second, func() bool { return e.inboxHas(id, InboxChecksFailed, n) })

	ref := &pb.TaskId{ProjectId: id, TaskNumber: n}
	if rv, err := e.review.GetReview(e.ctx(), ref); err != nil || rv.UndoBlocked == "" || rv.RunBlocked != "" {
		t.Errorf("review = %+v, %v", rv, err)
	}
	app, err := e.review.StartApp(e.ctx(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if app.Dir != config.TaskWorktreePath(dir, int(n)) {
		t.Errorf("runs in %s", app.Dir)
	}
	e.waitFor("the app's address", 10*time.Second, func() bool {
		app, err = e.review.GetApp(e.ctx(), ref)
		return err == nil && app.State == "running" && strings.HasPrefix(app.Url, "http://localhost:") && strings.HasSuffix(app.Url, "/x")
	})
	if app, err = e.review.StopApp(e.ctx(), ref); err != nil || app.State != "stopped" {
		t.Errorf("after stop: %+v, %v", app, err)
	}
}

func TestE2EInboxSaysWhereProjectsStand(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	e := newE2E(t)
	id, _ := e.project("standing", nil, false)
	list := func() *pb.Inbox {
		got, err := e.review.ListInbox(e.ctx(), &pb.ListInboxRequest{})
		if err != nil || len(got.Projects) != 1 {
			t.Fatalf("inbox = %+v, %v", got, err)
		}
		return got
	}
	if p := list().Projects[0]; p.Tasks != 0 || p.HasChecks {
		t.Fatalf("new project = %+v", p)
	}
	n := e.readyTask(id, "one")
	if p := list().Projects[0]; p.Tasks != 1 || p.Ready != 1 || p.Blocked != 0 {
		t.Fatalf("with a ready task = %+v", p)
	}
	e.runTask(id, n)
	e.waitFor("the result in the inbox", 20*time.Second, func() bool { return e.inboxHas(id, InboxReview, n) })
	if got := list(); len(got.Recent) != 0 || got.Projects[0].Ready != 0 {
		t.Fatalf("a result was listed twice: %+v", got)
	}
	if _, err := e.review.SetReviewed(e.ctx(), &pb.SetReviewedRequest{ProjectId: id, TaskNumbers: []int32{n}, Reviewed: true}); err != nil {
		t.Fatal(err)
	}
	if got := list(); len(got.Items) != 0 || len(got.Recent) != 1 || got.Recent[0].NeedsYou {
		t.Fatalf("reviewed result = %+v", got)
	}
}
