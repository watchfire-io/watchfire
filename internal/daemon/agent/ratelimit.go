package agent

import (
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
)

var (
	// rateLimitPoll is how often an automated agent is checked for a limit.
	rateLimitPoll = 15 * time.Second
	// rateLimitGrace is added to the announced reset time.
	rateLimitGrace = time.Minute
	// rateLimitRetry is the first wait when no reset time was announced; it
	// doubles with every further wait on the same task, up to rateLimitRetryMax.
	rateLimitRetry    = 30 * time.Minute
	rateLimitRetryMax = 4 * time.Hour
)

// automated reports whether a mode works by itself, with nobody there to
// answer a rate limit.
func automated(mode Mode) bool {
	return mode == ModeTask || mode == ModeStartAll || mode == ModeWildfire
}

// watchRateLimit restarts an automated agent once its usage limit has reset.
// It acts only on a limit that is still showing at that moment: output that
// follows a limit clears the issue, so an agent that carried on by itself is
// left alone.
func (m *Manager) watchRateLimit(key string, proc *Process) {
	ticker := time.NewTicker(rateLimitPoll)
	defer ticker.Stop()
	var resumeAt time.Time
	for {
		select {
		case <-proc.Done():
			return
		case <-ticker.C:
		}
		issue := proc.GetIssue()
		if issue == nil || issue.Type != AgentIssueRateLimit {
			resumeAt = time.Time{}
			continue
		}
		if resumeAt.IsZero() {
			resumeAt = m.rateLimitResumeAt(key, issue)
			proc.logf("Usage limit reached — the run resumes at %s", resumeAt.Format(time.RFC3339))
		}
		// Wall-clock comparison: the machine may have slept meanwhile.
		if time.Now().Round(0).Before(resumeAt) {
			continue
		}
		m.resumeAfterRateLimit(key, proc)
		return
	}
}

func (m *Manager) rateLimitResumeAt(key string, issue *AgentIssue) time.Time {
	if issue.CooldownUntil != nil {
		return issue.CooldownUntil.Round(0).Add(rateLimitGrace)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	wait := rateLimitRetry
	for i := 0; i < m.rateWaits[key] && wait < rateLimitRetryMax; i++ {
		wait *= 2
	}
	m.rateWaits[key]++
	return time.Now().Round(0).Add(min(wait, rateLimitRetryMax))
}

// resumeAfterRateLimit stops the agent; monitorProcess sees rateResume and
// starts the same work again in the same worktree.
func (m *Manager) resumeAfterRateLimit(key string, proc *Process) {
	m.mu.Lock()
	ag, ok := m.agents[key]
	if !ok || ag.Process != proc || ag.userStopped || m.shuttingDown {
		m.mu.Unlock()
		return
	}
	ag.rateResume = true
	m.mu.Unlock()
	config.ProjectLogf(ag.ProjectID, "[agent] Usage limit has reset — restarting")
	proc.Stop()
}
