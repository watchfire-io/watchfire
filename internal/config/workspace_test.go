package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/watchfire-io/watchfire/internal/models"
)

func TestRenderBranchName(t *testing.T) {
	issue := &models.Task{TaskNumber: 7, TaskID: "abcd1234", Title: "Fix: crash on empty input!",
		Source: &models.TaskSource{Number: 412}}
	plain := &models.Task{TaskNumber: 7, TaskID: "abcd1234", Title: "Fix: crash on empty input!"}

	cases := []struct {
		template string
		task     *models.Task
		want     string
	}{
		{"", plain, "watchfire/0007-fix-crash-on-empty-input"},
		{"{slug}", plain, "fix-crash-on-empty-input"},
		{"fix/{issue}-{slug}", issue, "fix/412-fix-crash-on-empty-input"},
		{"fix/{issue}-{slug}", plain, "fix/7-fix-crash-on-empty-input"}, // no issue → task number
		{"wf/{id}", plain, "wf/abcd1234"},
		{"me/{number}", plain, "me/0007"},
		// Unsafe input never produces an invalid ref.
		{"feat/..//{slug}.lock", plain, "feat/fix-crash-on-empty-input"},
		{"a b~c^d:{number}", plain, "a-b-c-d-0007"},
		{"///", plain, "watchfire/0007"},
	}
	for _, c := range cases {
		if got := RenderBranchName(c.template, c.task); got != c.want {
			t.Errorf("RenderBranchName(%q) = %q, want %q", c.template, got, c.want)
		}
	}

	untitled := &models.Task{TaskNumber: 3, Title: "!!!"}
	if got := RenderBranchName("", untitled); got != "watchfire/0003-task" {
		t.Errorf("untitled task branch = %q", got)
	}
}

func TestSlugify(t *testing.T) {
	if got := Slugify("  Hello,   World — again  ", 0); got != "hello-world-again" {
		t.Errorf("got %q", got)
	}
	long := Slugify("one two three four five six seven eight nine ten eleven", 20)
	if len(long) > 20 || long[len(long)-1] == '-' {
		t.Errorf("long slug = %q", long)
	}
}

func TestWorktreeBaseDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	project := "/work/kibana"

	if got := WorktreeBaseDir(project, &models.Project{ProjectID: "p1"}); got != filepath.Join(project, ".watchfire", "worktrees") {
		t.Errorf("default = %q", got)
	}
	if got := WorktreeBaseDir(project, nil); got != filepath.Join(project, ".watchfire", "worktrees") {
		t.Errorf("nil project = %q", got)
	}
	p := &models.Project{ProjectID: "p1", WorktreeRoot: "~/.watchfire/worktrees"}
	if got, want := WorktreeBaseDir(project, p), filepath.Join(home, ".watchfire", "worktrees", "p1"); got != want {
		t.Errorf("home root = %q, want %q", got, want)
	}
	p.WorktreeRoot = "/mnt/fast/wt"
	if got := WorktreeBaseDir(project, p); got != "/mnt/fast/wt/p1" {
		t.Errorf("absolute root = %q", got)
	}
	p.WorktreeRoot = "../wt"
	if got := WorktreeBaseDir(project, p); got != "/work/wt/p1" {
		t.Errorf("relative root = %q", got)
	}
}

func TestTaskWorkspaceFallsBackToLegacy(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(ProjectTasksDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	// No task file at all → legacy names, no error.
	ws := TaskWorkspace(dir, 5)
	if ws.Branch != "watchfire/0005" || ws.Path != filepath.Join(dir, ".watchfire", "worktrees", "0005") || ws.Managed {
		t.Errorf("missing task → %+v", ws)
	}

	legacy := models.NewTask("aaaaaaaa", 5, "t", "p")
	if err := SaveTask(dir, legacy); err != nil {
		t.Fatal(err)
	}
	if legacy := TaskWorkspace(dir, 5); legacy.Branch != "watchfire/0005" || legacy.Managed {
		t.Errorf("legacy task → %+v", legacy)
	}

	managed := models.NewTask("bbbbbbbb", 6, "t", "p")
	managed.Branch = "fix/6-thing"
	managed.WorktreePath = "/elsewhere/0006-thing"
	if err := SaveTask(dir, managed); err != nil {
		t.Fatal(err)
	}
	ws = TaskWorkspace(dir, 6)
	if ws.Branch != "fix/6-thing" || ws.Path != "/elsewhere/0006-thing" || !ws.Managed {
		t.Errorf("managed task → %+v", ws)
	}
	if TaskBranch(dir, 6) != "fix/6-thing" || TaskWorktreePath(dir, 6) != "/elsewhere/0006-thing" {
		t.Errorf("accessor mismatch")
	}
}

func TestIsInside(t *testing.T) {
	if !IsInside("/a/b", "/a/b/c") || !IsInside("/a/b", "/a/b") {
		t.Errorf("inside paths reported outside")
	}
	if IsInside("/a/b", "/a/bc") || IsInside("/a/b", "/a") || IsInside("/a/b", "/x/y") {
		t.Errorf("outside paths reported inside")
	}
}
