// Package tui — the Sessions tab (v11).
//
// The TUI leads with sessions, like the GUI: the first tab lists everything
// at work in the project — interactive sessions (the project's chat and the
// ones started by hand), automated ones (task runs, Run All, wildfire) and
// work waiting for a finish choice — followed by the history of past
// conversations. The Tasks tab lists only the queue.
package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	pb "github.com/watchfire-io/watchfire/proto"
)

// Left-panel tabs. The values are stable identifiers, not positions: the
// zero value stays Tasks (what a bare Model has always shown), while the
// tab bar and the number keys follow leftTabOrder.
const (
	tabTasks = iota
	tabDefinition
	tabSettings
	tabSessions
)

// leftTabOrder is the tab bar, left to right; key N selects the Nth entry.
var leftTabOrder = []int{tabSessions, tabTasks, tabDefinition, tabSettings}

func leftTabLabel(tab int) string {
	switch tab {
	case tabSessions:
		return "Sessions"
	case tabTasks:
		return "Tasks"
	case tabDefinition:
		return "Definition"
	case tabSettings:
		return "Settings"
	}
	return ""
}

// leftTabAt returns the tab at a position of the tab bar.
func leftTabAt(position int) (int, bool) {
	if position < 0 || position >= len(leftTabOrder) {
		return 0, false
	}
	return leftTabOrder[position], true
}

// Right-panel views. The terminal is the default; a past session's
// transcript replaces it while one is open.
const (
	rightTerminal = iota
	rightTranscript
)

// ── History: one row per conversation ────────────────────────────

// conversation is one row of the History group: every run (session log) of
// one conversation, newest first. A session that was resumed is the same
// conversation as the one it continued.
type conversation struct {
	ID   string
	Runs []*pb.LogEntry
}

// Shown is the run to open: the newest that kept a transcript (a resumed
// run's transcript holds the whole conversation), else the newest.
func (c *conversation) Shown() *pb.LogEntry {
	for _, r := range c.Runs {
		if r.HasTranscript {
			return r
		}
	}
	return c.Runs[0]
}

// First is the run the conversation started as.
func (c *conversation) First() *pb.LogEntry { return c.Runs[len(c.Runs)-1] }

func (c *conversation) hasTranscript() bool {
	for _, r := range c.Runs {
		if r.HasTranscript {
			return true
		}
	}
	return false
}

// Tokens is the conversation's total across its runs.
func (c *conversation) Tokens() int64 {
	var n int64
	for _, r := range c.Runs {
		n += r.Tokens
	}
	return n
}

// Duration is the time its runs were open, summed.
func (c *conversation) Duration() time.Duration {
	var d time.Duration
	for _, r := range c.Runs {
		start, err1 := time.Parse(time.RFC3339, r.StartedAt)
		end, err2 := time.Parse(time.RFC3339, r.EndedAt)
		if err1 == nil && err2 == nil && end.After(start) {
			d += end.Sub(start)
		}
	}
	return d
}

// interactiveMode reports the modes a person chats with.
func interactiveMode(mode string) bool { return mode == "chat" || mode == "session" }

// sessionInteractive reports whether a person chats with a session. The
// daemon says so; the mode covers a daemon that predates the field.
func sessionInteractive(s *pb.Session) bool {
	if s == nil {
		return false
	}
	if s.Interactive {
		return true
	}
	if s.IsRunning {
		return interactiveMode(s.Mode)
	}
	return s.Kind == taskKindSession
}

// groupConversations folds session logs into the History rows.
//
// Left out: a conversation that is live right now (it is listed among the
// running sessions), and chats that were opened and closed without a word —
// the clients open one whenever a project is viewed, so they are noise. An
// automated run with no transcript still did work and is kept.
func groupConversations(logs []*pb.LogEntry, sessions []*pb.Session) []*conversation {
	live := map[string]bool{}
	for _, s := range sessions {
		if s != nil && s.IsRunning && s.ConversationId != "" {
			live[s.ConversationId] = true
		}
	}
	sorted := make([]*pb.LogEntry, 0, len(logs))
	for _, l := range logs {
		if l != nil {
			sorted = append(sorted, l)
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].StartedAt > sorted[j].StartedAt })

	byID := map[string]*conversation{}
	var out []*conversation
	for _, l := range sorted {
		id := l.ConversationId
		if id == "" {
			id = l.LogId
		}
		c, ok := byID[id]
		if !ok {
			c = &conversation{ID: id}
			byID[id] = c
			out = append(out, c)
		}
		c.Runs = append(c.Runs, l)
	}
	kept := out[:0]
	for _, c := range out {
		if live[c.ID] {
			continue
		}
		if !c.hasTranscript() && interactiveMode(c.First().Mode) {
			continue
		}
		kept = append(kept, c)
	}
	return kept
}

// conversationTitle names a past conversation after what it started as.
func conversationTitle(c *conversation) string {
	first := c.First()
	mode := map[string]string{
		"chat": "Chat", "session": "Session", "task": "Task run", "start-all": "Run All",
		"wildfire": "Wildfire", "generate-definition": "Generate definition",
		"generate-tasks": "Plan tasks", "retrofit-definition": "Retrofit definition",
	}[first.Mode]
	if mode == "" {
		mode = "Session"
	}
	if first.TaskNumber > 0 {
		task := fmt.Sprintf("Task #%04d", first.TaskNumber)
		if first.Mode == "wildfire" || first.Mode == "start-all" {
			return task + " · " + mode
		}
		return task
	}
	return mode
}

// conversationCanResume reports whether the daemon can pick the
// conversation back up: only Claude Code and Codex sessions that kept a transcript.
func conversationCanResume(c *conversation) bool {
	if c == nil {
		return false
	}
	shown := c.Shown()
	return shown.HasTranscript && (shown.Agent == "" || shown.Agent == "claude-code" || shown.Agent == "codex")
}

func formatSpan(d time.Duration) string {
	secs := int(d.Round(time.Second).Seconds())
	switch {
	case secs <= 0:
		return ""
	case secs < 60:
		return fmt.Sprintf("%ds", secs)
	case secs < 3600:
		return fmt.Sprintf("%dm", secs/60)
	}
	return fmt.Sprintf("%dh %02dm", secs/3600, (secs%3600)/60)
}

func formatWhen(stamp string, now time.Time) string {
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return ""
	}
	mins := int(now.Sub(at).Minutes())
	switch {
	case mins < 1:
		return "just now"
	case mins < 60:
		return fmt.Sprintf("%dm ago", mins)
	case mins < 24*60:
		return fmt.Sprintf("%dh ago", mins/60)
	case mins < 48*60:
		return "yesterday"
	}
	return at.Local().Format("Jan 2")
}

// conversationRow renders one History line within maxWidth columns.
func conversationRow(c *conversation, maxWidth int, now time.Time) string {
	newest := c.Runs[0]
	stamp := newest.EndedAt
	if stamp == "" {
		stamp = newest.StartedAt
	}
	var parts []string
	for _, p := range []string{formatWhen(stamp, now), formatSpan(c.Duration())} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if t := c.Tokens(); t > 0 {
		parts = append(parts, formatTokenCount(t)+" tok")
	}
	if n := len(c.Runs) - 1; n > 0 {
		parts = append(parts, fmt.Sprintf("resumed %d×", n))
	}
	suffix := strings.Join(parts, " · ")

	marker := lipgloss.NewStyle().Foreground(colorDim).Render("[·]")
	if conversationCanResume(c) {
		marker = lipgloss.NewStyle().Foreground(colorDim).Render("[↻]")
	}
	prefix := marker + " "
	title := conversationTitle(c)
	if maxWidth > 0 {
		available := maxWidth - ansi.StringWidth(prefix)
		if available < 1 {
			available = 1
		}
		if available < 24 {
			suffix = ""
		} else if suffix != "" {
			suffix = ansi.Truncate(suffix, available*2/3, "…")
			available -= ansi.StringWidth(suffix) + 2
		}
		title = ansi.Truncate(title, available, "…")
	}
	line := prefix + taskDoneStyle.Render(title)
	if suffix != "" {
		line += "  " + lipgloss.NewStyle().Foreground(colorDim).Render(suffix)
	}
	return line
}

// ── The list ─────────────────────────────────────────────────────

// NewSessionList creates the Sessions tab's list: a TaskList that shows
// sessions and history instead of the task queue.
func NewSessionList() *TaskList {
	return &TaskList{sessionsOnly: true}
}

// SetHistory replaces the History rows, keeping the selection on its row.
func (tl *TaskList) SetHistory(history []*conversation) {
	selSession := tl.SelectedSession()
	selHistory := tl.selectedConversation()
	tl.history = history
	tl.rebuild()
	switch {
	case selSession != nil:
		tl.selectSessionByKey(sessionKey(selSession))
	case selHistory != nil:
		for i, item := range tl.activeItems() {
			if item.history != nil && item.history.ID == selHistory.ID {
				tl.cursor = i
				break
			}
		}
	}
	items := tl.activeItems()
	if tl.cursor >= len(items) {
		tl.cursor = len(items) - 1
	}
	if tl.cursor < 0 {
		tl.cursor = 0
	}
	tl.skipHeaders(1)
	tl.ensureVisible()
}

// selectedConversation returns the History row under the cursor, or nil.
func (tl *TaskList) selectedConversation() *conversation {
	items := tl.activeItems()
	if tl.cursor < 0 || tl.cursor >= len(items) {
		return nil
	}
	return items[tl.cursor].history
}

// sessionTabItems builds the Sessions tab: Interactive, Automated, History.
// Unlike the old Sessions group nothing is hidden — the project's chat is a
// session like any other and leads the interactive ones.
func (tl *TaskList) sessionTabItems() []taskItem {
	var interactive, automated []*pb.Session
	for _, s := range tl.sessions {
		if s == nil {
			continue
		}
		if sessionInteractive(s) {
			interactive = append(interactive, s)
		} else {
			automated = append(automated, s)
		}
	}
	// The primary agent first within its group.
	primaryFirst := func(rows []*pb.Session) []*pb.Session {
		sort.SliceStable(rows, func(i, j int) bool {
			pi := rows[i].IsRunning && rows[i].SessionId == ""
			pj := rows[j].IsRunning && rows[j].SessionId == ""
			return pi && !pj
		})
		return rows
	}

	var items []taskItem
	group := func(name string, rows []*pb.Session) {
		if len(rows) == 0 {
			return
		}
		items = append(items, taskItem{isHeader: true, headerStr: fmt.Sprintf("%s (%d)", name, len(rows))})
		for _, s := range primaryFirst(rows) {
			items = append(items, taskItem{session: s})
		}
	}
	group("Interactive", interactive)
	group("Automated", automated)
	if len(tl.history) > 0 {
		items = append(items, taskItem{isHeader: true, headerStr: fmt.Sprintf("History (%d)", len(tl.history))})
		for _, c := range tl.history {
			items = append(items, taskItem{history: c})
		}
	}
	return items
}

// ── Model wiring ─────────────────────────────────────────────────

// sessList returns the Sessions tab's list, creating it for a Model that
// was built without one.
func (m *Model) sessList() *TaskList {
	if m.sessionList == nil {
		m.sessionList = NewSessionList()
	}
	return m.sessionList
}

// selectedSession is the session row under the cursor of the Sessions tab;
// nil on every other tab.
func (m *Model) selectedSession() *pb.Session {
	if m.leftTab != tabSessions {
		return nil
	}
	return m.sessList().SelectedSession()
}

// selectLeftTab switches the left panel, loading what the tab needs.
func (m *Model) selectLeftTab(tab int) tea.Cmd {
	m.leftTab = tab
	switch tab {
	case tabSettings:
		// The Settings tab keeps its section across tab switches, so
		// re-entering it on MCP has to (re-)fetch the client status.
		return m.mcpStatusFetchCmd()
	case tabSessions:
		return m.refreshHistoryCmd()
	}
	return nil
}

// refreshHistoryCmd reloads the session logs behind the History group.
func (m *Model) refreshHistoryCmd() tea.Cmd {
	if m.conn == nil || m.projectID == "" {
		return nil
	}
	return listLogsCmd(m.conn, m.projectID)
}

// applyHistory rebuilds the History rows from the latest logs and sessions.
func (m *Model) applyHistory() {
	m.sessList().SetHistory(groupConversations(m.historyLogs, m.sessions))
}

// closeTranscript returns the right panel to the live terminal.
func (m *Model) closeTranscript() {
	if m.logViewer != nil {
		m.logViewer.GoBack()
	}
	m.rightTab = rightTerminal
	m.focusedPanel = 0
}

// handleSessionListKey handles the Sessions tab.
func (m *Model) handleSessionListKey(msg tea.KeyMsg) tea.Cmd {
	switch {
	case key.Matches(msg, taskListKeys.Up):
		m.sessList().MoveUp()
		return nil
	case key.Matches(msg, taskListKeys.Down):
		m.sessList().MoveDown()
		return nil
	case key.Matches(msg, taskListKeys.Inbox):
		return m.openInbox()
	}

	if c := m.sessList().selectedConversation(); c != nil {
		switch {
		case key.Matches(msg, taskListKeys.Enter):
			// Read it in the right panel; Esc there comes back.
			if m.conn == nil {
				return nil
			}
			return getLogCmd(m.conn, m.projectID, c.Shown().LogId)
		case key.Matches(msg, taskListKeys.Start), key.Matches(msg, taskListKeys.Ready):
			// `s` (start) and `r` both resume: continue the conversation
			// in a live session, where it ran.
			if !m.v11() || m.conn == nil {
				return nil
			}
			if !conversationCanResume(c) {
				return statusCmd("This session has no conversation to resume")
			}
			rows, cols := m.ptyDimensions()
			return startSessionCmd(m.conn, &pb.StartSessionRequest{
				ProjectId:   m.projectID,
				ResumeLogId: c.Shown().LogId,
				Rows:        int32(rows),
				Cols:        int32(cols),
			})
		}
	}

	// A live row attaches the terminal — make sure the terminal is what the
	// right panel shows.
	if key.Matches(msg, taskListKeys.Enter) {
		if s := m.sessList().SelectedSession(); s != nil && s.IsRunning {
			m.closeTranscript()
		}
	}

	if m.v11() {
		if cmd, handled := m.handleSessionKey(msg); handled {
			return cmd
		}
	}

	// The automation verbs work from here too: this is where their sessions
	// show up.
	switch {
	case key.Matches(msg, taskListKeys.Wildfire),
		key.Matches(msg, taskListKeys.StartAll),
		key.Matches(msg, taskListKeys.Stop):
		return m.handleTaskListKey(msg)
	}
	return nil
}

// sessionTabHints is the status-bar line of the Sessions tab.
func (m *Model) sessionTabHints() []hint {
	// Starting a session by hand needs a v11 daemon; the automation verbs
	// do not.
	var start []hint
	if m.v11() {
		start = append(start, hint{"n", "new"})
	}
	start = append(start, hint{"w", "wildfire"}, hint{"!", "start all"})

	if s := m.sessList().SelectedSession(); s != nil && m.v11() {
		return sessionRowHints(s, m.attachedSessionID != "")
	}
	if c := m.sessList().selectedConversation(); c != nil {
		hints := []hint{{"Enter", "read"}}
		if m.v11() && conversationCanResume(c) {
			hints = append(hints, hint{"r", "resume"})
		}
		return append(hints, start...)
	}
	return start
}
