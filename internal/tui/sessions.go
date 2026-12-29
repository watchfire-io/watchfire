// Package tui — v11 sessions.
//
// A project can run several agents at once. The project's ordinary agent
// is the "primary" one (session id ""), addressed exactly as in v10; every
// additional agent has a session id. This file holds the Tasks-tab Sessions
// group, the "attached session" the right-panel terminal follows, and the
// new-session overlay. Everything here is gated on Model.v11() — against an
// older daemon none of it is reachable.
package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/watchfire-io/watchfire/internal/review"
	pb "github.com/watchfire-io/watchfire/proto"
)

// apiLevelV11 is the DaemonStatus.api_level that serves sessions, finish
// actions, workflow settings and issue import. A pre-v11 daemon reports 0.
const apiLevelV11 = 11

// Session states as reported by SessionService.ListSessions.
const (
	sessionStateRunning       = "running"
	sessionStateNeedsInput    = "needs_input"
	sessionStateReadyToFinish = "ready_to_finish"
)

// clearErrorTimeout is how long a status-bar error from a session action
// stays up (the same 5s the other RPC errors use).
const clearErrorTimeout = 5 * time.Second

// taskKindSession marks a task (and its session) that was started by hand
// rather than queued.
const taskKindSession = "session"

// ── Pure helpers ─────────────────────────────────────────────────

// isSessionTask reports whether a task backs a hand-started session. Such
// tasks are shown in the Sessions group, never in Draft/Ready/Done.
func isSessionTask(t *pb.Task) bool {
	return t != nil && t.Kind == taskKindSession
}

// isPrimaryChat reports whether a session is the project's primary agent
// sitting in plain chat: that is what the right panel shows by default, so
// it gets no row of its own.
func isPrimaryChat(s *pb.Session) bool {
	return s != nil && s.IsRunning && s.SessionId == "" && s.Mode == "chat" && s.TaskNumber == 0
}

// sessionRows returns the sessions that get a row in the Sessions group,
// in the daemon's order (needs-you first, then running, then waiting).
func sessionRows(sessions []*pb.Session) []*pb.Session {
	var out []*pb.Session //nolint:prealloc // nil when there are no rows
	for _, s := range sessions {
		if s == nil || isPrimaryChat(s) {
			continue
		}
		out = append(out, s)
	}
	return out
}

// sessionKey identifies a row across refreshes. A running session is its
// session id (the primary agent is the empty id); waiting work has no agent
// and so no id — its task number identifies it.
func sessionKey(s *pb.Session) string {
	if s == nil {
		return ""
	}
	if s.IsRunning {
		return "run:" + s.SessionId
	}
	return fmt.Sprintf("task:%d", s.TaskNumber)
}

// sessionCanFinish reports whether the finish menu applies: finished or
// stopped work waiting for a choice, or a hand-started session that is
// still running (the daemon stops it first).
func sessionCanFinish(s *pb.Session) bool {
	if s == nil || s.TaskNumber <= 0 {
		return false
	}
	if !s.IsRunning {
		return true
	}
	return s.Kind == taskKindSession
}

// sessionCanResume reports whether `s` can restart the row: a hand-started
// session whose agent is not running.
func sessionCanResume(s *pb.Session) bool {
	return s != nil && !s.IsRunning && s.Kind == taskKindSession && s.TaskNumber > 0
}

// runningSessionIDs lists the terminal's possible targets for the quick
// switch: the primary agent ("") first, then every additional running
// session in list order.
func runningSessionIDs(sessions []*pb.Session) []string {
	ids := []string{""}
	for _, s := range sessions {
		if s != nil && s.IsRunning && s.SessionId != "" {
			ids = append(ids, s.SessionId)
		}
	}
	return ids
}

// nextSessionID returns the target `direction` steps from `current` in the
// quick-switch ring. An id that is no longer running restarts from the
// primary agent.
func nextSessionID(sessions []*pb.Session, current string, direction int) string {
	ids := runningSessionIDs(sessions)
	idx := 0
	for i, id := range ids {
		if id == current {
			idx = i
			break
		}
	}
	n := len(ids)
	return ids[((idx+direction)%n+n)%n]
}

// sessionAgentStatus projects a session onto the AgentStatus shape the
// terminal header and issue banner already understand.
func sessionAgentStatus(s *pb.Session) *pb.AgentStatus {
	if s == nil {
		return nil
	}
	return &pb.AgentStatus{
		ProjectId:     s.ProjectId,
		ProjectName:   s.ProjectName,
		Mode:          s.Mode,
		TaskNumber:    s.TaskNumber,
		TaskTitle:     s.Title,
		IsRunning:     s.IsRunning,
		WildfirePhase: s.WildfirePhase,
		Issue:         s.Issue,
		StartedAt:     s.StartedAt,
		SessionId:     s.SessionId,
		Slot:          s.Slot,
		Agent:         s.Agent,
	}
}

// sessionFromStatus is the inverse, used to show a session the moment
// StartAgent returns it, before the next ListSessions lands.
func sessionFromStatus(st *pb.AgentStatus) *pb.Session {
	if st == nil {
		return nil
	}
	state := sessionStateRunning
	if st.Issue != nil && st.Issue.IssueType != "" {
		state = sessionStateNeedsInput
	}
	return &pb.Session{
		SessionId:     st.SessionId,
		ProjectId:     st.ProjectId,
		ProjectName:   st.ProjectName,
		TaskNumber:    st.TaskNumber,
		Title:         st.TaskTitle,
		Mode:          st.Mode,
		State:         state,
		Slot:          st.Slot,
		Agent:         st.Agent,
		StartedAt:     st.StartedAt,
		Issue:         st.Issue,
		WildfirePhase: st.WildfirePhase,
		IsRunning:     st.IsRunning,
	}
}

// sessionStateLabel is the plain-text state shown by the marker.
func sessionStateLabel(s *pb.Session) string {
	switch {
	case s == nil:
		return ""
	case s.State == sessionStateNeedsInput:
		return "needs you"
	case s.IsRunning && s.Activity == "waiting":
		return "your turn"
	case s.IsRunning && s.Activity == "working":
		return "working"
	case s.IsRunning:
		return "running"
	default:
		return "ready to finish"
	}
}

// sessionSuffix is the dim tail of a row: backend and slot while running,
// otherwise the pending finish action or why the last attempt failed.
func sessionSuffix(s *pb.Session) string {
	if s == nil {
		return ""
	}
	if s.IsRunning {
		var parts []string
		if s.Agent != "" {
			parts = append(parts, s.Agent)
		}
		if s.Slot > 0 {
			parts = append(parts, fmt.Sprintf("slot %d", s.Slot))
		}
		return strings.Join(parts, " · ")
	}
	if msg := firstLine(s.FinishError); msg != "" {
		if strings.HasPrefix(msg, "checks failed") || strings.HasPrefix(msg, "the agent reported") {
			return msg
		}
		return "finish failed: " + msg
	}
	if s.FinishAction == "" || s.FinishAction == "ask" {
		return "finish: choose"
	}
	return "finish: " + s.FinishAction
}

// firstLine returns the first non-blank line of s, trimmed.
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

// taskMetaBadges renders the compact v11 badges of a task row: the imported
// issue number, "needs finish" while a finish choice is pending, and the
// pull request status badge (see prBadge) once a pull request exists.
// Empty for a task that uses none of it.
func taskMetaBadges(t *pb.Task) string {
	if t == nil {
		return ""
	}
	var parts []string
	if n := t.GetSource().GetNumber(); n > 0 {
		parts = append(parts, lipgloss.NewStyle().Foreground(colorDim).Render(fmt.Sprintf("gh#%d", n)))
	}
	switch t.VerifyState {
	case "checking":
		parts = append(parts, lipgloss.NewStyle().Foreground(colorCyan).Render("checking"))
	case "fixing":
		parts = append(parts, lipgloss.NewStyle().Foreground(colorYellow).Render("fixing"))
	case "failed":
		if !review.AgentGaveUp(t) {
			parts = append(parts, lipgloss.NewStyle().Foreground(colorRed).Render("checks failed"))
		}
	}
	if t.FinishState == "pending" {
		parts = append(parts, lipgloss.NewStyle().Foreground(colorYellow).Render("needs finish"))
	}
	if badge, ok := prBadge(t); ok {
		parts = append(parts, badge.Render())
	}
	return strings.Join(parts, " ")
}

// sessionRow renders one Sessions-group line within maxWidth columns:
// marker, #task, title, dim suffix. The title is the part that shrinks.
func (tl *TaskList) sessionRow(s *pb.Session, maxWidth int) string {
	var marker string
	switch {
	case s.State == sessionStateNeedsInput:
		marker = lipgloss.NewStyle().Foreground(colorYellow).Bold(true).Render("[?]")
	case s.IsRunning:
		frame := spinnerFrames[tl.spinnerFrame%len(spinnerFrames)]
		marker = taskActiveStyle.Render("[" + frame + "]")
	default:
		marker = taskReadyStyle.Render("[◆]")
	}

	prefix := marker + " "
	if tl.sessionAttached && s.IsRunning && s.SessionId == tl.attachedSessionID {
		prefix += taskActiveStyle.Render("▶") + " "
	}
	if s.TaskNumber > 0 {
		prefix += lipgloss.NewStyle().Foreground(colorDim).Render(fmt.Sprintf("#%04d", s.TaskNumber)) + " "
	}

	title := s.Title
	if title == "" {
		title = sessionStateLabel(s)
	}
	suffix := sessionSuffix(s)
	// A follow-up session names the task whose pull request it works on.
	if label := followUpLabel(tl.tasks, s); label != "" {
		if suffix != "" {
			suffix = label + " · " + suffix
		} else {
			suffix = label
		}
	}

	if maxWidth > 0 {
		available := maxWidth - ansi.StringWidth(prefix)
		if available < 1 {
			available = 1
		}
		// Give the suffix at most half the row; drop it when there is no
		// room for both it and a readable title.
		if suffix != "" {
			budget := available / 2
			if available < 24 {
				suffix = ""
			} else {
				suffix = ansi.Truncate(suffix, budget, "…")
				available -= ansi.StringWidth(suffix) + 2
			}
		}
		title = ansi.Truncate(title, available, "…")
	}

	titleStyle := taskReadyStyle
	if s.IsRunning {
		titleStyle = taskActiveStyle
	}
	line := prefix + titleStyle.Render(title)
	if suffix != "" {
		suffixStyle := lipgloss.NewStyle().Foreground(colorDim)
		if !s.IsRunning && s.FinishError != "" {
			suffixStyle = lipgloss.NewStyle().Foreground(colorRed).Faint(true)
		}
		line += "  " + suffixStyle.Render(suffix)
	}
	return line
}

// ── Model: api-level gate ────────────────────────────────────────

// v11 reports whether the connected daemon serves the v11 surface. False
// until GetStatus has answered, so nothing new flashes up and then fails
// against an old daemon.
func (m *Model) v11() bool {
	return m.daemonAPILevel >= apiLevelV11
}

// daemonOutdated reports a daemon that answered GetStatus with an api
// level older than this TUI — the status bar asks the user to restart it.
func (m *Model) daemonOutdated() bool {
	return m.daemonStatusKnown && m.daemonAPILevel < apiLevelV11
}

// applyDaemonStatus records the daemon's api level and (un)gates the v11
// surfaces accordingly.
func (m *Model) applyDaemonStatus(st *pb.DaemonStatus) tea.Cmd {
	if st == nil {
		return nil
	}
	if st.UpdateAvailable {
		m.updateVersion = st.UpdateVersion
	}
	m.daemonStatusKnown = true
	m.daemonAPILevel = st.ApiLevel
	if m.settingsForm != nil {
		m.settingsForm.SetWorkflowEnabled(m.v11())
	}
	if !m.v11() {
		m.sessions = nil
		if m.taskList != nil {
			m.taskList.SetSessions(nil)
			m.sessList().SetSessions(nil)
		}
		return nil
	}
	return tea.Batch(m.refreshSessionsCmd(), m.startInboxPoll())
}

// workflowFinishAction returns the project's configured finish action;
// "" is a legacy (v10-behavior) project.
func (m *Model) workflowFinishAction() string {
	return m.project.GetWorkflow().GetFinishAction()
}

// ── Model: session list ──────────────────────────────────────────

// refreshSessionsCmd fetches the session list (nil against an old daemon).
func (m *Model) refreshSessionsCmd() tea.Cmd {
	if !m.v11() || m.conn == nil {
		return nil
	}
	m.sessionsSeq++
	return listSessionsCmd(m.conn, m.projectID, m.sessionsSeq)
}

// runningSession returns the running session with the given id, or nil.
func (m *Model) runningSession(sessionID string) *pb.Session {
	for _, s := range m.sessions {
		if s != nil && s.IsRunning && s.SessionId == sessionID {
			return s
		}
	}
	return nil
}

// anySessionRunning reports whether an agent other than the primary one
// is running. The primary agent is deliberately not counted: its own
// status drives the v10 poll / spinner logic unchanged.
func (m *Model) anySessionRunning() bool {
	for _, s := range m.sessions {
		if s != nil && s.IsRunning && s.SessionId != "" {
			return true
		}
	}
	return false
}

// upsertSession adds or replaces a running session in the local list so a
// just-started session is visible (and attachable) before the next poll.
func (m *Model) upsertSession(s *pb.Session) {
	if s == nil {
		return
	}
	key := sessionKey(s)
	replaced := false
	out := make([]*pb.Session, 0, len(m.sessions)+1)
	for _, cur := range m.sessions {
		if cur == nil {
			continue
		}
		// The same work may be listed as waiting (a stopped session being
		// resumed): the running entry supersedes it.
		if sessionKey(cur) == key || (s.TaskNumber > 0 && cur.TaskNumber == s.TaskNumber) {
			if !replaced {
				out = append(out, s)
				replaced = true
			}
			continue
		}
		out = append(out, cur)
	}
	if !replaced {
		out = append(out, s)
	}
	m.sessions = out
	m.taskList.SetSessions(out)
	m.sessList().SetSessions(out)
	m.applyHistory()
}

// applySessions installs a ListSessions response. When the attached
// session is gone the terminal falls back to the primary agent.
func (m *Model) applySessions(msg SessionsLoadedMsg) tea.Cmd {
	if !m.v11() || msg.Seq < m.sessionsApplied {
		return nil
	}
	attached := m.attachedSessionID != ""
	if attached {
		stillRunning := false
		for _, s := range msg.Sessions {
			if s != nil && s.IsRunning && s.SessionId == m.attachedSessionID {
				stillRunning = true
				break
			}
		}
		// A response requested before the attach cannot know about a
		// session that had only just started — it must not detach it.
		if !stillRunning && msg.Seq <= m.attachSeq {
			return nil
		}
	}
	m.sessionsApplied = msg.Seq
	m.sessions = msg.Sessions
	m.taskList.SetSessions(msg.Sessions)
	m.sessList().SetSessions(msg.Sessions)
	m.applyHistory()

	var cmds []tea.Cmd
	// A session that ended has a new log; one that started may be a past
	// conversation that is live again. Either way History is stale.
	running := 0
	for _, s := range msg.Sessions {
		if s != nil && s.IsRunning {
			running++
		}
	}
	if !m.historyLoaded || running != m.historyRunning {
		m.historyLoaded, m.historyRunning = true, running
		cmds = append(cmds, m.refreshHistoryCmd())
	}
	if attached {
		if s := m.runningSession(m.attachedSessionID); s != nil {
			m.terminal.SetAgentStatus(sessionAgentStatus(s))
			if s.Issue != nil && s.Issue.IssueType != "" {
				m.currentIssue = s.Issue
				m.terminal.SetIssue(s.Issue)
			}
			cmds = append(cmds, m.ensureSubscribed())
		} else {
			cmds = append(cmds, m.switchTerminal(""), statusCmd("Session ended — back to the primary agent"))
		}
	}
	if m.anySessionRunning() {
		cmds = append(cmds, m.ensurePolling(), m.ensureSpinner())
	}
	return tea.Batch(cmds...)
}

// statusCmd shows a transient status-bar message.
func statusCmd(text string) tea.Cmd {
	return func() tea.Msg { return StatusMsg{Text: text} }
}

// ── Model: terminal target ───────────────────────────────────────

// terminalTargetRunning reports whether the agent the terminal follows —
// the attached session, or the primary agent — is running.
func (m *Model) terminalTargetRunning() bool {
	if m.attachedSessionID != "" {
		return m.runningSession(m.attachedSessionID) != nil
	}
	return m.agentStatus != nil && m.agentStatus.IsRunning
}

// terminalRun identifies the process the terminal's target runs in: a chained
// task or a fix after a failed check starts a new one under the same key.
func (m *Model) terminalRun() string {
	if s := m.runningSession(m.attachedSessionID); s != nil && m.attachedSessionID != "" {
		return fmt.Sprintf("%d %s %d %s", m.streamGen, s.SessionId, s.TaskNumber, s.StartedAt.AsTime())
	}
	if st := m.agentStatus; st != nil {
		return fmt.Sprintf("%d primary %d %s %s", m.streamGen, st.TaskNumber, st.Mode, st.StartedAt.AsTime())
	}
	return ""
}

// ensureSubscribed opens the output + issue streams for the terminal's
// target when it is running and no stream is open yet.
func (m *Model) ensureSubscribed() tea.Cmd {
	if m.subscribed || m.program == nil || !m.terminalTargetRunning() {
		return nil
	}
	// An agent whose process has ended still counts as running while its
	// work is checked. Opening its stream again would replay all of it.
	run := m.terminalRun()
	if run == m.endedRun {
		return nil
	}
	m.streamRun = run
	m.subscribed = true
	rows, cols := m.ptyDimensions()
	return tea.Batch(
		subscribeRawOutputCmd(m.streamCtx, m.conn, m.projectID, m.attachedSessionID, m.streamGen, rows, cols, m.program),
		subscribeAgentIssuesCmd(m.streamCtx, m.conn, m.projectID, m.attachedSessionID, m.streamGen, m.program),
	)
}

// ensurePolling starts the status poll loop unless one is already armed.
func (m *Model) ensurePolling() tea.Cmd {
	m.agentPolling = true
	if m.pollTickPending {
		return nil
	}
	m.pollTickPending = true
	return pollAgentStatusTick()
}

// ensureSpinner starts the spinner loop unless it is already running.
func (m *Model) ensureSpinner() tea.Cmd {
	if m.spinnerRunning {
		return nil
	}
	m.spinnerRunning = true
	return spinnerTick()
}

// installInputForwarder points the emulator's terminal-query responses at
// the agent the terminal currently follows.
func (m *Model) installInputForwarder() {
	conn, projectID, sessionID := m.conn, m.projectID, m.attachedSessionID
	m.terminal.SetInputForwarder(func(data []byte) {
		forwardEmulatorResponse(conn, projectID, sessionID, data)
	})
}

// switchTerminal points the right-panel terminal at another agent of this
// project: a session id attaches to that session, "" returns to the
// primary agent. The old streams are canceled, the stream generation is
// bumped so their in-flight output is dropped, and the pane is repainted
// from the new target's buffer.
//
// It never touches m.agentStatus: that field is the primary agent's status
// only, and the auto-start-chat logic keys off it alone.
func (m *Model) switchTerminal(sessionID string) tea.Cmd {
	if sessionID == m.attachedSessionID {
		return nil
	}
	m.attachedSessionID = sessionID
	m.attachSeq = m.sessionsSeq
	m.taskList.SetAttachedSession(sessionID, sessionID != "")
	// On the Sessions tab every running row can be the one on screen,
	// the project's chat included.
	m.sessList().SetAttachedSession(sessionID, true)

	m.streamCancel()
	m.streamCtx, m.streamCancel = context.WithCancel(context.Background())
	m.streamGen++
	m.subscribed = false
	m.pendingResize = false

	m.currentIssue = nil
	m.terminal.SetIssue(nil)
	m.terminal.Clear()
	m.installInputForwarder()

	var target *pb.AgentStatus
	if sessionID == "" {
		target = m.agentStatus
	} else {
		target = sessionAgentStatus(m.runningSession(sessionID))
	}
	m.terminal.SetAgentStatus(target)
	if target != nil && target.Issue != nil && target.Issue.IssueType != "" {
		m.currentIssue = target.Issue
		m.terminal.SetIssue(target.Issue)
	}

	return tea.Batch(m.ensureSubscribed(), m.refreshSessionsCmd())
}

// cycleSession moves the terminal to the next / previous running session
// (the primary agent is part of the ring).
func (m *Model) cycleSession(direction int) tea.Cmd {
	if !m.v11() {
		return nil
	}
	return m.switchTerminal(nextSessionID(m.sessions, m.attachedSessionID, direction))
}

// ── Model: session keys (Tasks tab) ──────────────────────────────

// handleSessionKey handles the v11 keys of the Tasks tab. handled=false
// lets the key fall through to the ordinary task-list bindings.
func (m *Model) handleSessionKey(msg tea.KeyMsg) (tea.Cmd, bool) {
	switch {
	case key.Matches(msg, sessionKeys.New):
		m.openNewSessionForm()
		return nil, true
	case key.Matches(msg, sessionKeys.Import):
		return m.openIssueImport(), true
	case key.Matches(msg, sessionKeys.Next):
		return m.cycleSession(+1), true
	case key.Matches(msg, sessionKeys.Prev):
		return m.cycleSession(-1), true
	case key.Matches(msg, sessionKeys.Detach):
		if m.attachedSessionID != "" {
			return m.switchTerminal(""), true
		}
		return nil, false
	case key.Matches(msg, sessionKeys.Finish):
		if s := m.selectedSession(); s != nil {
			if sessionCanFinish(s) {
				m.openFinishMenu(s.TaskNumber, s.Title, s.FinishAction, s.FinishError, s.IsRunning)
			}
			return nil, true
		}
		if t := m.taskList.SelectedTask(); t != nil && t.FinishState == "pending" {
			m.openFinishMenu(t.TaskNumber, t.Title, t.ResolvedFinish, t.FinishError, false)
		}
		return nil, true
	}

	if cmd, handled := m.handlePullRequestKey(msg); handled {
		return cmd, true
	}

	s := m.selectedSession()
	if s == nil {
		return nil, false
	}
	switch {
	case key.Matches(msg, taskListKeys.Enter):
		// A running row attaches the terminal (the primary agent's row
		// returns to it); waiting work opens the finish menu.
		if s.IsRunning {
			return m.switchTerminal(s.SessionId), true
		}
		if m.v12() && s.TaskNumber > 0 {
			return m.openReview(m.projectID, taskByNumber(m.tasks, s.TaskNumber), false), true
		}
		if sessionCanFinish(s) {
			m.openFinishMenu(s.TaskNumber, s.Title, s.FinishAction, s.FinishError, false)
		}
		return nil, true
	case key.Matches(msg, taskListKeys.Stop):
		if !s.IsRunning || m.conn == nil {
			return nil, true
		}
		if s.SessionId == "" {
			m.confirmMode = confirmStop // the primary agent: today's prompt
			return nil, true
		}
		m.confirmMode = confirmStopSession
		m.confirmSessionID = s.SessionId
		m.confirmTaskNum = s.TaskNumber
		return nil, true
	case key.Matches(msg, taskListKeys.Start):
		if !sessionCanResume(s) || m.conn == nil {
			return nil, true
		}
		rows, cols := m.ptyDimensions()
		return startSessionCmd(m.conn, &pb.StartSessionRequest{
			ProjectId:  m.projectID,
			TaskNumber: s.TaskNumber,
			Rows:       int32(rows),
			Cols:       int32(cols),
		}), true
	}
	return nil, false
}

// handleSessionStarted reacts to StartSession: attach on success, surface
// the daemon's message on failure (inline while the overlay is open).
func (m *Model) handleSessionStarted(msg SessionStartedMsg) tea.Cmd {
	if msg.Err != nil {
		text := grpcErrText(msg.Err)
		if m.activeOverlay == overlayNewSession && m.sessionForm != nil {
			m.sessionForm.SetError(text)
			return nil
		}
		m.err = fmt.Errorf("failed to start session: %s", text)
		return clearErrorAfter(clearErrorTimeout)
	}
	if m.activeOverlay == overlayNewSession {
		// A follow-up already has its prompt (built by the daemon), so
		// focus stays on the list; a blank new session wants typing.
		if m.sessionForm == nil || m.sessionForm.followUpTask == 0 {
			m.focusedPanel = 1 // the user's next keystrokes belong to the new session
		}
		m.activeOverlay = overlayNone
		m.sessionForm = nil
	}
	if msg.Session == nil {
		return m.refreshSessionsCmd()
	}
	m.upsertSession(msg.Session)
	cmds := []tea.Cmd{m.ensurePolling(), m.ensureSpinner()}
	if msg.Session.SessionId != "" {
		cmds = append(cmds, m.switchTerminal(msg.Session.SessionId))
	}
	cmds = append(cmds, m.refreshSessionsCmd(), loadTasksCmd(m.conn, m.projectID))
	return tea.Batch(cmds...)
}

// ── New-session overlay ──────────────────────────────────────────

// NewSessionForm is the one-field overlay behind `n`: an optional first
// prompt for a hand-started session.
type NewSessionForm struct {
	input textinput.Model
	width int
	busy  bool
	err   string

	// Follow-up mode (see openFollowUpForm): followUpTask > 0 makes Enter
	// call StartFollowUp on that task's pull request instead of
	// StartSession; title / help replace the default texts.
	followUpTask int32
	title        string
	help         string
}

// NewNewSessionForm creates the overlay state.
func NewNewSessionForm(width int) *NewSessionForm {
	if width > 70 {
		width = 70
	}
	if width < 30 {
		width = 30
	}
	ti := textinput.New()
	ti.Placeholder = "What should the agent work on? (leave empty to just open a session)"
	ti.CharLimit = 2000
	ti.Width = width - 8
	ti.Focus()
	return &NewSessionForm{input: ti, width: width}
}

// Prompt returns the trimmed prompt.
func (f *NewSessionForm) Prompt() string { return strings.TrimSpace(f.input.Value()) }

// Input returns the text input for update forwarding.
func (f *NewSessionForm) Input() *textinput.Model { return &f.input }

// Busy reports whether a StartSession RPC is in flight.
func (f *NewSessionForm) Busy() bool { return f.busy }

// SetBusy marks the form as waiting for the daemon.
func (f *NewSessionForm) SetBusy() {
	f.busy = true
	f.err = ""
}

// SetError shows the daemon's refusal and re-enables the form.
func (f *NewSessionForm) SetError(text string) {
	f.busy = false
	f.err = text
}

// View renders the overlay.
func (f *NewSessionForm) View() string {
	dim := lipgloss.NewStyle().Foreground(colorDim)
	title, help := "New session — prompt (optional)", "Starts an agent in its own worktree, alongside whatever is running."
	if f.title != "" {
		title = f.title
	}
	if f.help != "" {
		help = f.help
	}
	parts := []string{
		overlayTitleStyle.Render(title),
		f.input.View(),
		"",
		dim.Width(f.width - 6).Render(help),
		"",
	}
	switch {
	case f.busy:
		parts = append(parts, lipgloss.NewStyle().Foreground(colorCyan).Render("Starting session…"))
	case f.err != "":
		parts = append(parts,
			lipgloss.NewStyle().Foreground(colorRed).Width(f.width-6).Render("✗ "+f.err), "",
			dim.Render("Enter start  |  Esc cancel"))
	default:
		parts = append(parts, dim.Render("Enter start  |  Esc cancel"))
	}
	return overlayStyle.Width(f.width).Render(strings.Join(parts, "\n"))
}

func (m *Model) openNewSessionForm() {
	m.sessionForm = NewNewSessionForm(m.width - 10)
	m.activeOverlay = overlayNewSession
}

// handleNewSessionKey routes input while the new-session overlay is open.
func (m *Model) handleNewSessionKey(msg tea.KeyMsg) tea.Cmd {
	f := m.sessionForm
	if f == nil {
		m.activeOverlay = overlayNone
		return nil
	}
	switch msg.Type {
	case tea.KeyEscape:
		m.activeOverlay = overlayNone
		m.sessionForm = nil
		return nil
	case tea.KeyEnter:
		if f.Busy() || m.conn == nil {
			return nil
		}
		f.SetBusy()
		rows, cols := m.ptyDimensions()
		if f.followUpTask > 0 {
			return startFollowUpCmd(m.conn, &pb.StartFollowUpRequest{
				ProjectId:  m.projectID,
				TaskNumber: f.followUpTask,
				Prompt:     f.Prompt(),
				Rows:       int32(rows),
				Cols:       int32(cols),
			})
		}
		return startSessionCmd(m.conn, &pb.StartSessionRequest{
			ProjectId: m.projectID,
			Prompt:    f.Prompt(),
			Rows:      int32(rows),
			Cols:      int32(cols),
		})
	}
	if f.Busy() {
		return nil
	}
	ti := f.Input()
	newTI, _ := ti.Update(msg)
	*ti = newTI
	return nil
}
