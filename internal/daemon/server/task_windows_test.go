package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemonclient"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

// The agent of the test, installed like an npm program: a .cmd script that
// starts a Node.js one. It works only if it gets its prompt in full.
const windowsAgent = `
const fs = require('fs'), path = require('path'), { execSync } = require('child_process')
const args = process.argv.slice(2)
const system = fs.readFileSync(args[args.indexOf('--append-system-prompt-file') + 1], 'utf8')
if (!process.stdout.isTTY || !system.includes('\n')) { console.log('no terminal or no prompt'); process.exit(1) }
const n = process.env.WATCHFIRE_TASK_NUMBER.padStart(4, '0')
fs.writeFileSync('task.txt', 'done\n')
execSync('git add -A && git commit -q -m work')
const file = path.join(process.env.WATCHFIRE_PROJECT_ROOT, '.watchfire', 'tasks', n + '.yaml')
fs.writeFileSync(file, fs.readFileSync(file, 'utf8').replace('status: ready', 'status: done') + '\nsuccess: true\n')
setInterval(() => {}, 1000)
`

// A whole task on Windows: started, worked on, checked, merged, cleaned up.
func TestWindowsTaskFromStartToMerge(t *testing.T) {
	// Not t.TempDir: this process keeps the project's log open, and Windows
	// does not delete open files.
	home, err := os.MkdirTemp("", "watchfire-task")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("USERPROFILE", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "wf")
		t.Setenv("GIT_"+who+"_EMAIL", "wf@example.com")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	shim := filepath.Join(home, "claude.cmd")
	must(os.WriteFile(shim, []byte("@ECHO off\r\n\"%_prog%\"  \"%dp0%\\agent.js\" %*\r\n"), 0o600))
	must(os.WriteFile(filepath.Join(home, "agent.js"), []byte(windowsAgent), 0o600))
	must(config.EnsureGlobalDir())
	settings := models.NewSettings()
	settings.Agents = map[string]*models.AgentConfig{"claude-code": {Path: shim}}
	settings.Defaults.DefaultAgent = "claude-code"
	settings.Defaults.Notifications.Enabled = false
	settings.Updates.CheckOnStartup = false
	must(config.SaveSettings(settings))

	dir := filepath.Join(home, "repo")
	must(os.MkdirAll(dir, 0o755))
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	must(os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o600))
	git("add", "-A")
	git("commit", "-q", "-m", "init")

	srv, err := New(0)
	must(err)
	go func() { _ = srv.Serve() }()
	t.Cleanup(srv.Stop)
	info := models.NewDaemonInfo("127.0.0.1", srv.Port(), os.Getpid())
	info.Token = srv.Token()
	conn, err := daemonclient.Dial(info)
	must(err)
	t.Cleanup(func() { _ = conn.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	projects, tasks := pb.NewProjectServiceClient(conn), pb.NewTaskServiceClient(conn)
	p, err := projects.CreateProject(ctx, &pb.CreateProjectRequest{Path: dir, Name: "demo", AutoMerge: true, AutoDeleteBranch: true})
	must(err)
	none := "none"
	_, err = projects.UpdateProject(ctx, &pb.UpdateProjectRequest{ProjectId: p.ProjectId, Sandbox: &none})
	must(err)
	proj, err := config.LoadProject(dir)
	must(err)
	proj.Checks = []models.Check{{Name: "work is there", Command: `node -e "process.exit(require('fs').existsSync('task.txt') ? 0 : 1)"`}}
	must(config.SaveProject(dir, proj))
	task, err := tasks.CreateTask(ctx, &pb.CreateTaskRequest{ProjectId: p.ProjectId, Title: "Do it", Prompt: "line one\nline two", Status: "ready"})
	must(err)
	agents := pb.NewAgentServiceClient(conn)
	_, err = agents.StartAgent(ctx, &pb.StartAgentRequest{ProjectId: p.ProjectId, Mode: "task", TaskNumber: task.TaskNumber})
	must(err)

	worktree := filepath.Join(dir, ".watchfire", "worktrees", "0001")
	for {
		_, merged := os.Stat(filepath.Join(dir, "task.txt"))
		_, kept := os.Stat(worktree)
		if merged == nil && os.IsNotExist(kept) {
			break
		}
		if ctx.Err() != nil {
			got, _ := config.LoadTask(dir, 1)
			sb, _ := agents.GetScrollback(context.Background(), &pb.ScrollbackRequest{ProjectId: p.ProjectId, Limit: 100})
			t.Fatalf("not merged or not cleaned up; task: %+v\nterminal:\n%s", got, strings.Join(sb.GetLines(), "\n"))
		}
		time.Sleep(200 * time.Millisecond)
	}
	if subject := git("log", "-1", "--format=%s"); subject != "Merge watchfire/0001" {
		t.Errorf("last commit = %q", subject)
	}
}
