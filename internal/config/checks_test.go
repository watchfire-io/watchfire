package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/watchfire-io/watchfire/internal/models"
)

func TestSuggestChecks(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		want  []models.Check
		setup string
		run   string
	}{
		"empty": {},
		"node": {
			files: map[string]string{
				"package.json":   `{"scripts":{"test":"vitest","lint":"eslint .","dev":"vite"}}`,
				"pnpm-lock.yaml": "",
			},
			want:  []models.Check{{Name: "lint", Command: "pnpm run lint"}, {Name: "test", Command: "pnpm run test"}},
			setup: "pnpm install --frozen-lockfile", run: "pnpm run dev",
		},
		"npm placeholder test": {
			files: map[string]string{"package.json": `{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"}}`},
			setup: "npm install",
		},
		"make wins over go": {
			files: map[string]string{"Makefile": "GO := go\n.PHONY: test\ntest: build\n\tgo test ./...\n", "go.mod": "module x"},
			want: []models.Check{
				{Name: "test", Command: "make test"}, {Name: "build", Command: "go build ./..."}, {Name: "vet", Command: "go vet ./..."},
			},
		},
		"rust": {
			files: map[string]string{"Cargo.toml": ""},
			want:  []models.Check{{Name: "build", Command: "cargo build"}, {Name: "test", Command: "cargo test"}},
		},
	} {
		dir := t.TempDir()
		for f, body := range c.files {
			if err := os.WriteFile(filepath.Join(dir, f), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		got := SuggestChecks(dir)
		if !reflect.DeepEqual(got.Checks.Checks, c.want) || got.SetupCommand != c.setup || got.Checks.RunCommand != c.run {
			t.Errorf("%s: got %+v", name, got)
		}
	}
}

func TestVerifyResultIsNotATask(t *testing.T) {
	dir := t.TempDir()
	if err := SaveVerifyResult(dir, &models.VerifyResult{TaskNumber: 3, Status: models.CheckFailed,
		Checks: []models.CheckResult{{Name: "test", Status: models.CheckTimedOut, Output: "a: b\n\"c\"\n"}}}); err != nil {
		t.Fatal(err)
	}
	if tasks, err := LoadAllTasks(dir); err != nil || len(tasks) != 0 {
		t.Errorf("tasks = %v, %v", tasks, err)
	}
	r, err := LoadVerifyResult(dir, 3)
	if err != nil || r.Summary() != "checks failed: test (timed out)" || r.Checks[0].Output != "a: b\n\"c\"\n" {
		t.Errorf("result = %+v, %v", r, err)
	}
}

func TestApprovedChecks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	c := models.ProjectChecks{Checks: []models.Check{{Name: "a", Command: "b"}}}
	if ChecksApproved("id", c) {
		t.Error("approved before anyone approved")
	}
	if err := ApproveChecks("id", c); err != nil {
		t.Fatal(err)
	}
	if !ChecksApproved("id", c) || ChecksApproved("id", models.ProjectChecks{}) || ApproveChecks("../x", c) == nil {
		t.Error("approval does not match")
	}
}
