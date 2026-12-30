//go:build !windows

package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/watchfire-io/watchfire/internal/daemon/agent/backend"
	"github.com/watchfire-io/watchfire/internal/models"
)

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeT(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Whoever commits to the target branch at the last moment, the untested
// combination does not land.
func TestLandCommitOnlyOnTheTestedBase(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, v := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(v, "t")
	}
	for _, v := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(v, "t@example.com")
	}
	dir := t.TempDir()
	gitT(t, dir, "init", "-q", "-b", "main")
	writeT(t, filepath.Join(dir, "a"), "a\n")
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-qm", "base")
	base := gitT(t, dir, "rev-parse", "HEAD")
	gitT(t, dir, "checkout", "-qb", "work")
	writeT(t, filepath.Join(dir, "b"), "b\n")
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-qm", "work")
	tip := gitT(t, dir, "rev-parse", "HEAD")
	gitT(t, dir, "checkout", "-q", "main")

	writeT(t, filepath.Join(dir, "c"), "c\n")
	if err := CommitDirtyMain(dir); err != nil { // as an agent's start does
		t.Fatal(err)
	}
	moved := gitT(t, dir, "rev-parse", "HEAD")
	if err := landCommit(dir, "work", base, tip); !errors.Is(err, errTargetMoved) {
		t.Fatalf("landCommit on a moved branch = %v", err)
	}
	if gitT(t, dir, "rev-parse", "HEAD") != moved || gitT(t, dir, "status", "--porcelain") != "" {
		t.Error("the refused merge changed the checkout")
	}

	gitT(t, dir, "reset", "-q", "--hard", base)
	writeT(t, filepath.Join(dir, "a"), "being edited\n")
	if err := landCommit(dir, "work", base, tip); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, dir, "log", "-1", "--format=%P|%s"); got != base+" "+tip+"|Merge work" {
		t.Errorf("merge commit = %q", got)
	}
	if got := gitT(t, dir, "status", "--porcelain"); got != "M a" {
		t.Errorf("status after the merge = %q, want only the user's edit", got)
	}
}

func TestMissingSandboxStopsEverything(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	sandboxMissingReason = func() string { return "this system has none" }
	t.Cleanup(func() { sandboxMissingReason = platformSandboxMissing })

	for _, kind := range []string{"", SandboxAuto, SandboxSeatbelt, SandboxLandlock, SandboxBwrap} {
		if cmd, _, err := SpawnSandboxedWith(kind, home, home, backend.SandboxExtras{}, "true"); err == nil {
			t.Errorf("sandbox %q: got a command to run: %v", kind, cmd.Args)
		}
	}
	if _, _, err := SpawnSandboxedWith(SandboxNone, home, home, backend.SandboxExtras{}, "true"); err != nil {
		t.Errorf("without the sandbox: %v", err)
	}

	m := NewManager()
	_, err := m.StartAgent(StartOptions{ProjectID: "p", ProjectPath: t.TempDir(), Mode: ModeChat, Sandbox: SandboxAuto})
	if err == nil || !strings.Contains(err.Error(), "watchfire sandbox off") {
		t.Errorf("StartAgent = %v, want a refusal that says what to do", err)
	}

	// Not a failed check: no agent could fix this.
	proj := &models.Project{Sandbox: "on", ProjectChecks: models.ProjectChecks{Checks: []models.Check{{Name: "test", Command: "true"}}}}
	out := verifyWork(context.Background(), t.TempDir(), proj, &models.Task{TaskNumber: 1}, gateMerge)
	if out.result != nil || !strings.Contains(out.blocked, "the checks could not run") {
		t.Errorf("verifyWork = %+v, want blocked", out)
	}
}
