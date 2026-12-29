package server

import (
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent"
	"github.com/watchfire-io/watchfire/internal/daemon/watcher"
	"github.com/watchfire-io/watchfire/internal/models"
)

// Recovery (v12): the daemon can go away at any moment — a crash, an update,
// a reboot — while agents work and merges run. The journal it leaves behind
// (agent/journal.go) tells the next daemon what to finish and what to resume.

const (
	journalHeartbeatInterval = time.Minute
	// maxResumeAge is how long after an interruption a run still resumes by
	// itself. Later than that the user has moved on, and an agent starting on
	// its own would be a surprise.
	maxResumeAge = time.Hour
	// maxResumes stops a run that takes the daemon down with it from doing so
	// forever.
	maxResumes = 3
)

type nextTaskFunc func(projectID, projectPath string, mode agent.Mode, phase agent.WildfirePhase, rows, cols int) (*agent.StartOptions, error)

func (s *Server) journalHeartbeat(stop <-chan struct{}) {
	ticker := time.NewTicker(journalHeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			s.agentManager.Heartbeat()
		}
	}
}

// recoverRuns deals with everything the previous daemon was running. The
// slots are reserved before it returns; the work happens in the background so
// that clients can connect meanwhile.
func (s *Server) recoverRuns(previous *models.AgentState, next nextTaskFunc) {
	if previous == nil {
		return
	}
	index, err := config.LoadProjectsIndex()
	if err != nil {
		log.Printf("[recovery] could not load the project list: %v", err)
		return
	}
	runs := make([]models.RunningAgentInfo, 0, len(previous.Agents))
	others := make([]models.RunningAgentInfo, 0, len(previous.Agents))
	for i := range previous.Agents {
		info := previous.Agents[i]
		switch agent.Mode(info.Mode) {
		case agent.ModeTask, agent.ModeStartAll, agent.ModeWildfire:
			if index.FindProject(info.ProjectID) != nil {
				runs = append(runs, info)
				continue
			}
		}
		// Chats are started again by the client that shows them, and a
		// hand-started session keeps its worktree and waits for the user.
		others = append(others, info)
	}
	for _, p := range index.Projects {
		known := map[int]bool{}
		for i := range runs {
			if runs[i].ProjectID == p.ProjectID {
				known[runs[i].TaskNumber] = true
			}
		}
		agent.SettleInterruptedChecks(p.Path, known)
	}
	if len(previous.Agents) == 0 {
		return
	}
	age := time.Since(previous.UpdatedAt)
	s.agentManager.BeginRecovery(runs)

	go func() {
		for i := range others {
			agent.StopOrphan(others[i])
		}
		// One project's checks must not hold up the others.
		byProject := map[string][]models.RunningAgentInfo{}
		for i := range runs {
			id := runs[i].ProjectID
			byProject[id] = append(byProject[id], runs[i])
		}
		for _, list := range byProject {
			go func() {
				for i := range list {
					s.recoverRun(list[i], age, previous.Quit, next)
				}
			}()
		}
	}()
}

func (s *Server) recoverRun(info models.RunningAgentInfo, age time.Duration, quit bool, next nextTaskFunc) {
	logf := func(format string, args ...any) {
		config.ProjectLogf(info.ProjectID, "[recovery] "+format, args...)
	}
	if agent.StopOrphan(info) {
		logf("Stopped the agent the previous daemon left running (pid %d)", info.PID)
	}
	info.PID, info.ProcessStart = 0, ""

	// 1. Finish a task that was done but not merged. A task without a
	// worktree is a wildfire phase that only edits task files.
	if info.TaskNumber > 0 && info.WorktreePath != "" && !info.TaskFinished {
		if t, err := config.LoadTask(info.ProjectPath, info.TaskNumber); err == nil && t != nil && t.Status == models.TaskStatusDone {
			logf("Finishing task #%04d", info.TaskNumber)
			// Stamps completed_at and captures metrics, as a live run does.
			s.handleTaskChanged(watcher.Event{ProjectID: info.ProjectID, TaskNumber: info.TaskNumber})
			res := agent.FinishInterrupted(info.ProjectPath, info.TaskNumber, s.notifyBus)
			switch {
			case res.Outcome == agent.TaskDoneInterrupted:
				return // stopped again; the journal still has the run
			case res.Outcome == agent.TaskDoneFix:
				info.Resumes = 0 // the task is ready again, with the reason in its prompt
			case !res.ShouldContinueChain():
				logf("Task #%04d could not be finished: %s", info.TaskNumber, res.Reason)
				s.agentManager.ReportInterruptedFinish(info, res.Reason)
				s.agentManager.EndRecovery(info)
				return
			default:
				info.TaskFinished = true
				info.Resumes = 0
			}
			s.agentManager.UpdateRecovery(info)
		}
	}

	// 2. Resume the run.
	mode := agent.Mode(info.Mode)
	switch {
	case info.Stopped || quit || (mode == agent.ModeTask && info.TaskFinished):
		s.agentManager.EndRecovery(info)
		return
	case age > maxResumeAge:
		logf("%s was interrupted %s ago — not resumed", mode, age.Round(time.Minute))
		s.agentManager.EndRecovery(info)
		s.agentManager.ReportNotResumed(info, fmt.Sprintf("Watchfire stopped while %s was running, too long ago to pick it up by itself. Start it again to continue.", runName(info)))
		return
	case info.Resumes >= maxResumes:
		logf("%s was interrupted %d times in a row — not resumed", mode, info.Resumes)
		s.agentManager.EndRecovery(info)
		s.agentManager.ReportNotResumed(info, fmt.Sprintf("Watchfire stopped %d times in a row while %s was running, so it was not started again.", info.Resumes, runName(info)))
		return
	}

	err := s.agentManager.ResumeRun(info, func() (*agent.StartOptions, error) {
		if mode == agent.ModeTask {
			return singleTaskOptions(info)
		}
		// No phase: an interrupted Generate has not established that there
		// is nothing left to do.
		return next(info.ProjectID, info.ProjectPath, mode, agent.WildfirePhaseNone, 0, 0)
	})
	if errors.Is(err, agent.ErrSlotTaken) || errors.Is(err, agent.ErrShuttingDown) {
		// The user's choice, or the next daemon resumes it.
		logf("%s not resumed: %v", mode, err)
		return
	}
	if err != nil {
		logf("Could not resume %s: %v", mode, err)
		s.agentManager.ReportNotResumed(info, fmt.Sprintf("Could not resume %s: %v", runName(info), err))
		return
	}
	logf("Resumed %s", runName(info))
}

// singleTaskOptions starts one task again, or nothing if it is no longer
// waiting to run.
func singleTaskOptions(info models.RunningAgentInfo) (*agent.StartOptions, error) {
	proj, err := config.LoadProject(info.ProjectPath)
	if err != nil {
		return nil, err
	}
	t, err := config.LoadTask(info.ProjectPath, info.TaskNumber)
	if err != nil {
		return nil, err
	}
	if proj == nil || t == nil || t.IsDeleted() || t.Status == models.TaskStatusDone {
		return nil, nil
	}
	userPrompt, systemPrompt := agent.ComposeTaskPrompts(info.ProjectPath, proj, t)
	return &agent.StartOptions{
		ProjectID:        info.ProjectID,
		ProjectName:      proj.Name,
		ProjectPath:      info.ProjectPath,
		ProjectColor:     proj.Color,
		Mode:             agent.ModeTask,
		TaskNumber:       t.TaskNumber,
		TaskTitle:        t.Title,
		TaskPrompt:       userPrompt,
		TaskSystemPrompt: systemPrompt,
	}, nil
}

func runName(info models.RunningAgentInfo) string {
	switch agent.Mode(info.Mode) {
	case agent.ModeWildfire:
		return "wildfire"
	case agent.ModeStartAll:
		return "Run All"
	default:
		return fmt.Sprintf("task #%04d", info.TaskNumber)
	}
}
