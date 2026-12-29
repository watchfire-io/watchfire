package project

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent"
	"github.com/watchfire-io/watchfire/internal/models"
)

// The sandbox is off unless asked for, and what it blocks only matters to a
// project that uses it.
func TestCreateProjectSandboxChoice(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	create := func(dir, sandbox string) (*models.Project, error) {
		path := filepath.Join(home, dir)
		if stepErr := os.MkdirAll(path, 0o755); stepErr != nil {
			t.Fatal(stepErr)
		}
		p, stepErr := NewManager().CreateProject(CreateOptions{Path: path, Sandbox: sandbox})
		return p.Project, stepErr
	}

	p, err := create("src/plain", "")
	if err != nil {
		t.Fatal(err)
	}
	settings, err := config.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if models.SandboxEnabled(models.ResolveSandbox("", p.Sandbox, settings.Defaults.DefaultSandbox)) {
		t.Errorf("a new project is sandboxed without being asked: %q", p.Sandbox)
	}
	if p, err = create("src/safe", "on"); err != nil || p.Sandbox != "on" {
		t.Errorf("sandbox = %v, %v; want on", p, err)
	}
	if _, err = create("src/odd", "docker"); err == nil {
		t.Error("an unknown sandbox was accepted")
	}

	blocked := filepath.Join("Desktop", "x")
	if agent.CheckProjectPath(home, filepath.Join(home, blocked)) == nil {
		t.Skip("this platform blocks no personal folders")
	}
	if _, err = create(blocked, "on"); err == nil {
		t.Error("a sandboxed project was created where the sandbox blocks it")
	}
	if _, err = create(blocked, ""); err != nil {
		t.Errorf("a project without a sandbox was refused: %v", err)
	}
}
