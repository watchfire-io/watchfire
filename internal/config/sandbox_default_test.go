package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/watchfire-io/watchfire/internal/models"
)

// Someone who updates keeps the sandbox, also when settings.yaml never said
// anything about it; a new user starts without one.
func TestEnsureSandboxDefault(t *testing.T) {
	for _, tc := range []struct {
		name, settings string
		projects       bool
		missing        bool
		want           string
	}{
		{"new user", "", false, false, "none"},
		{"update without a settings file", "", true, false, "auto"},
		{"update with a settings file that does not say", "version: 1\ndefaults:\n  default_agent: codex\n", true, false, "auto"},
		{"already chosen", "version: 1\ndefaults:\n  default_sandbox: none\n", true, false, "none"},
		{"update on a system without a sandbox", "", true, true, "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			if err := os.MkdirAll(filepath.Join(home, ".watchfire"), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.settings != "" {
				if err := os.WriteFile(filepath.Join(home, ".watchfire", "settings.yaml"), []byte(tc.settings), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			index := models.NewProjectsIndex()
			if tc.projects {
				index.Projects = append(index.Projects, models.ProjectEntry{ProjectID: "p", Name: "p", Path: "/p"})
			}
			if err := SaveProjectsIndex(index); err != nil {
				t.Fatal(err)
			}
			if err := EnsureSandboxDefault(!tc.missing); err != nil {
				t.Fatal(err)
			}
			// A project added later does not change what was decided.
			index.Projects = append(index.Projects, models.ProjectEntry{ProjectID: "q", Name: "q", Path: "/q"})
			if err := SaveProjectsIndex(index); err != nil {
				t.Fatal(err)
			}
			if err := EnsureSandboxDefault(!tc.missing); err != nil {
				t.Fatal(err)
			}
			s, err := LoadSettings()
			if err != nil || s.Defaults.DefaultSandbox != tc.want {
				t.Fatalf("default_sandbox = %q (%v), want %q", s.Defaults.DefaultSandbox, err, tc.want)
			}
		})
	}
}
