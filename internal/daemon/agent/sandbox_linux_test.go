//go:build linux

package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/watchfire-io/watchfire/internal/daemon/agent/backend"
)

// The Landlock sandbox starts the daemon's own binary again as a helper. In a
// test that binary is the test, so it has to play the helper too.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "--sandbox-exec" {
		RunLandlockHelper(os.Args[2:])
		return
	}
	os.Exit(m.Run())
}

// TestLinuxSandbox runs real commands inside each sandbox. In CI
// WATCHFIRE_REQUIRE_SANDBOX makes a missing sandbox a failure, so that the
// test cannot pass by testing nothing.
func TestLinuxSandbox(t *testing.T) {
	for _, kind := range []string{SandboxLandlock, SandboxBwrap} {
		t.Run(kind, func(t *testing.T) {
			if why := sandboxMissing(kind); why != "" {
				if strings.Contains(os.Getenv("WATCHFIRE_REQUIRE_SANDBOX"), kind) {
					t.Fatal(why)
				}
				t.Skip(why)
			}
			testLinuxSandbox(t, kind)
		})
	}
}

func sandboxMissing(kind string) string {
	if kind == SandboxLandlock {
		if !landlockAvailable() {
			return "this kernel has no Landlock"
		}
		return ""
	}
	path, err := exec.LookPath("bwrap")
	if err != nil {
		return "bwrap is not installed"
	}
	if out, err := exec.Command(path, "--ro-bind", "/", "/", "true").CombinedOutput(); err != nil {
		return "bwrap cannot run here: " + string(out)
	}
	return ""
}

func testLinuxSandbox(t *testing.T, kind string) {
	// Not under /tmp, which every sandbox leaves writable.
	base, err := os.MkdirTemp("/var/tmp", "wf-sandbox-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	home, project := filepath.Join(base, "home"), filepath.Join(base, "home", "work", "repo")
	for path, content := range map[string]string{
		project + "/README.md":       "hello",
		home + "/.ssh/id_ed25519":    "private",
		home + "/.aws/credentials":   "private",
		home + "/.netrc":             "private",
		home + "/notes.txt":          "notes",
		home + "/.agent/config.json": "{}",
		home + "/.agent.json":        "{}",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	extras := backend.SandboxExtras{WritableSubpaths: []string{"~/.agent"}, WritableLiterals: []string{"~/.agent.json"}}

	run := func(script string) (string, error) {
		cmd, tmp, err := SpawnSandboxedWith(kind, home, project, extras, "sh", "-c", script)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Remove(tmp) }()
		cmd.Env = setEnv(cmd.Env, "HOME", home)
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}

	for name, script := range map[string]string{
		"read the project":       `[ "$(cat README.md)" = hello ]`,
		"write the project":      `echo x > new.txt && cat new.txt`,
		"write to /dev/null":     `echo x > /dev/null`,
		"write to /tmp":          `echo x > /tmp/wf-sandbox-$$ && rm /tmp/wf-sandbox-$$`,
		"write the agent's dir":  `echo x > ~/.agent/state`,
		"write the agent's file": `echo x > ~/.agent.json`,
		"read other files":       `cat ~/notes.txt`,
		"run programs":           `ls / >/dev/null`,
		"move between folders":   `mkdir -p a b && echo x > a/f && mv a/f b/f && cat b/f`,
		"rename between folders": `mkdir -p a b && echo x > a/g && perl -e 'rename("a/g", "b/g") or die $!'`,
		"list home":              `ls -a ~ >/dev/null`,
		"commit":                 `git init -q . && git add -A && git -c user.name=a -c user.email=a@b.c commit -qm one`,
	} {
		if out, err := run(script); err != nil {
			t.Errorf("must be able to %s: %v: %s", name, err, out)
		}
	}
	for name, script := range map[string]string{
		"write elsewhere in home": `echo x > ~/notes.txt`,
		"create files in home":    `echo x > ~/other.txt`,
		"write /etc":              `echo x > /etc/wf-sandbox`,
		"read ssh keys":           `cat ~/.ssh/id_ed25519`,
		"read cloud credentials":  `cat ~/.aws/credentials`,
		"read .netrc":             `grep private ~/.netrc`,
	} {
		if out, err := run(script); err == nil {
			t.Errorf("must not be able to %s: %s", name, out)
		}
	}
	// Whether the write fails or lands in an empty stand-in, the key stays.
	_, _ = run(`echo x > ~/.ssh/id_ed25519`)
	if b, _ := os.ReadFile(home + "/.ssh/id_ed25519"); string(b) != "private" {
		t.Errorf("the ssh key was changed to %q", b)
	}
	// Paths that did not exist must not have been created as directories.
	if _, err := os.Stat(home + "/.npmrc"); err == nil {
		t.Error("starting the sandbox created ~/.npmrc")
	}
}
