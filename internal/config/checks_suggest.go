package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/watchfire-io/watchfire/internal/models"
)

// CheckSuggestion is a starting point for a project's checks, read from its
// build files. It is only ever shown to the user, never applied by itself.
type CheckSuggestion struct {
	Checks       models.ProjectChecks
	SetupCommand string // Installs dependencies in a new worktree
}

var makeTarget = regexp.MustCompile(`(?m)^([A-Za-z0-9_.-]+)\s*:(?:[^=]|$)`)

// SuggestChecks looks at a repository's root for the commands its own
// tooling uses to build, lint and test it.
func SuggestChecks(dir string) CheckSuggestion {
	var s CheckSuggestion
	has := func(name string) bool { return FileExists(filepath.Join(dir, name)) }
	add := func(name, command string) {
		for _, c := range s.Checks.Checks {
			if c.Name == name {
				return // an earlier, more specific source has this one
			}
		}
		s.Checks.Checks = append(s.Checks.Checks, models.Check{Name: name, Command: command})
	}

	// A Makefile is the project's own list of commands; it wins.
	for _, mk := range []string{"Makefile", "makefile", "GNUmakefile"} {
		data, err := os.ReadFile(filepath.Join(dir, mk))
		if err != nil {
			continue
		}
		targets := map[string]bool{}
		for _, m := range makeTarget.FindAllStringSubmatch(string(data), -1) {
			targets[m[1]] = true
		}
		for _, t := range []string{"lint", "test"} {
			if targets[t] {
				add(t, "make "+t)
			}
		}
		break
	}

	if data, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		_ = json.Unmarshal(data, &pkg)
		pm, install := "npm", "npm install"
		switch {
		case has("pnpm-lock.yaml"):
			pm, install = "pnpm", "pnpm install --frozen-lockfile"
		case has("yarn.lock"):
			pm, install = "yarn", "yarn install"
		case has("bun.lock") || has("bun.lockb"):
			pm, install = "bun", "bun install"
		case has("package-lock.json"):
			install = "npm ci"
		}
		s.SetupCommand = install
		for _, name := range []string{"lint", "typecheck", "type-check", "test", "build"} {
			script, ok := pkg.Scripts[name]
			if !ok || strings.Contains(script, "no test specified") {
				continue
			}
			add(strings.ReplaceAll(name, "type-check", "typecheck"), pm+" run "+name)
		}
		for _, name := range []string{"dev", "start"} {
			if _, ok := pkg.Scripts[name]; ok {
				s.Checks.RunCommand = pm + " run " + name
				break
			}
		}
	}
	if has("go.mod") {
		add("build", "go build ./...")
		add("vet", "go vet ./...")
		add("test", "go test ./...")
	}
	if has("Cargo.toml") {
		add("build", "cargo build")
		add("test", "cargo test")
	}
	if has("pyproject.toml") || has("setup.py") || has("pytest.ini") {
		if has("tests") || has("test") || has("pytest.ini") {
			run := ""
			if has("uv.lock") {
				run = "uv run "
			} else if has("poetry.lock") {
				run = "poetry run "
			}
			add("test", run+"pytest")
		}
	}
	if has("gradlew") {
		add("check", "./gradlew check")
	} else if has("pom.xml") {
		mvn := "mvn"
		if has("mvnw") {
			mvn = "./mvnw"
		}
		add("verify", mvn+" -q verify")
	}
	return s
}
