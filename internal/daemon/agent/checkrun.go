package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent/backend"
	"github.com/watchfire-io/watchfire/internal/models"
)

const (
	// maxCheckOutput is how much of a command's output is kept: its end,
	// where test runners and compilers put the verdict.
	maxCheckOutput = 64 * 1024
	reviewTimeout  = 15 * time.Minute
)

// tailBuffer is an io.Writer that keeps the last max bytes.
type tailBuffer struct {
	max     int
	data    []byte
	dropped bool
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	if len(b.data) > 2*b.max { // trim rarely, not on every write
		b.trim()
	}
	return len(p), nil
}

func (b *tailBuffer) trim() {
	if len(b.data) > b.max {
		b.data = append([]byte(nil), b.data[len(b.data)-b.max:]...)
		b.dropped = true
	}
}

func (b *tailBuffer) String() string {
	b.trim()
	s := strings.ToValidUTF8(strings.ReplaceAll(stripAnsi(string(b.data)), "\r\n", "\n"), "?")
	if b.dropped {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
		s = "[earlier output omitted]\n" + s
	}
	return strings.TrimSpace(s)
}

var errCheckTimeout = errors.New("timed out")

// workspaceCommand describes a command to run in a task's worktree, under the
// same sandbox as the project's agents: checks execute code an agent wrote.
type workspaceCommand struct {
	projectPath string
	proj        *models.Project
	ws          config.Workspace
	taskNumber  int
	extras      backend.SandboxExtras
	env         []string // replaces the sandbox environment's variables of the same name
	path        string
	args        []string
	timeout     time.Duration
	interactive bool // a person uses it: do not claim to be CI
	started     func(pid int)
}

// shellCommand returns how to run a command line on this system.
func shellCommand(line string) (path string, args []string) {
	if runtime.GOOS == "windows" {
		return "cmd", []string{"/C", line}
	}
	return "/bin/sh", []string{"-c", line}
}

// command builds the command, writing to out. cleanup removes what it needed
// once it has ended.
func (w workspaceCommand) command(out io.Writer) (cmd *exec.Cmd, cleanup func(), err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil, err
	}
	if !config.IsInside(w.projectPath, w.ws.Path) {
		w.extras.WritableSubpaths = append(append([]string(nil), w.extras.WritableSubpaths...), w.ws.Path)
	}
	cmd, tmp, err := SpawnSandboxedWith(projectSandbox(w.proj), home, w.projectPath, w.extras, w.path, w.args...)
	if err != nil {
		return nil, nil, err
	}
	cleanup = func() {
		if tmp != "" {
			_ = os.Remove(tmp)
		}
	}
	cmd.Dir = w.ws.Path
	cmd.Env = mergeBackendEnv(cmd.Env, w.env)
	if !w.interactive {
		cmd.Env = setEnv(cmd.Env, "CI", "1")
	}
	for _, kv := range [][2]string{
		{"NO_COLOR", "1"}, {"TERM", "dumb"},
		{"WATCHFIRE_PROJECT_ROOT", w.projectPath}, {"WATCHFIRE_WORKTREE", w.ws.Path},
		{"WATCHFIRE_BRANCH", w.ws.Branch}, {"WATCHFIRE_TASK_NUMBER", strconv.Itoa(w.taskNumber)},
	} {
		cmd.Env = setEnv(cmd.Env, kv[0], kv[1])
	}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 5 * time.Second // a leftover child holding the pipe must not block us
	ownGroup(cmd)
	return cmd, cleanup, nil
}

// run executes the command and returns the tail of its output. Canceling ctx
// or running out of time ends the command and everything it started.
func (w workspaceCommand) run(ctx context.Context) (string, error) {
	out := &tailBuffer{max: maxCheckOutput}
	cmd, cleanup, err := w.command(out)
	if err != nil {
		return "", err
	}
	defer cleanup()
	if stepErr := ctx.Err(); stepErr != nil {
		return "", stepErr
	}
	if stepErr := cmd.Start(); stepErr != nil {
		return "", stepErr
	}
	if w.started != nil {
		w.started(cmd.Process.Pid)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(w.timeout)
	defer timer.Stop()
	select {
	case err = <-done:
		killGroup(cmd) // servers and watchers a check left behind
		if errors.Is(err, exec.ErrWaitDelay) {
			err = nil // the command itself succeeded
		}
	case <-ctx.Done():
		killGroup(cmd)
		<-done
		err = ctx.Err()
	case <-timer.C:
		killGroup(cmd)
		<-done
		err = errCheckTimeout
	}
	return out.String(), err
}

// runCheck runs one of the project's checks.
func runCheck(ctx context.Context, projectPath string, proj *models.Project, ws config.Workspace, taskNumber int, c models.Check, onStart func(pid int)) models.CheckResult {
	shell, args := shellCommand(c.Command)
	res := models.CheckResult{Name: c.Name, Command: c.Command, Status: models.CheckPassed}
	started := time.Now()
	out, err := workspaceCommand{
		projectPath: projectPath, proj: proj, ws: ws, taskNumber: taskNumber,
		path: shell, args: args, timeout: proj.Timeout(), started: onStart,
	}.run(ctx)
	res.DurationMs = time.Since(started).Milliseconds()
	res.Output = out
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.Is(err, errCheckTimeout):
		res.Status = models.CheckTimedOut
		res.Output = strings.TrimSpace(out + fmt.Sprintf("\n[stopped after %s]", proj.Timeout()))
	case errors.As(err, &exit):
		res.Status, res.ExitCode = models.CheckFailed, exit.ExitCode()
	default:
		res.Status, res.ExitCode = models.CheckFailed, -1
		res.Output = strings.TrimSpace(out + "\n" + err.Error())
	}
	return res
}

// projectSandbox is the sandbox the project's checks and reviewer run in.
func projectSandbox(proj *models.Project) string {
	global := ""
	if settings, err := config.LoadSettings(); err == nil && settings != nil {
		global = settings.Defaults.DefaultSandbox
	}
	project := ""
	if proj != nil {
		project = proj.Sandbox
	}
	return models.ResolveSandbox("", project, global)
}

const reviewPrompt = `You are reviewing another agent's work before it is merged. You are in the worktree that holds it.

Task #%04d: %s

%s
%s
The change to review is: git diff %s %s

Read the diff and whatever surrounding code you need. Judge whether it does what the task asks, meets the acceptance criteria, and is free of bugs that would matter to a user. The project's automated checks have already passed. Do not ask for style changes, extra features or refactoring.

You are only reviewing: do not edit files, do not commit, and do not touch the task file.

Write the problems that must be fixed, each with its file and line and what goes wrong. Then end with exactly one of these lines:
VERDICT: PASS
VERDICT: FAIL`

// runReview has the project's reviewer judge the diff. A reviewer that cannot
// give a verdict (not installed, out of quota, no answer) is recorded as an
// error and does not hold the work back.
func runReview(ctx context.Context, projectPath string, proj *models.Project, t *models.Task, ws config.Workspace, base, tip string, onStart func(pid int)) *models.ReviewResult {
	started := time.Now()
	res := &models.ReviewResult{Agent: proj.Reviewer}
	text, err := reviewerOutput(ctx, projectPath, proj, t, ws, base, tip, onStart)
	res.DurationMs = time.Since(started).Milliseconds()
	res.Text = text
	if err != nil {
		res.Error = err.Error()
		return res
	}
	verdict, body, ok := parseVerdict(text)
	if !ok {
		res.Error = "the reviewer gave no verdict"
		return res
	}
	res.Text, res.Status = body, models.CheckFailed
	if verdict {
		res.Status = models.CheckPassed
	}
	return res
}

func reviewerOutput(ctx context.Context, projectPath string, proj *models.Project, t *models.Task, ws config.Workspace, base, tip string, onStart func(pid int)) (string, error) {
	be, ok := backend.Get(proj.Reviewer)
	if !ok {
		return "", fmt.Errorf("unknown agent %q", proj.Reviewer)
	}
	settings, _ := config.LoadSettings()
	path, err := be.ResolveExecutable(settings)
	if err != nil {
		return "", err
	}
	criteria := ""
	if t.AcceptanceCriteria != "" {
		criteria = "Acceptance criteria:\n" + t.AcceptanceCriteria + "\n"
	}
	session := fmt.Sprintf("%s:review:%04d-%s", slugify(proj.Name, 30), t.TaskNumber, uuid.NewString()[:8])
	system := "You are a careful code reviewer."
	if stepErr := installSystemPrompt(be, ws.Path, session, system); stepErr != nil {
		return "", stepErr
	}
	defer cleanupSessionHome(proj.ProjectID, be.Name(), session)
	built, err := be.BuildCommand(backend.CommandOpts{
		WorkDir: ws.Path, SessionName: session, SystemPrompt: system,
		InitialPrompt: fmt.Sprintf(reviewPrompt, t.TaskNumber, t.Title, t.Prompt, criteria, base, tip),
		ExtraArgs:     backend.OneShotArgs(be.Name()),
	})
	if err != nil {
		return "", err
	}
	return workspaceCommand{
		projectPath: projectPath, proj: proj, ws: ws, taskNumber: t.TaskNumber,
		extras: be.SandboxExtras(), env: built.Env, path: path, args: built.Args, timeout: reviewTimeout, started: onStart,
	}.run(ctx)
}

// parseVerdict finds the reviewer's last verdict line and returns the text
// before it.
func parseVerdict(out string) (pass bool, body string, ok bool) {
	lines := strings.Split(out, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		switch strings.ToUpper(strings.Trim(strings.TrimSpace(lines[i]), "*`_ ")) {
		case "VERDICT: PASS":
			return true, strings.TrimSpace(strings.Join(lines[:i], "\n")), true
		case "VERDICT: FAIL":
			return false, strings.TrimSpace(strings.Join(lines[:i], "\n")), true
		}
	}
	return false, out, false
}
