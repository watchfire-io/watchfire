package project

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/models"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newGitDir(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := filepath.Join(home, "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q", "-b", "main")
	gitIn(t, dir, "config", "user.name", "t")
	gitIn(t, dir, "config", "user.email", "t@example.com")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "init")
	return dir
}

// init on a repository the user does not own: no tracked file changes, no
// commit, and .watchfire/ still invisible to `git status`.
func TestCreateProjectGitExcludeLeavesNoTrace(t *testing.T) {
	dir := newGitDir(t)
	head := gitIn(t, dir, "rev-parse", "HEAD")

	pwe, err := NewManager().CreateProject(CreateOptions{
		Path:       dir,
		Name:       "kibana",
		GitExclude: true,
		Workflow:   &Workflow{FinishAction: models.FinishPR, BaseRef: "upstream/main", WorktreeRoot: "~/.watchfire/worktrees"},
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if got := gitIn(t, dir, "rev-parse", "HEAD"); got != head {
		t.Errorf("init created a commit: HEAD %s → %s", head, got)
	}
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); err == nil {
		t.Errorf("init created a .gitignore")
	}
	if out := gitIn(t, dir, "status", "--porcelain"); out != "" {
		t.Errorf("git status is not clean after init:\n%s", out)
	}
	exclude, _ := os.ReadFile(filepath.Join(dir, ".git", "info", "exclude"))
	if !strings.Contains(string(exclude), ".watchfire/") {
		t.Errorf(".git/info/exclude missing the entry:\n%s", exclude)
	}
	if pwe.Project.FinishAction != models.FinishPR || pwe.Project.BaseRef != "upstream/main" {
		t.Errorf("workflow not applied: %+v", pwe.Project)
	}

	// Idempotent: a second run does not duplicate the line.
	if err := addToGitExclude(dir); err != nil {
		t.Fatal(err)
	}
	exclude, _ = os.ReadFile(filepath.Join(dir, ".git", "info", "exclude"))
	if strings.Count(string(exclude), ".watchfire/") != 1 {
		t.Errorf("exclude entry duplicated:\n%s", exclude)
	}
}

// The v10 default is unchanged: .gitignore is appended to and committed.
func TestCreateProjectDefaultStillCommitsGitignore(t *testing.T) {
	dir := newGitDir(t)
	head := gitIn(t, dir, "rev-parse", "HEAD")
	if _, err := NewManager().CreateProject(CreateOptions{Path: dir, Name: "demo"}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if !strings.Contains(string(data), ".watchfire/") {
		t.Errorf(".gitignore not updated")
	}
	if gitIn(t, dir, "rev-parse", "HEAD") == head {
		t.Errorf("the .gitignore change was not committed")
	}
	p, _ := config.LoadProject(dir)
	if p.FinishAction != "" || p.WorktreeRoot != "" {
		t.Errorf("default project gained workflow settings: %+v", p)
	}
}

func TestUpdateProjectWorkflowValidation(t *testing.T) {
	mgr, id, path := setupTempProject(t)

	if _, err := mgr.UpdateProject(UpdateOptions{ProjectID: id, Workflow: &Workflow{FinishAction: "yolo"}}); err == nil {
		t.Errorf("invalid finish action accepted")
	}
	if _, err := mgr.UpdateProject(UpdateOptions{ProjectID: id, Workflow: &Workflow{FinishAction: models.FinishDiscard}}); err == nil {
		t.Errorf("discard accepted as a project default")
	}
	if _, err := mgr.UpdateProject(UpdateOptions{ProjectID: id, Workflow: &Workflow{MaxParallel: 99}}); err == nil {
		t.Errorf("max_parallel 99 accepted")
	}
	if _, err := mgr.UpdateProject(UpdateOptions{ProjectID: id, Workflow: &Workflow{PRBaseRepo: "nope"}}); err == nil {
		t.Errorf("malformed pr_base_repo accepted")
	}

	if _, err := mgr.UpdateProject(UpdateOptions{ProjectID: id, Workflow: &Workflow{
		FinishAction: models.FinishPR, PRDraft: true, PushRemote: " fork ", PRBaseRepo: "elastic/kibana",
		BranchTemplate: "{slug}", SetupCommand: "yarn kbn bootstrap", MaxParallel: 3,
	}}); err != nil {
		t.Fatalf("valid workflow rejected: %v", err)
	}
	p, _ := config.LoadProject(path)
	if p.FinishAction != models.FinishPR || !p.PRDraft || p.PushRemote != "fork" || p.PRBaseRepo != "elastic/kibana" ||
		p.BranchTemplate != "{slug}" || p.SetupCommand != "yarn kbn bootstrap" || p.MaxParallel != 3 {
		t.Errorf("workflow not persisted: %+v", p)
	}

	// An update that does not mention the workflow leaves it alone…
	name := "renamed"
	if _, err := mgr.UpdateProject(UpdateOptions{ProjectID: id, Name: &name}); err != nil {
		t.Fatal(err)
	}
	p, _ = config.LoadProject(path)
	if p.FinishAction != models.FinishPR || p.MaxParallel != 3 {
		t.Errorf("unrelated update cleared the workflow: %+v", p)
	}
	// …and an empty block returns the project to v10 behaviour.
	if _, err := mgr.UpdateProject(UpdateOptions{ProjectID: id, Workflow: &Workflow{}}); err != nil {
		t.Fatal(err)
	}
	p, _ = config.LoadProject(path)
	if p.FinishAction != "" || p.MaxParallel != 0 || p.PushRemote != "" {
		t.Errorf("empty workflow did not reset: %+v", p)
	}
}
