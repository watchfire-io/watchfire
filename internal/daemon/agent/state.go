package agent

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent/backend"
)

// Agent state (v12). Claude Code reports through hooks and Codex through its
// session file; see backend.StateReporter. The reports decide where they
// exist. The screen is still read for what they leave out (permission
// dialogs, the trust dialog) and for every other agent.

// Activity is what an agent is doing, as it reported it.
type Activity string

// Activity values. ActivityUnknown is an agent that does not report, or one
// whose turn the user cut short.
const (
	ActivityUnknown Activity = ""
	ActivityWorking Activity = "working"
	ActivityWaiting Activity = "waiting" // its turn is over
)

var (
	statePoll = 300 * time.Millisecond
	// questionGrace is how long the screen has to show a reported question
	// before the report itself is used. The screen is preferred: its option
	// numbers are the keys that answer it.
	questionGrace = 3 * time.Second
)

// processState is guarded by Process.issueMu.
type processState struct {
	activity   Activity
	since      time.Time
	background bool
	transcript string
	lastError  string // why the last turn failed, "" when it did not
	lastTyped  time.Time
	// reported marks the current issue as the agent's own report: output
	// that follows does not clear it, only another report does.
	reported bool
	question int // counts questions, so a late grace timer can tell its own
	onChange func()
}

// Activity returns what the agent is doing and since when.
func (p *Process) Activity() (Activity, time.Time) {
	p.issueMu.RLock()
	defer p.issueMu.RUnlock()
	return p.state.activity, p.state.since
}

// TranscriptPath is the file the agent said it keeps this conversation in,
// or "" when it did not say or the file does not exist.
func (p *Process) TranscriptPath() string {
	p.issueMu.RLock()
	path := p.state.transcript
	p.issueMu.RUnlock()
	if path == "" {
		return ""
	}
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		return ""
	}
	return path
}

// OnStateChange sets the function called, on its own goroutine, whenever the
// agent's activity or issue changes.
func (p *Process) OnStateChange(fn func()) {
	p.issueMu.Lock()
	defer p.issueMu.Unlock()
	p.state.onChange = fn
}

func (p *Process) stateChangedLocked() {
	if p.state.onChange != nil {
		go p.state.onChange()
	}
}

func (p *Process) setActivityLocked(a Activity, background bool) {
	p.state.background = background
	if p.state.activity == a && a == ActivityWorking {
		return
	}
	p.state.activity, p.state.since = a, time.Now()
	p.stateChangedLocked()
}

// clearReportedLocked drops an issue the agent reported itself.
func (p *Process) clearReportedLocked() {
	p.state.question++
	if p.issue != nil && p.state.reported {
		p.clearIssueLocked()
	}
}

func (p *Process) reportIssueLocked(issue *AgentIssue) {
	p.cleanLineCount = 0
	p.setIssueLocked(issue)
	p.state.reported = true
}

// applyState takes in one report.
func (p *Process) applyState(ev backend.StateEvent) {
	p.issueMu.Lock()
	defer p.issueMu.Unlock()
	if ev.Transcript != "" {
		p.state.transcript = ev.Transcript
	}
	switch ev.Kind {
	case backend.StateWorking:
		p.state.lastError = ""
		p.clearReportedLocked()
		p.clearScreenIssueLocked()
		p.setActivityLocked(ActivityWorking, false)
	case backend.StateAnswered:
		p.clearReportedLocked()
		p.setActivityLocked(ActivityWorking, false)
	case backend.StateIdle:
		p.state.lastError = ev.Message
		p.clearReportedLocked()
		if ev.Message == "" {
			p.clearScreenIssueLocked()
		}
		p.setActivityLocked(ActivityWaiting, ev.Background)
	case backend.StateLoggedIn:
		p.clearReportedLocked()
		p.clearScreenIssueLocked()
	case backend.StateLimited, backend.StateAuth:
		p.state.question++
		p.state.lastError = ev.Message
		issue := &AgentIssue{Type: AgentIssueAuth, DetectedAt: time.Now(), Message: ev.Message}
		if ev.Kind == backend.StateLimited {
			issue.Type = AgentIssueRateLimit
			if m := rateLimitResetPattern.FindStringSubmatch(ev.Message); len(m) >= 3 {
				issue.ResetAt = ParseResetTime(m[1], m[2])
				issue.CooldownUntil = issue.ResetAt
			}
		}
		p.reportIssueLocked(issue)
		p.setActivityLocked(ActivityWaiting, false)
	case backend.StateQuestion:
		p.state.question++
		n := p.state.question
		time.AfterFunc(questionGrace, func() { p.raiseQuestion(n, ev) })
	}
}

// clearScreenIssueLocked drops a login or limit issue read off the screen: a
// turn that starts or succeeds proves it is over.
func (p *Process) clearScreenIssueLocked() {
	if p.issue != nil && !p.state.reported &&
		(p.issue.Type == AgentIssueAuth || p.issue.Type == AgentIssueRateLimit) {
		p.clearIssueLocked()
	}
}

// raiseQuestion raises a reported question the screen did not show.
func (p *Process) raiseQuestion(n int, ev backend.StateEvent) {
	p.issueMu.Lock()
	defer p.issueMu.Unlock()
	if p.state.question != n || p.inputDialog.stopped || p.issue != nil {
		return
	}
	p.reportIssueLocked(&AgentIssue{
		Type:          AgentIssueInputRequired,
		DetectedAt:    time.Now(),
		Message:       ev.Message,
		Prompt:        ev.Message,
		Options:       ev.Options,
		OptionDetails: ev.Details,
	})
}

// noteInputLocked learns from what the user types. Interrupting a turn is
// not reported by Claude Code, and neither is dismissing a question.
func (p *Process) noteInputLocked(data []byte) {
	interrupt := bytes.Equal(data, []byte{0x1b}) || bytes.Equal(data, []byte{0x03})
	// A longer sequence that starts with Esc is an arrow key, or the
	// terminal answering a query: not necessarily a person.
	if len(data) == 0 || (data[0] == 0x1b && !interrupt) {
		return
	}
	p.state.lastTyped = time.Now()
	answers := interrupt || bytes.ContainsRune(data, '\r')
	if answers && p.state.reported && p.issue != nil && p.issue.Type == AgentIssueInputRequired {
		p.clearReportedLocked()
	}
	if interrupt && p.state.activity == ActivityWorking && p.backendName == backend.ClaudeBackendName {
		p.setActivityLocked(ActivityUnknown, false)
	}
}

// followState feeds the agent's reports to proc until it ends. Reports from
// before the process started belong to the conversation it continues.
func followState(proc *Process, r backend.StateReporter, eventsFile, workDir, sessionName string) {
	var (
		path    string
		offset  int64
		partial []byte
		located time.Time
	)
	read := func() {
		// The file can change: Codex starts a new one for a new conversation.
		if path == "" || time.Since(located) > 5*time.Second {
			located = time.Now()
			if now := r.StateFile(eventsFile, workDir, sessionName, proc.StartedAt()); now != "" && now != path {
				path, offset, partial = now, 0, nil
				if now != eventsFile {
					proc.applyState(backend.StateEvent{Kind: backend.StateStarted, Transcript: now})
				}
			}
		}
		if path == "" {
			return
		}
		f, err := os.Open(path) //nolint:gosec // daemon-controlled session files
		if err != nil {
			return
		}
		defer func() { _ = f.Close() }()
		if info, statErr := f.Stat(); statErr != nil || info.Size() == offset {
			return
		}
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return
		}
		data, _ := io.ReadAll(f)
		offset += int64(len(data))
		partial = append(partial, data...)
		for {
			i := bytes.IndexByte(partial, '\n')
			if i < 0 {
				return
			}
			line := partial[:i]
			partial = partial[i+1:]
			ev := r.ParseState(line)
			if ev.Kind == backend.StateNone && ev.Transcript == "" {
				continue
			}
			if !ev.At.IsZero() && ev.At.Before(proc.StartedAt().Add(-time.Second)) {
				continue
			}
			proc.applyState(ev)
		}
	}
	ticker := time.NewTicker(statePoll)
	defer ticker.Stop()
	for {
		read()
		select {
		case <-proc.Done():
			return
		case <-ticker.C:
		}
	}
}

// agentEventsTTL is how long the events of a session that ended without
// cleaning up (a crash) are kept.
const agentEventsTTL = 7 * 24 * time.Hour

// newEventsFile makes a private directory for one session's reports. Each
// session gets its own, so that a sandboxed agent can write to no other.
func newEventsFile() (string, error) {
	dir, err := config.GlobalDir()
	if err != nil {
		return "", err
	}
	root := filepath.Join(dir, "agent-events")
	if entries, readErr := os.ReadDir(root); readErr == nil {
		for _, e := range entries {
			if info, infoErr := e.Info(); infoErr == nil && time.Since(info.ModTime()) > agentEventsTTL {
				_ = os.RemoveAll(filepath.Join(root, e.Name()))
			}
		}
	}
	own := filepath.Join(root, uuid.NewString())
	if err := os.MkdirAll(own, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(own, "events.jsonl"), nil
}

func removeEventsFile(path string) {
	if path != "" {
		_ = os.RemoveAll(filepath.Dir(path))
	}
}
