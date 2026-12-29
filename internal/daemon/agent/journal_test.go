//go:build !windows

package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/models"
)

// limitedAgent reports a usage limit on its first start and does the task on
// the second, like a run that crosses a limit reset.
const limitedAgent = `#!/bin/bash
echo x >> "$HOME/starts"
if [ "$(wc -l < "$HOME/starts" | tr -d ' ')" = 1 ]; then
  echo "You've hit your limit"
  exec sleep 60
fi
f="$WATCHFIRE_PROJECT_ROOT/.watchfire/tasks/0001.yaml"
sed -i.bak 's/^status: ready/status: done/' "$f"
exec sleep 60
`

func setupManagerProject(t *testing.T, script string) (dir string, opts StartOptions) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, k := range []string{"GIT_AUTHOR", "GIT_COMMITTER"} {
		t.Setenv(k+"_NAME", "wf")
		t.Setenv(k+"_EMAIL", "wf@example.com")
	}
	bin := filepath.Join(home, "agent.sh")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := config.EnsureGlobalDir(); err != nil {
		t.Fatal(err)
	}
	settings := models.NewSettings()
	settings.Agents = map[string]*models.AgentConfig{"claude-code": {Path: bin}}
	settings.Defaults.DefaultAgent = "claude-code"
	settings.Defaults.Notifications.Enabled = false
	if err := config.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(home, "repo")
	if err := os.MkdirAll(filepath.Join(dir, ".watchfire", "tasks"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	task := models.NewTask("abcd1234", 1, "one", "do it")
	task.Status = models.TaskStatusReady
	if err := config.SaveTask(dir, task); err != nil {
		t.Fatal(err)
	}
	return dir, StartOptions{ProjectID: "p-1", ProjectName: "p", ProjectPath: dir, TaskNumber: 1, TaskTitle: "one", TaskPrompt: "go", Sandbox: SandboxNone}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestAutomatedRunsContinueAfterRateLimit(t *testing.T) {
	poll, retry := rateLimitPoll, rateLimitRetry
	rateLimitPoll, rateLimitRetry = 50*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { rateLimitPoll, rateLimitRetry = poll, retry })

	for _, mode := range []Mode{ModeTask, ModeStartAll} {
		t.Run(string(mode), func(t *testing.T) {
			dir, opts := setupManagerProject(t, limitedAgent)
			opts.Mode = mode
			m := NewManager()
			t.Cleanup(m.StopAll)
			m.SetNextTaskFn(func(_, _ string, mode Mode, _ WildfirePhase, _, _ int) (*StartOptions, error) {
				if mode != ModeStartAll || taskIsDone(dir, 1) {
					return nil, nil
				}
				o := opts
				return &o, nil
			})
			if _, err := m.StartAgent(opts); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the task to be done on the second start", func() bool { return taskIsDone(dir, 1) })
			eventually(t, "the run to end", func() bool { return m.ActiveCount() == 0 })
			starts, _ := os.ReadFile(filepath.Join(filepath.Dir(dir), "starts"))
			if n := strings.Count(string(starts), "x"); n != 2 {
				t.Errorf("agent started %d times, want 2", n)
			}
		})
	}
}

func TestStoppedRunIsNotRestartedByRateLimit(t *testing.T) {
	_, opts := setupManagerProject(t, limitedAgent)
	opts.Mode = ModeTask
	m := NewManager()
	t.Cleanup(m.StopAll)
	ag, err := m.StartAgent(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.StopAgentByUser("p-1"); err != nil {
		t.Fatal(err)
	}
	m.resumeAfterRateLimit("p-1", ag.Process)
	time.Sleep(300 * time.Millisecond)
	if n := m.ActiveCount(); n != 0 {
		t.Errorf("%d agents running after the user stopped the run", n)
	}
}

func TestStopAllWaitsForTheMergeAndJournalsIt(t *testing.T) {
	_, opts := setupManagerProject(t, "#!/bin/bash\nexec sleep 60\n")
	opts.Mode = ModeStartAll
	m := NewManager()
	merging, merged := make(chan struct{}), false
	task, err := config.LoadTask(opts.ProjectPath, 1)
	if err != nil {
		t.Fatal(err)
	}
	m.SetOnTaskDoneFn(func(string, int, string) TaskDoneResult {
		close(merging)
		time.Sleep(700 * time.Millisecond)
		merged = true
		task.Status = models.TaskStatusDone
		_ = config.SaveTask(opts.ProjectPath, task)
		return TaskDoneResult{Outcome: TaskDoneOK}
	})
	if _, stepErr := m.StartAgent(opts); stepErr != nil {
		t.Fatal(stepErr)
	}
	go func() { _ = m.StopAgentForTask("p-1", 1) }()
	<-merging
	m.StopAll()
	if !merged {
		t.Error("StopAll returned while the merge was running")
	}
	st, err := config.LoadAgentState()
	if err != nil || len(st.Agents) != 1 {
		t.Fatalf("journal = %+v (%v), want the interrupted run", st, err)
	}
	if got := st.Agents[0]; !got.TaskFinished || got.Mode != string(ModeStartAll) || got.PID != 0 {
		t.Errorf("journal entry = %+v, want a finished task, the run's mode and no pid", got)
	}
	if _, err := m.StartAgent(opts); err == nil {
		t.Error("an agent could be started after StopAll")
	}
}

func TestResizeWhileOutputArrives(t *testing.T) {
	proc, err := NewProcess(ProcessOptions{ProjectID: "p", Cmd: exec.Command("bash", "-c", "for i in $(seq 1 4000); do echo \"line $i\"; done; sleep 30"), Rows: 10, Cols: 20})
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Stop()
	var wg sync.WaitGroup
	for g := 0; g < 3; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 150; i++ {
				_ = proc.Resize(5+i%60, 20+i%150)
				_ = proc.SnapshotScreen()
			}
		}()
	}
	wg.Wait()
	if err := proc.Resize(0, 80); err == nil {
		t.Error("a zero-row resize was accepted")
	}
}
