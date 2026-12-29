package agent

import (
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/models"
)

// An agent working by itself can end its turn without finishing: it asks a
// question in plain text, or a server error cuts it short. Nobody is there to
// answer, so the run would wait forever. Agents that report their state
// (state.go) are told to go on, and after two reminders the task is given up
// so that the run can go on without it.

var (
	stallPoll = 15 * time.Second
	// stallWait is how long an ended turn may last before the reminder.
	stallWait = 2 * time.Minute
	// stallTyped holds reminders back while a person is using the terminal.
	stallTyped = 10 * time.Minute
	// stallEnterDelay separates the text from Enter: sent together, the
	// agent takes both for a paste and submits nothing.
	stallEnterDelay = 400 * time.Millisecond
)

const (
	maxReminders = 2
	stallMessage = "Watchfire is still waiting for this work to be finished: nobody is reading this terminal. " +
		"If the work is complete, do the last steps of your instructions now, so that Watchfire can tell. " +
		"If it is not, carry on. If you cannot finish it without a person, say so the way your instructions " +
		"describe for work that failed, with your question as the reason."
	stallReason = "The agent stopped without finishing this task, and did not go on when reminded."
)

// unattended reports whether a mode has an end the agent must signal.
func unattended(mode Mode) bool {
	return automated(mode) || mode == ModeGenerateDefinition || mode == ModeGenerateTasks || mode == ModeRetrofitDefinition
}

// stalledSince reports how long the agent has been waiting for a message
// that will not come; zero when it is not.
func (p *Process) stalledSince() (waiting time.Duration, why string) {
	p.issueMu.RLock()
	defer p.issueMu.RUnlock()
	s := &p.state
	if s.activity != ActivityWaiting || s.background || p.issue != nil {
		return 0, ""
	}
	if !s.lastTyped.IsZero() && time.Since(s.lastTyped) < stallTyped {
		return 0, ""
	}
	return time.Since(s.since), s.lastError
}

func (m *Manager) watchStall(key string, proc *Process) {
	ticker := time.NewTicker(stallPoll)
	defer ticker.Stop()
	reminders := 0
	for {
		select {
		case <-proc.Done():
			return
		case <-ticker.C:
		}
		waiting, why := proc.stalledSince()
		if waiting < stallWait {
			continue
		}
		if reminders < maxReminders {
			reminders++
			proc.logf("The agent stopped before finishing — reminder %d of %d", reminders, maxReminders)
			if err := proc.write([]byte(stallMessage)); err != nil {
				return
			}
			time.Sleep(stallEnterDelay)
			_ = proc.write([]byte{'\r'})
			// Counted from now, also if the reminder is not taken in.
			proc.restartWait()
			continue
		}
		m.giveUpStalled(key, proc, why)
		return
	}
}

func (p *Process) restartWait() {
	p.issueMu.Lock()
	defer p.issueMu.Unlock()
	if p.state.activity == ActivityWaiting {
		p.state.since = time.Now()
	}
}

// giveUpStalled marks the task failed, which ends the agent and lets a run
// go on. An agent without a task of its own is left for the user.
func (m *Manager) giveUpStalled(key string, proc *Process, why string) {
	reason := stallReason
	if why != "" {
		reason += " Its last error: " + why
	}
	m.mu.Lock()
	ag, ok := m.agents[key]
	if !ok || ag.Process != proc || ag.userStopped || m.shuttingDown {
		m.mu.Unlock()
		return
	}
	hasTask := ag.taskGuard != nil && ag.TaskNumber > 0
	projectID, projectPath, taskNumber := ag.ProjectID, ag.ProjectPath, ag.TaskNumber
	m.mu.Unlock()

	if hasTask {
		t, err := config.LoadTask(projectPath, taskNumber)
		if err == nil && t != nil && t.Status == models.TaskStatusDone {
			return
		}
		if err == nil && t != nil {
			failed := false
			t.Status, t.Success, t.FailureReason = models.TaskStatusDone, &failed, reason
			// Parked like work that failed its checks: whatever is on the
			// branch is unfinished and must not be merged.
			t.VerifyState, t.FinishState, t.FinishError = models.VerifyFailed, models.FinishStatePending, reason
			t.UpdatedAt = time.Now().UTC()
			m.setGuardVerifyState(key, proc, models.VerifyFailed)
			if err = config.SaveTask(projectPath, t); err == nil {
				config.ProjectLogf(projectID, "[agent] Task #%04d given up: %s", taskNumber, reason)
				return
			}
		}
		m.setGuardVerifyState(key, proc, "")
		proc.logf("Could not give up task #%04d: %v", taskNumber, err)
	}
	proc.issueMu.Lock()
	defer proc.issueMu.Unlock()
	proc.reportIssueLocked(&AgentIssue{Type: AgentIssueInputRequired, DetectedAt: time.Now(), Message: reason, Prompt: reason})
}

// setGuardVerifyState changes the state RestoreTaskBookkeeping holds the task
// file to: here it is Watchfire that changes the file, not the agent.
func (m *Manager) setGuardVerifyState(key string, proc *Process, state string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ag, ok := m.agents[key]; ok && ag.Process == proc && ag.taskGuard != nil {
		guard := *ag.taskGuard
		guard.VerifyState = state
		ag.taskGuard = &guard
	}
}

// SetStallTimings shortens the waits for tests; it returns the undo.
func SetStallTimings(poll, wait time.Duration) (restore func()) {
	oldPoll, oldWait := stallPoll, stallWait
	stallPoll, stallWait = poll, wait
	return func() { stallPoll, stallWait = oldPoll, oldWait }
}
