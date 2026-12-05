package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/watchfire-io/watchfire/internal/daemon/agent/backend"
	pb "github.com/watchfire-io/watchfire/proto"
)

// Spinner frames for active task animation.
var spinnerFrames = []string{"●", "◕", "○", "◔"}

// TaskList is the task list component for the left panel.
type TaskList struct {
	tasks         []*pb.Task
	flatItems     []taskItem // Flattened list for cursor navigation
	filteredItems []taskItem // Filtered list during search
	cursor        int
	scrollOffset  int
	height        int
	agentStatus   *pb.AgentStatus
	spinnerFrame  int

	// Project default agent (empty = built-in claude-code). Used to decide
	// whether a per-task override is shown as a badge.
	projectDefaultAgent string

	// Search state
	searchMode  bool
	searchQuery string

	// Trash mode — when true, only soft-deleted tasks are surfaced.
	// Restore (`u`) / permanent delete (`x`) replace the usual mutating
	// keys; toggled via `D` (capital) at the key handler.
	trashMode bool

	// v11 — the project's sessions (SessionService.ListSessions). The ones
	// worth a row (see sessionRows) render as a "Sessions (N)" group above
	// the task groups; nil/empty leaves the list exactly as in v10.
	sessions []*pb.Session
	// attachedSessionID / sessionAttached mark the row the right-panel
	// terminal is following. sessionAttached is false while the terminal
	// shows the primary agent's default view.
	attachedSessionID string
	sessionAttached   bool

	// sessionsOnly makes this the Sessions tab's list (see sessionstab.go):
	// sessions and history, no task queue. history is its History group.
	sessionsOnly bool
	history      []*conversation
}

// taskItem is one line of the flattened list: a section header, a task
// row, or (v11) a session row. Exactly one of isHeader / task / session
// is set.
type taskItem struct {
	task      *pb.Task
	session   *pb.Session
	history   *conversation
	isHeader  bool
	headerStr string
}

// NewTaskList creates a new task list.
func NewTaskList() *TaskList {
	return &TaskList{}
}

// SetTasks updates the task list data and rebuilds the flat item list.
func (tl *TaskList) SetTasks(tasks []*pb.Task) {
	tl.tasks = tasks
	tl.rebuild()
	// Keep cursor in bounds
	if tl.cursor >= len(tl.flatItems) {
		tl.cursor = len(tl.flatItems) - 1
	}
	if tl.cursor < 0 {
		tl.cursor = 0
	}
	// Skip headers
	tl.skipHeaders(1)
}

// SetSessions replaces the session rows (v11) and rebuilds the list. The
// selection follows its row: adding or removing the Sessions group shifts
// every index below it, and the cursor must not silently land on a
// different task because a session started.
func (tl *TaskList) SetSessions(sessions []*pb.Session) {
	selTask := tl.SelectedTask()
	selSession := tl.SelectedSession()
	tl.sessions = sessions
	tl.rebuild()
	if !tl.searchMode || tl.searchQuery == "" {
		switch {
		case selTask != nil:
			tl.SelectTaskByNumber(selTask.TaskNumber)
		case selSession != nil:
			tl.selectSessionByKey(sessionKey(selSession))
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

// SetAttachedSession records which session the terminal follows so its
// row can be marked. attached=false means the primary agent's default view.
func (tl *TaskList) SetAttachedSession(sessionID string, attached bool) {
	tl.attachedSessionID = sessionID
	tl.sessionAttached = attached
}

// SelectedSession returns the session under the cursor, or nil when the
// cursor is on a task row or a header.
func (tl *TaskList) SelectedSession() *pb.Session {
	items := tl.activeItems()
	if tl.cursor < 0 || tl.cursor >= len(items) {
		return nil
	}
	return items[tl.cursor].session
}

func (tl *TaskList) selectSessionByKey(key string) {
	for i, item := range tl.activeItems() {
		if item.session != nil && sessionKey(item.session) == key {
			tl.cursor = i
			return
		}
	}
}

// SetAgentStatus updates the agent status for active task highlighting.
func (tl *TaskList) SetAgentStatus(status *pb.AgentStatus) {
	tl.agentStatus = status
}

// SetProjectDefaultAgent records the project's default agent so the
// per-task override badge can decide whether to render.
func (tl *TaskList) SetProjectDefaultAgent(name string) {
	tl.projectDefaultAgent = strings.TrimSpace(name)
}

// SetHeight sets the visible height.
func (tl *TaskList) SetHeight(h int) {
	tl.height = h
}

// activeItems returns the currently visible item list (filtered or full).
func (tl *TaskList) activeItems() []taskItem {
	if tl.searchMode && tl.searchQuery != "" {
		return tl.filteredItems
	}
	return tl.flatItems
}

// SelectedTask returns the currently selected task, or nil.
func (tl *TaskList) SelectedTask() *pb.Task {
	items := tl.activeItems()
	if tl.cursor < 0 || tl.cursor >= len(items) {
		return nil
	}
	item := items[tl.cursor]
	if item.isHeader {
		return nil
	}
	return item.task
}

// StartSearch enters search mode.
func (tl *TaskList) StartSearch() {
	tl.searchMode = true
	tl.searchQuery = ""
	tl.filteredItems = nil
}

// StopSearch exits search mode and restores the full list.
func (tl *TaskList) StopSearch() {
	tl.searchMode = false
	tl.searchQuery = ""
	tl.filteredItems = nil
	// Keep cursor in bounds of full list
	if tl.cursor >= len(tl.flatItems) {
		tl.cursor = len(tl.flatItems) - 1
	}
	if tl.cursor < 0 {
		tl.cursor = 0
	}
	tl.skipHeaders(1)
}

// ConfirmSearch exits search input but keeps the filter active.
func (tl *TaskList) ConfirmSearch() {
	tl.searchMode = false
	// Keep filteredItems and searchQuery so the filter persists until next SetTasks or StopSearch
}

// UpdateSearch filters flatItems by query (case-insensitive title match).
func (tl *TaskList) UpdateSearch(query string) {
	tl.searchQuery = query
	if query == "" {
		tl.filteredItems = nil
		return
	}
	lower := strings.ToLower(query)
	var filtered []taskItem
	for _, item := range tl.flatItems {
		if item.isHeader || item.task == nil {
			continue // headers and session rows are not searchable
		}
		if strings.Contains(strings.ToLower(item.task.Title), lower) {
			filtered = append(filtered, item)
		}
	}
	tl.filteredItems = filtered
	// Reset cursor
	tl.cursor = 0
	tl.scrollOffset = 0
}

// SelectTaskByNumber moves the cursor onto the task with the given number,
// if it exists in the currently-visible item list. Used by the optimistic
// reorder path so the highlight follows a task across a Shift+↑/↓ swap —
// without it, SetTasks would clamp the cursor to a fixed index and the
// user would visually lose track of the row they were dragging.
func (tl *TaskList) SelectTaskByNumber(num int32) {
	items := tl.activeItems()
	for i, item := range items {
		if !item.isHeader && item.task != nil && item.task.TaskNumber == num {
			tl.cursor = i
			tl.ensureVisible()
			return
		}
	}
}

// MoveUp moves the cursor up, skipping headers.
func (tl *TaskList) MoveUp() {
	items := tl.activeItems()
	if len(items) == 0 {
		return
	}
	tl.cursor--
	if tl.cursor < 0 {
		tl.cursor = 0
	}
	tl.skipHeaders(-1)
	tl.ensureVisible()
}

// MoveDown moves the cursor down, skipping headers.
func (tl *TaskList) MoveDown() {
	items := tl.activeItems()
	if len(items) == 0 {
		return
	}
	tl.cursor++
	if tl.cursor >= len(items) {
		tl.cursor = len(items) - 1
	}
	tl.skipHeaders(1)
	tl.ensureVisible()
}

func (tl *TaskList) skipHeaders(direction int) {
	items := tl.activeItems()
	for tl.cursor >= 0 && tl.cursor < len(items) && items[tl.cursor].isHeader {
		tl.cursor += direction
	}
	if tl.cursor < 0 {
		tl.cursor = 0
		for tl.cursor < len(items) && items[tl.cursor].isHeader {
			tl.cursor++
		}
	}
	if tl.cursor >= len(items) {
		tl.cursor = len(items) - 1
		for tl.cursor >= 0 && items[tl.cursor].isHeader {
			tl.cursor--
		}
	}
}

func (tl *TaskList) ensureVisible() {
	// Not laid out yet: there is no window to scroll into view, and
	// scrolling against a zero height would push the top rows off-screen.
	if tl.height <= 0 {
		return
	}
	if tl.cursor < tl.scrollOffset {
		tl.scrollOffset = tl.cursor
	}
	if tl.cursor >= tl.scrollOffset+tl.height {
		tl.scrollOffset = tl.cursor - tl.height + 1
	}
	// An empty list leaves the cursor at -1 (skipHeaders has nothing to
	// land on). The scroll offset must never follow it below zero: the
	// next non-empty View would index items[-1].
	if tl.scrollOffset < 0 {
		tl.scrollOffset = 0
	}
}

func (tl *TaskList) rebuild() {
	if tl.sessionsOnly {
		tl.flatItems = tl.sessionTabItems()
		return
	}
	items := make([]taskItem, 0, len(tl.tasks)+3)

	if tl.trashMode {
		// Trash view shows soft-deleted tasks under a single section.
		// Within-section order stays newest-first (the task manager
		// already returns descending by task_number).
		var deleted []*pb.Task
		for _, t := range tl.tasks {
			if t.GetDeletedAt() != nil {
				deleted = append(deleted, t)
			}
		}
		if len(deleted) > 0 {
			items = append(items, taskItem{
				isHeader:  true,
				headerStr: fmt.Sprintf("Deleted (%d)", len(deleted)),
			})
			for _, t := range deleted {
				items = append(items, taskItem{task: t})
			}
		}
		tl.flatItems = items
		return
	}

	// v11 — sessions are not listed here: they have their own tab. This
	// list is the task queue.

	// Active view — drop soft-deleted tasks. The daemon's default
	// ListTasks already filters them out, but a stale snapshot can carry
	// one through; the UI must never show a deleted row alongside the
	// live ones.
	groups := map[string][]*pb.Task{
		"draft": {},
		"ready": {},
		"done":  {},
	}
	waiting := map[int32]bool{}
	for _, sess := range sessionRows(tl.sessions) {
		if !sess.IsRunning && sess.TaskNumber > 0 {
			waiting[sess.TaskNumber] = true
		}
	}
	for _, t := range tl.tasks {
		if t.GetDeletedAt() != nil {
			continue
		}
		// v11 — a hand-started session's backing task lives in the
		// Sessions group (while unfinished) and never in the queue.
		if isSessionTask(t) {
			continue
		}
		// v11 — work waiting for a finish choice is listed once, in the
		// Sessions group (where `f` acts on it), not again under Done.
		if waiting[t.TaskNumber] {
			continue
		}
		groups[t.Status] = append(groups[t.Status], t)
	}

	// Build flat list: Draft, Ready, Done
	type section struct {
		name  string
		tasks []*pb.Task
	}
	sections := []section{
		{"Draft", groups["draft"]},
		{"Ready", groups["ready"]},
		{"Done", groups["done"]},
	}

	for _, sec := range sections {
		if len(sec.tasks) == 0 {
			continue
		}
		items = append(items, taskItem{
			isHeader:  true,
			headerStr: fmt.Sprintf("%s (%d)", sec.name, len(sec.tasks)),
		})
		for _, t := range sec.tasks {
			items = append(items, taskItem{task: t})
		}
	}

	tl.flatItems = items
}

// SetTrashMode toggles between active and trash views. Returns the new mode.
// Callers reset the cursor and scroll so the user lands on a sensible row
// after the flip.
func (tl *TaskList) SetTrashMode(enabled bool) {
	if tl.trashMode == enabled {
		return
	}
	tl.trashMode = enabled
	// Trash mode is incompatible with an active text-search filter — the
	// search predicate ran against the active list, so the matches it
	// produced won't line up with the soft-deleted set. Clearing keeps
	// the row dispatch unambiguous.
	tl.searchMode = false
	tl.searchQuery = ""
	tl.filteredItems = nil
	tl.cursor = 0
	tl.scrollOffset = 0
	tl.rebuild()
	tl.skipHeaders(1)
}

// TrashMode reports whether the list is in trash-filter mode.
func (tl *TaskList) TrashMode() bool { return tl.trashMode }

// DeletedCount returns the number of soft-deleted tasks currently held by
// the list, regardless of which mode is active. Used by the status bar.
func (tl *TaskList) DeletedCount() int {
	n := 0
	for _, t := range tl.tasks {
		if t.GetDeletedAt() != nil {
			n++
		}
	}
	return n
}

// View renders the task list.
func (tl *TaskList) View(width int) string {
	items := tl.activeItems()
	if len(items) == 0 {
		if tl.trashMode {
			return lipgloss.NewStyle().Foreground(colorDim).Render("No deleted tasks. Press D to return.")
		}
		if tl.sessionsOnly {
			return lipgloss.NewStyle().Foreground(colorDim).Render("Nothing running. Press 'n' to start a session.")
		}
		if tl.searchMode || tl.searchQuery != "" {
			return lipgloss.NewStyle().Foreground(colorDim).Render("No matching tasks.")
		}
		return lipgloss.NewStyle().Foreground(colorDim).Render("No tasks. Press 'a' to add one.")
	}

	// Calculate available height: reserve space for scroll indicators and
	// section header blank lines (each non-first header has a "\n" prefix = +1 visual line).
	available := tl.height
	hasUpIndicator := tl.scrollOffset > 0
	if hasUpIndicator {
		available-- // reserve 1 line for "▲ more"
	}

	// Determine visible items, accounting for headers that consume an extra line
	if tl.scrollOffset < 0 {
		tl.scrollOffset = 0
	}
	if tl.scrollOffset > len(items) {
		tl.scrollOffset = len(items)
	}
	var lines []string
	end := tl.scrollOffset
	visualLines := 0
	for end < len(items) && visualLines < available {
		item := items[end]
		cost := 1
		if item.isHeader && end > 0 {
			cost = 2 // blank line + header text
		}
		// Peek: will a "▼ more" indicator be needed after this item?
		// If so, reserve 1 line (unless this is the last item).
		remaining := available - visualLines
		if end+1 < len(items) && cost >= remaining {
			break // not enough room for this item + the ▼ indicator
		}
		visualLines += cost
		end++
	}

	// Reserve space for ▼ indicator if there are more items
	hasDownIndicator := end < len(items)
	if hasDownIndicator && visualLines >= available {
		// Remove last item to make room for the indicator
		end--
	}
	if end < tl.scrollOffset {
		end = tl.scrollOffset
	}

	for i := tl.scrollOffset; i < end; i++ {
		item := items[i]

		if item.isHeader {
			line := sectionHeaderStyle.Render(item.headerStr)
			if i > 0 {
				line = "\n" + line
			}
			lines = append(lines, line)
			continue
		}

		if item.history != nil {
			title := conversationRow(item.history, width-2, time.Now())
			line := title
			if i == tl.cursor {
				line = selectedItemStyle.Width(width).Render(title)
			}
			lines = append(lines, "  "+line)
			continue
		}

		if item.session != nil {
			title := tl.sessionRow(item.session, width-2)
			line := title
			if i == tl.cursor {
				line = selectedItemStyle.Width(width).Render(title)
			}
			lines = append(lines, "  "+line)
			continue
		}

		t := item.task
		badge := tl.taskBadge(t)
		numStr := lipgloss.NewStyle().Foreground(colorDim).Render(fmt.Sprintf("#%04d", t.TaskNumber))
		agentBadge := tl.agentBadge(t)
		// v11 — finish / PR / imported-issue badges ride with the agent
		// badge in the never-truncated prefix. Empty for a v10 task.
		if extra := taskMetaBadges(t); extra != "" {
			if agentBadge != "" {
				agentBadge += " "
			}
			agentBadge += extra
		}
		preview := failureReasonPreview(t)

		// Compute width budgets: reserve space for the (untruncated) fixed
		// prefix + agent badge so the title — never the badge — is the part
		// that gets shortened under pressure.
		maxWidth := width - 2 // indent prefix
		prefix := fmt.Sprintf("%s %s ", badge, numStr)
		prefixWidth := ansi.StringWidth(prefix)
		agentWidth := ansi.StringWidth(agentBadge)
		if agentBadge != "" {
			agentWidth++ // trailing space between badge and title
		}
		titleStr := t.Title
		var previewStr string
		if maxWidth > 0 {
			available := maxWidth - prefixWidth - agentWidth
			if available < 1 {
				available = 1
			}
			// Inline failure-reason preview only when there is room for
			// both a meaningful title and a meaningful preview. Below ~30
			// columns the row would push the title into single-character
			// territory, which is uglier than just hiding the preview —
			// the inspect overlay still shows the full reason.
			if preview != "" && available >= 30 {
				previewBudget := 40
				if available/2 < previewBudget {
					previewBudget = available / 2
				}
				titleBudget := available - previewBudget - 3 // " — " separator
				if titleBudget < 1 {
					titleBudget = 1
				}
				titleStr = ansi.Truncate(titleStr, titleBudget, "…")
				previewStr = ansi.Truncate(preview, previewBudget, "…")
			} else {
				titleStr = ansi.Truncate(titleStr, available, "…")
			}
		}
		var title string
		if agentBadge != "" {
			title = prefix + agentBadge + " " + titleStr
		} else {
			title = prefix + titleStr
		}
		if previewStr != "" {
			sep := lipgloss.NewStyle().Foreground(colorDim).Render(" — ")
			body := lipgloss.NewStyle().Foreground(colorRed).Faint(true).Render(previewStr)
			title += sep + body
		}

		var style lipgloss.Style
		switch t.Status {
		case "draft":
			style = taskDraftStyle
		case "ready":
			if tl.isActiveTask(t) {
				style = taskActiveStyle
			} else {
				style = taskReadyStyle
			}
		case "done":
			switch {
			case t.GetMergeFailureReason() != "":
				// v5.0 — merge failure is rendered with the same red style
				// as an agent failure; the badge ("[!]") + the detail view
				// reason text disambiguate the two.
				style = taskFailedStyle
			case t.Success != nil && *t.Success:
				style = taskDoneStyle
			default:
				style = taskFailedStyle
			}
		default:
			style = taskDraftStyle
		}

		line := style.Render(title)
		if i == tl.cursor {
			line = selectedItemStyle.Width(width).Render(title)
		}
		lines = append(lines, "  "+line)
	}

	// Scroll indicators
	if hasUpIndicator {
		lines = append([]string{lipgloss.NewStyle().Foreground(colorDim).Render("  ▲ more")}, lines...)
	}
	if hasDownIndicator {
		lines = append(lines, lipgloss.NewStyle().Foreground(colorDim).Render("  ▼ more"))
	}

	return strings.Join(lines, "\n")
}

func (tl *TaskList) taskBadge(t *pb.Task) string {
	switch t.Status {
	case "draft":
		return taskDraftStyle.Render("[ ]")
	case "ready":
		if tl.isActiveTask(t) {
			frame := spinnerFrames[tl.spinnerFrame%len(spinnerFrames)]
			return taskActiveStyle.Render("[" + frame + "]")
		}
		return taskReadyStyle.Render("[R]")
	case "done":
		switch {
		case t.GetMergeFailureReason() != "":
			// v5.0 — distinct glyph for "agent finished, merge failed" so a
			// silent run-all halt is visible at a glance from the task
			// list.
			return taskFailedStyle.Render("[!]")
		case t.Success != nil && *t.Success:
			return taskDoneStyle.Render("[✓]")
		default:
			return taskFailedStyle.Render("[✗]")
		}
	}
	return "[ ]"
}

// Tick advances the spinner frame.
func (tl *TaskList) Tick() {
	tl.spinnerFrame = (tl.spinnerFrame + 1) % len(spinnerFrames)
}

func (tl *TaskList) isActiveTask(t *pb.Task) bool {
	if t.Status != "ready" {
		return false
	}
	if tl.agentStatus != nil && tl.agentStatus.IsRunning && tl.agentStatus.TaskNumber == t.TaskNumber {
		return true
	}
	// v11 — a task running in an additional session is just as active.
	for _, s := range tl.sessions {
		if s != nil && s.IsRunning && s.TaskNumber > 0 && s.TaskNumber == t.TaskNumber {
			return true
		}
	}
	return false
}

// agentBadge returns a compact rendered badge for a task whose agent
// override differs from the project default. Empty string means no badge.
func (tl *TaskList) agentBadge(t *pb.Task) string {
	override := strings.TrimSpace(t.Agent)
	if override == "" {
		return ""
	}
	if override == tl.projectDefaultAgent {
		return ""
	}
	return agentBadgeStyle.Render(agentBadgeLabel(override))
}

// agentBadgeLabel returns the 1-3 character label for a backend name. It
// uses the backend's DisplayName() when registered, falling back to the
// raw name so unknown overrides still render something meaningful.
func agentBadgeLabel(name string) string {
	display := name
	if b, ok := backend.Get(name); ok {
		display = b.DisplayName()
	}
	initials := badgeInitials(display)
	if initials != "" {
		return initials
	}
	// Last resort: first three runes of the raw name, upper-cased.
	return truncateRunes(strings.ToUpper(name), 3)
}

// badgeInitials derives up to 3 letters from the provided display name
// (e.g. "Claude Code" → "CC", "Codex" → "C", "OpenAI Codex" → "OC").
func badgeInitials(display string) string {
	fields := strings.FieldsFunc(display, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	var b strings.Builder
	for _, f := range fields {
		for _, r := range f {
			b.WriteRune(unicode.ToUpper(r))
			break
		}
		if b.Len() >= 3 {
			break
		}
	}
	return b.String()
}

// failureReasonPreview returns a single-line, whitespace-trimmed preview
// of the task's failure reason for inline rendering in the task list,
// or "" when the task didn't fail. Merge failure wins over agent failure
// when both are populated, mirroring the GUI tooltip rule and the
// "Merge failed" badge label.
func failureReasonPreview(t *pb.Task) string {
	if t.Status != "done" {
		return ""
	}
	merge := t.GetMergeFailureReason()
	failed := merge != "" || t.Success == nil || !*t.Success
	if !failed {
		return ""
	}
	reason := merge
	if reason == "" {
		reason = t.GetFailureReason()
	}
	if reason == "" {
		return ""
	}
	for _, line := range strings.Split(reason, "\n") {
		trimmed := strings.TrimRightFunc(line, func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsControl(r)
		})
		trimmed = strings.TrimLeftFunc(trimmed, unicode.IsSpace)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n])
}
