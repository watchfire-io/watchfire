package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/models"
)

// Running the project's app on a task's work (v12), so the user can try it
// before or after it lands.

// AppState is a snapshot of one app the user started.
type AppState struct {
	State     string // "" | running | stopped | failed
	Command   string
	Dir       string
	URL       string
	Output    string
	ExitCode  int
	StartedAt time.Time
}

type runningApp struct {
	mu      sync.Mutex
	state   AppState
	port    int
	out     *tailBuffer
	cmd     *exec.Cmd
	stopped bool
	done    chan struct{}
}

func (a *runningApp) Write(p []byte) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.out.Write(p)
}

// appURL finds the address a dev server prints.
var appURL = regexp.MustCompile(`https?://(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1?\]):\d+[^\s"'<>)\]]*`)

func (a *runningApp) snapshot() AppState {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.state
	s.Output = a.out.String()
	if s.State != "running" {
		return s
	}
	if u := appURL.FindString(s.Output); u != "" {
		s.URL = strings.NewReplacer("0.0.0.0", "localhost", "[::]", "localhost").Replace(strings.TrimRight(u, ".,"))
	} else if answers(a.port) {
		s.URL = fmt.Sprintf("http://localhost:%d", a.port)
	}
	return s
}

// answers reports whether something speaks HTTP on the local port.
func answers(port int) bool {
	client := http.Client{Timeout: 300 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, fmt.Sprintf("http://localhost:%d/", port), http.NoBody)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return true
}

// stop ends the app and everything it started.
func (a *runningApp) stop() {
	a.mu.Lock()
	a.stopped = true
	a.mu.Unlock()
	select {
	case <-a.done:
		return
	default:
	}
	killGroup(a.cmd)
	<-a.done
}

var (
	appsMu sync.Mutex
	apps   = map[string]*runningApp{}
)

// AppWorkspace returns where the task's app would run: its worktree while
// that exists, else the project checkout when the work was merged into it.
func AppWorkspace(projectPath string, t *models.Task) (config.Workspace, error) {
	ws := config.WorkspaceOf(projectPath, t)
	if config.FileExists(ws.Path) {
		return ws, nil
	}
	if t.UndoneCommit == "" && MergeCommit(projectPath, t) != "" {
		ws.Path = projectPath
		return ws, nil
	}
	return ws, errors.New("the work is not checked out anywhere: its worktree is gone and it is not on the current branch")
}

// StartApp runs the project's run command on the task's work. The PORT it
// gets is free, so that it does not clash with the user's own copy.
func StartApp(projectPath string, proj *models.Project, t *models.Task) (AppState, error) {
	if proj.RunCommand == "" {
		return AppState{}, errors.New("the project has no run command: set one in Settings, or with `watchfire checks set --run`")
	}
	ws, err := AppWorkspace(projectPath, t)
	if err != nil {
		return AppState{}, err
	}
	port, err := freePort()
	if err != nil {
		return AppState{}, err
	}
	key := verifyKey(projectPath, t.TaskNumber)

	appsMu.Lock()
	defer appsMu.Unlock()
	if a := apps[key]; a != nil {
		if s := a.snapshot(); s.State == "running" {
			return s, nil
		}
	}
	a := &runningApp{
		port: port, out: &tailBuffer{max: maxCheckOutput}, done: make(chan struct{}),
		state: AppState{State: "running", Command: proj.RunCommand, Dir: ws.Path, StartedAt: time.Now().UTC()},
	}
	shell, args := shellCommand(proj.RunCommand)
	cmd, cleanup, err := workspaceCommand{
		projectPath: projectPath, proj: proj, ws: ws, taskNumber: t.TaskNumber, interactive: true,
		path: shell, args: args, env: []string{"PORT=" + strconv.Itoa(port)},
	}.command(a)
	if err != nil {
		return AppState{}, err
	}
	a.cmd = cmd
	if err := cmd.Start(); err != nil {
		cleanup()
		return AppState{}, err
	}
	apps[key] = a
	go func() {
		err := cmd.Wait()
		killGroup(cmd)
		cleanup()
		a.mu.Lock()
		a.state.State = "stopped"
		var exit *exec.ExitError
		if errors.As(err, &exit) && !a.stopped {
			a.state.State, a.state.ExitCode = "failed", exit.ExitCode()
		}
		a.mu.Unlock()
		close(a.done)
	}()
	return a.snapshot(), nil
}

// GetApp returns the state of the task's app.
func GetApp(projectPath string, taskNumber int) AppState {
	appsMu.Lock()
	a := apps[verifyKey(projectPath, taskNumber)]
	appsMu.Unlock()
	if a == nil {
		return AppState{}
	}
	return a.snapshot()
}

// StopApp ends the task's app, if it runs.
func StopApp(projectPath string, taskNumber int) AppState {
	appsMu.Lock()
	a := apps[verifyKey(projectPath, taskNumber)]
	appsMu.Unlock()
	if a == nil {
		return AppState{}
	}
	a.stop()
	return a.snapshot()
}

// stopApps ends every app, for shutdown.
func stopApps() {
	appsMu.Lock()
	list := make([]*runningApp, 0, len(apps))
	for _, a := range apps {
		list = append(list, a)
	}
	appsMu.Unlock()
	for _, a := range list {
		a.stop()
	}
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port, nil
}
