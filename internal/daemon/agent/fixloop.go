package agent

import (
	"errors"
	"fmt"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/notify"
	"github.com/watchfire-io/watchfire/internal/models"
)

// repair is a task about to get its agent back. It counts as busy, so that no
// other lane picks it up in between.
type repair struct {
	projectID  string
	taskNumber int
}

func (m *Manager) endRepair(key string) {
	m.mu.Lock()
	delete(m.repairing, key)
	m.mu.Unlock()
}

// startFixLocked starts an agent on a task whose work did not pass
// verification, in the slot described by opts. The branch, the worktree and
// the run stay what they were; only the prompt says what to repair. Must be
// called with m.mu held, with no agent in the slot; it releases the lock.
func (m *Manager) startFixLocked(key string, opts StartOptions, info models.RunningAgentInfo) {
	// A hand-started session is repaired by an agent that works by itself:
	// its person has left.
	if opts.Mode == ModeSession {
		opts.Mode = ModeTask
	}
	opts.ResumeSessionID, opts.ResumeTranscript, opts.ConversationID = "", "", ""
	info.Mode, info.TaskFinished = string(opts.Mode), false
	m.inTransit[key] = info
	m.chaining[key] = true
	m.chainProject[key] = opts.ProjectID
	m.repairing[key] = repair{opts.ProjectID, opts.TaskNumber}
	m.persistStateLocked()
	defer m.endRepair(key)
	bus := m.notifyBus
	m.mu.Unlock()

	// No other lane may pick the task up between "ready again" and the start.
	lane := m.laneLock(opts.ProjectID)
	lane.Lock()
	defer lane.Unlock()

	err := func() error {
		proj, err := config.LoadProject(opts.ProjectPath)
		if err != nil || proj == nil {
			return fmt.Errorf("load project: %v", err)
		}
		t, err := config.LoadTask(opts.ProjectPath, opts.TaskNumber)
		if err != nil || t == nil {
			return fmt.Errorf("load task: %v", err)
		}
		opts.TaskPrompt, opts.TaskSystemPrompt = ComposeTaskPrompts(opts.ProjectPath, proj, t)
		m.setChaining(key, false)
		_, err = m.StartAgent(opts)
		return err
	}()
	if err == nil || errors.Is(err, ErrShuttingDown) {
		return // when shutting down, the journal has the run
	}
	config.ProjectLogf(opts.ProjectID, "[verify] Could not start an agent to repair task #%04d: %v", opts.TaskNumber, err)
	m.mu.Lock()
	delete(m.inTransit, key)
	delete(m.chaining, key)
	delete(m.chainProject, key)
	m.persistStateLocked()
	m.mu.Unlock()
	emitTaskDoneFailure(bus, opts.ProjectID, opts.ProjectPath, opts.ProjectName, opts.TaskNumber, fmt.Sprintf("failed to start an agent to repair it: %v", err))
}

// VerifyThenFinish checks a task's work and then finishes it with action, for
// a person who chose to merge or publish it. It returns once the checks are
// queued; the task's verify_state tells how they go. When they fail, an agent
// repairs the work in a session of its own.
func (m *Manager) VerifyThenFinish(projectPath string, taskNumber int, action string, bus *notify.Bus) (*models.Task, error) {
	if IsVerifying(projectPath, taskNumber) {
		return nil, fmt.Errorf("the work of task #%04d is already being checked", taskNumber)
	}
	unlock := lockProject(projectPath)
	defer unlock()
	proj, err := config.LoadProject(projectPath)
	if err != nil || proj == nil {
		return nil, fmt.Errorf("load project: %v", err)
	}
	t, err := config.LoadTask(projectPath, taskNumber)
	if err != nil || t == nil {
		return nil, fmt.Errorf("task #%04d not found", taskNumber)
	}
	if t.FinishState == models.FinishStateFinished {
		return nil, fmt.Errorf("task #%04d was already finished (%s)", taskNumber, t.FinishedWith)
	}
	ws := config.WorkspaceOf(projectPath, t)
	if !branchExists(projectPath, ws.Branch) {
		return nil, fmt.Errorf("task #%04d has no branch left (it was deleted) — choose Discard to close it", taskNumber)
	}
	if t.Status != models.TaskStatusDone {
		t.MarkDone(true, "")
	}
	// The choice outlives this call: the work may go through repairs first.
	// Recording it must not turn a v10 task into a managed one, whose branch
	// would be looked up elsewhere.
	if models.ResolveFinishAction(proj, t) != action {
		t.Branch, t.WorktreePath = ws.Branch, ws.Path
		t.Finish = action
	}
	t.VerifyState, t.FinishState, t.FinishError = models.VerifyChecking, "", ""
	t.UpdatedAt = time.Now().UTC()
	if err := config.SaveTask(projectPath, t); err != nil {
		return nil, err
	}

	sessionID := NewSessionID()
	key := slotKey(proj.ProjectID, sessionID)
	m.mu.Lock()
	m.repairing[key] = repair{proj.ProjectID, taskNumber}
	m.mu.Unlock()
	m.monitors.Add(1)
	go func() {
		defer m.monitors.Done()
		defer m.endRepair(key)
		if HandleTaskDone(projectPath, taskNumber, ws.Path, bus).Outcome != TaskDoneFix {
			return
		}
		m.mu.Lock()
		if m.shuttingDown {
			m.mu.Unlock()
			return
		}
		opts := StartOptions{
			ProjectID: proj.ProjectID, ProjectName: proj.Name, ProjectPath: projectPath, ProjectColor: proj.Color,
			Mode: ModeTask, TaskNumber: taskNumber, TaskTitle: t.Title,
			SessionID: sessionID, Sandbox: projectSandbox(proj), RunStartedAt: time.Now().UTC(),
		}
		m.startFixLocked(key, opts, models.RunningAgentInfo{
			ProjectID: opts.ProjectID, ProjectName: opts.ProjectName, ProjectPath: projectPath,
			TaskNumber: taskNumber, TaskTitle: t.Title, SessionID: opts.SessionID,
			WorktreePath: ws.Path, Sandbox: opts.Sandbox, RunStartedAt: opts.RunStartedAt,
		})
	}()
	return t, nil
}

// SettleInterruptedChecks hands work whose verification was cut short by a
// crash back to the user, for the verifications no run was waiting on: those
// a person started. known holds the tasks recovery takes care of.
func SettleInterruptedChecks(projectPath string, known map[int]bool) {
	tasks, err := config.LoadActiveTasks(projectPath)
	if err != nil {
		return
	}
	for _, t := range tasks {
		if t.VerifyState != models.VerifyChecking {
			continue
		}
		cleanInterruptedChecks(projectPath, t)
		if known[t.TaskNumber] {
			continue
		}
		t.VerifyState, t.FinishState = "", models.FinishStatePending
		t.FinishError = "Watchfire stopped while the checks were running — finish it again to check it"
		t.UpdatedAt = time.Now().UTC()
		if err := config.SaveTask(projectPath, t); err != nil {
			config.ProjectLogf("", "[recovery] could not save task #%04d: %v", t.TaskNumber, err)
		}
	}
}

// cleanInterruptedChecks ends the check that a crashed daemon left running and
// drops what it wrote to the worktree. The work was all committed before the
// checks began, and whatever is uncommitted when they begin again would be
// committed as part of it. It has to run before anything else touches the
// worktree.
func cleanInterruptedChecks(projectPath string, t *models.Task) {
	r, err := config.LoadVerifyResult(projectPath, t.TaskNumber)
	if err != nil || r == nil || r.Status != models.CheckRunning {
		return
	}
	StopOrphan(models.RunningAgentInfo{PID: r.PID, ProcessStart: r.ProcessStart})
	ws := config.WorkspaceOf(projectPath, t)
	// A branch that has moved on is not as the checks left it: hands off.
	head, err := gitOutputErr(ws.Path, "rev-parse", ws.Branch, "HEAD")
	if config.FileExists(ws.Path) && err == nil && r.Commit != "" && head == r.Commit+"\n"+r.Commit {
		if left, _ := gitOutputErr(ws.Path, "status", "--porcelain"); left != "" {
			config.ProjectLogf("", "[recovery] Task #%04d: removing what the interrupted checks left behind:\n%s", t.TaskNumber, left)
		}
		_ = gitRun(ws.Path, "reset", "--hard", r.Commit)
		_ = gitRun(ws.Path, "clean", "-fd")
	}
	if err := config.RemoveVerifyResult(projectPath, t.TaskNumber); err != nil {
		config.ProjectLogf("", "[recovery] could not remove the check result of task #%04d: %v", t.TaskNumber, err)
	}
}
