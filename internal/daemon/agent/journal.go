package agent

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"sync"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/notify"
	"github.com/watchfire-io/watchfire/internal/models"
)

// The run journal (v12): ~/.watchfire/agents.yaml always describes the agents
// this daemon is running, well enough for the next daemon to finish what they
// completed and start again what they did not. It is written when an agent
// starts or ends and once a minute in between. See server/recovery.go for the
// reading side.

// ErrSlotTaken is returned for a run that is not resumed because the user has
// started something else in its place.
var ErrSlotTaken = errors.New("something else was started in its place")

// ErrShuttingDown is returned for a start requested while the daemon stops.
var ErrShuttingDown = errors.New("the Watchfire daemon is shutting down")

// shutdownFinishTimeout bounds how long StopAll waits for merges and pull
// requests in progress. What does not finish in time is in the journal and is
// finished by the next daemon.
const shutdownFinishTimeout = 20 * time.Second

// journalEntryLocked describes a running agent. Must hold m.mu.
func journalEntryLocked(a *RunningAgent) models.RunningAgentInfo {
	return models.RunningAgentInfo{
		ProjectID:    a.ProjectID,
		ProjectName:  a.ProjectName,
		ProjectPath:  a.ProjectPath,
		Mode:         string(a.Mode),
		TaskNumber:   a.TaskNumber,
		TaskTitle:    a.TaskTitle,
		SessionID:    a.SessionID,
		Slot:         a.Slot,
		WorktreePath: a.WorktreePath,
		Sandbox:      a.Sandbox,
		RunStartedAt: a.RunStartedAt,
		PID:          a.pid,
		ProcessStart: a.procStart,
		TaskFinished: a.taskFinished,
		Stopped:      a.userStopped,
		Resumes:      a.resumes,
	}
}

// writeJournalLocked saves the journal. While the daemon shuts down only
// StopAll writes it: agents leaving one by one must not erase the record of
// what was running. Must hold m.mu.
func (m *Manager) writeJournalLocked() {
	if m.shuttingDown {
		return
	}
	state := models.NewAgentState()
	state.UpdatedAt = time.Now().UTC()
	for _, a := range m.agents {
		state.Agents = append(state.Agents, journalEntryLocked(a))
	}
	for key := range m.inTransit {
		if _, running := m.agents[key]; !running {
			state.Agents = append(state.Agents, m.inTransit[key])
		}
	}
	if err := config.SaveAgentState(state); err != nil {
		log.Printf("Failed to persist agent state: %v", err)
	}
}

// Heartbeat refreshes the journal's timestamp while anything is running.
func (m *Manager) Heartbeat() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.agents)+len(m.inTransit) > 0 {
		m.writeJournalLocked()
	}
}

// MarkQuit records that the user is quitting Watchfire on purpose, so the
// runs stopped by the shutdown are not resumed at the next start.
func (m *Manager) MarkQuit() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.quitting = true
}

// StopAll stops all running agents. Used during daemon shutdown. It waits for
// the merge or pull request of an agent that had just finished, and leaves in
// the journal what the next daemon should pick up.
func (m *Manager) StopAll() {
	m.mu.Lock()
	if m.shuttingDown {
		m.mu.Unlock()
		return
	}
	m.shuttingDown = true
	defer stopApps()
	keep := make(map[string]models.RunningAgentInfo)
	maps.Copy(keep, m.inTransit)
	agents := make([]*RunningAgent, 0, len(m.agents))
	for key, a := range m.agents {
		keep[key] = journalEntryLocked(a)
		a.userStopped = true
		agents = append(agents, a)
	}
	m.mu.Unlock()

	var stopping sync.WaitGroup
	for _, a := range agents {
		config.ProjectLogf(a.ProjectID, "[agent] stopping")
		stopping.Add(1)
		go func(p *Process) {
			defer stopping.Done()
			p.Stop()
		}(a.Process)
	}
	stopping.Wait()

	finished := make(chan struct{})
	go func() {
		m.monitors.Wait()
		close(finished)
	}()
	// Checks can take many minutes, so they are not waited for: the next
	// daemon runs them again. One may only just be starting, hence the loop.
	deadline := time.After(shutdownFinishTimeout)
	for waiting := true; waiting; {
		cancelVerifications(errVerifyShutdown)
		select {
		case <-finished:
			waiting = false
		case <-deadline:
			log.Printf("[shutdown] still finishing a task after %s — the next start completes it", shutdownFinishTimeout)
			waiting = false
		case <-time.After(100 * time.Millisecond):
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	state := models.NewAgentState()
	state.UpdatedAt = time.Now().UTC()
	state.Quit = m.quitting
	for key := range keep {
		info := keep[key]
		if m.haltedAtShutdown[key] {
			continue // its merge failed: the run stops there, as it always does
		}
		if m.finishedAtShutdown[key] {
			info.TaskFinished = true
		}
		info.PID, info.ProcessStart = 0, "" // stopped above
		state.Agents = append(state.Agents, info)
	}
	if err := config.SaveAgentState(state); err != nil {
		log.Printf("Failed to persist agent state: %v", err)
	}
}

// BeginRecovery takes over the entries of the previous daemon's journal. They
// stay in the journal until each is dealt with (a crash during recovery must
// not lose them), and their slots refuse a chat auto-start meanwhile.
func (m *Manager) BeginRecovery(entries []models.RunningAgentInfo) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range entries {
		info := entries[i]
		key := slotKey(info.ProjectID, info.SessionID)
		m.inTransit[key] = info
		m.chaining[key] = true
		m.chainProject[key] = info.ProjectID
	}
	m.writeJournalLocked()
}

// EndRecovery drops an entry that has been dealt with and frees its slot.
func (m *Manager) EndRecovery(info models.RunningAgentInfo) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := slotKey(info.ProjectID, info.SessionID)
	delete(m.inTransit, key)
	delete(m.chaining, key)
	delete(m.chainProject, key)
	m.writeJournalLocked()
}

// UpdateRecovery replaces the journal entry of a run being recovered.
func (m *Manager) UpdateRecovery(info models.RunningAgentInfo) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inTransit[slotKey(info.ProjectID, info.SessionID)] = info
	m.writeJournalLocked()
}

// ResumeRun starts an interrupted run again in the slot it had. next picks
// the work; nil means the run has nothing left to do and is reported complete.
func (m *Manager) ResumeRun(info models.RunningAgentInfo, next func() (*StartOptions, error)) error {
	key := slotKey(info.ProjectID, info.SessionID)
	lane := m.laneLock(info.ProjectID)
	lane.Lock()
	defer lane.Unlock()

	// Finishing the interrupted task may have taken a while, and the user may
	// have started something else in the slot. That wins.
	m.mu.RLock()
	_, taken := m.agents[key]
	m.mu.RUnlock()
	if taken {
		m.EndRecovery(info)
		return ErrSlotTaken
	}

	opts, err := next()
	if err != nil {
		m.EndRecovery(info)
		return err
	}
	if opts == nil {
		m.EndRecovery(info)
		emitRunComplete(m.notifyBus, info.ProjectID, info.ProjectName, info.ProjectPath, Mode(info.Mode), info.RunStartedAt)
		return nil
	}
	opts.SessionID = info.SessionID
	opts.Sandbox = info.Sandbox
	opts.RunStartedAt = info.RunStartedAt
	opts.Resumes = info.Resumes + 1
	m.setChaining(key, false)
	if _, err := m.StartAgent(*opts); err != nil {
		m.EndRecovery(info)
		return err
	}
	return nil
}

// FinishInterrupted runs the completion step (merge, pull request, …) of a
// task that was marked done but whose daemon went away before finishing it.
// Work that is no longer there, or already handed over, is left alone.
func FinishInterrupted(projectPath string, taskNumber int, bus *notify.Bus) TaskDoneResult {
	t, err := config.LoadTask(projectPath, taskNumber)
	if err != nil || t == nil || t.Status != models.TaskStatusDone || t.FinishState != "" || t.VerifyState == models.VerifyFailed {
		return TaskDoneResult{Outcome: TaskDoneOK}
	}
	ws := config.WorkspaceOf(projectPath, t)
	if !branchExists(projectPath, ws.Branch) {
		settleLostVerification(projectPath, t, ws)
		return TaskDoneResult{Outcome: TaskDoneOK} // merged and removed already
	}
	proj, err := config.LoadProject(projectPath)
	if err != nil || proj == nil {
		return TaskDoneResult{Outcome: TaskDoneMergeFailed, Reason: fmt.Sprintf("load project: %v", err)}
	}
	// v10 auto-PR falls back to a local merge when the PR cannot be opened —
	// which is also what happens when it already is. A published branch means
	// it got that far, so never merge it here.
	if models.ResolveFinishAction(proj, t) == "" {
		if ic, _ := config.LoadIntegrations(); ic != nil && ic.GitHub.AutoPRApplies(proj.ProjectID) &&
			gitRun(projectPath, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+ws.Branch) == nil {
			config.ProjectLogf(proj.ProjectID, "[recovery] Task #%04d: branch %s was already pushed — left as it is", taskNumber, ws.Branch)
			settleLostVerification(projectPath, t, ws)
			return TaskDoneResult{Outcome: TaskDoneOK}
		}
	}
	return HandleTaskDone(projectPath, taskNumber, ws.Path, bus)
}

// settleLostVerification records how a verification ended whose daemon went
// away after acting on the result and before saving it.
func settleLostVerification(projectPath string, t *models.Task, ws config.Workspace) {
	if t.VerifyState != models.VerifyChecking {
		return
	}
	merged, _ := gitOutputErr(projectPath, "log", "-1", "--format=%H", "--fixed-strings", "--grep", "Merge "+ws.Branch)
	switch {
	case branchExists(projectPath, ws.Branch): // published by auto-PR
		t.VerifyState = models.VerifyPassed
	case merged != "":
		t.VerifyState = models.VerifyPassed
		t.FinishState, t.FinishedWith = models.FinishStateFinished, models.FinishMerge
	default:
		t.VerifyState, t.FinishState = "", models.FinishStatePending
		t.FinishError = "the branch " + ws.Branch + " is gone"
	}
	_ = config.SaveTask(projectPath, t)
}

// ReportInterruptedFinish raises the same notification a live run does when
// its merge fails.
func (m *Manager) ReportInterruptedFinish(info models.RunningAgentInfo, reason string) {
	emitTaskDoneFailure(m.notifyBus, info.ProjectID, info.ProjectPath, info.ProjectName, info.TaskNumber, reason)
}

// ReportNotResumed tells the user a run stopped with the daemon and was not
// started again.
func (m *Manager) ReportNotResumed(info models.RunningAgentInfo, reason string) {
	emitRunInterrupted(m.notifyBus, info, reason)
}

// StopOrphan stops an agent the previous daemon left running. It acts only
// when both the process ID and its start time match the journal, so a process
// that merely reused the ID is never touched.
func StopOrphan(info models.RunningAgentInfo) bool {
	if info.PID <= 1 || info.PID == os.Getpid() || info.ProcessStart == "" || processStart(info.PID) != info.ProcessStart {
		return false
	}
	stopOrphanGroup(info.PID, func() bool { return processStart(info.PID) != info.ProcessStart })
	return true
}
